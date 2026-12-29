package provider

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

const (
	channelFlagPinned             int64 = 1 << 1
	forumChannelFlagRequireTag    int64 = 1 << 4
	channelFlagHideMediaDownloads int64 = 1 << 15
	channelFlagSpoiler            int64 = 1 << 21
)

func channelFlagsAttribute() schema.Int64Attribute {
	return schema.Int64Attribute{Computed: true, MarkdownDescription: "Raw [channel flags](https://docs.discord.com/developers/resources/channel#channel-object-channel-flags). Only explicitly configured flags are changed."}
}

func spoilerChannelAttribute() schema.BoolAttribute {
	return schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Require users to opt in to view the channel (`IS_SPOILER_CHANNEL`). Conflicts with `nsfw = true`. Omit to leave the flag unmanaged."}
}

func slowmodeAttribute() schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, Computed: true, Validators: []validator.Int64{int64Between(0, 21600)}, MarkdownDescription: "Seconds between messages or new posts by the same user (0–21600). Set to 0 to disable slowmode."}
}

func threadSlowmodeAttribute() schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, Computed: true, Validators: []validator.Int64{int64Between(0, 21600)}, MarkdownDescription: "Initial slowmode for new threads or posts in seconds (0–21600). Changing this leaves existing threads unchanged."}
}

// Discord replaces the complete flags bitfield. Read the selected switches
// from configuration, never the refreshed values of unmanaged switches.
func setChannelFlags(ctx context.Context, c *client.Client, id string, config tfsdk.Config, body map[string]any, diags *diag.Diagnostics) {
	var mask, value int64
	for _, flag := range []struct {
		name string
		bit  int64
	}{
		{"is_spoiler_channel", channelFlagSpoiler},
		{"require_tag", forumChannelFlagRequireTag},
		{"hide_media_download_options", channelFlagHideMediaDownloads},
		{"pinned", channelFlagPinned},
	} {
		p := path.Root(flag.name)
		if _, d := config.Schema.AttributeAtPath(ctx, p); d.HasError() {
			continue
		}
		var enabled types.Bool
		diags.Append(config.GetAttribute(ctx, p, &enabled)...)
		if !known(enabled) {
			continue
		}
		mask |= flag.bit
		if enabled.ValueBool() {
			value |= flag.bit
		}
	}
	if diags.HasError() || mask == 0 {
		return
	}
	if id == "" {
		body["flags"] = value
		return
	}
	live, err := readChannel(ctx, c, id)
	if err != nil {
		if body["type"] == channelTypeForum {
			diags.AddError("Unable to read Discord channel flags", forumRequestError(err))
		} else {
			diags.AddError("Unable to read Discord channel flags", err.Error())
		}
		return
	}
	flags := live.Flags&^mask | value
	if flags != live.Flags {
		body["flags"] = flags
	}
}

// A typed channel resource never converts a channel to another kind. Distinguish
// removal from omission so a rename cannot reset server or thread defaults.
func prepareChannelUpdate(ctx context.Context, c *client.Client, req resource.UpdateRequest, id string, body map[string]any, diags *diag.Diagnostics) {
	if body["type"] == channelTypeNews {
		// Documented on Create Guild Channel, but not on Modify Channel for news.
		delete(body, "default_thread_rate_limit_per_user")
	}
	for _, key := range []string{"position", "bitrate", "user_limit", "video_quality_mode", "default_sort_order", "default_forum_layout", "default_auto_archive_duration", "rate_limit_per_user", "default_thread_rate_limit_per_user"} {
		if _, ok := body[key]; !ok {
			continue
		}
		var config types.Int64
		diags.Append(req.Config.GetAttribute(ctx, path.Root(key), &config)...)
		if !known(config) {
			delete(body, key)
		}
	}
	for _, field := range []struct{ config, wire string }{
		{"category", "parent_id"}, {"topic", "topic"}, {"rtc_region", "rtc_region"},
		{"default_reaction_emoji_id", "default_reaction_emoji"}, {"default_reaction_emoji_name", "default_reaction_emoji"},
	} {
		if _, ok := body[field.wire]; ok {
			continue
		}
		p := path.Root(field.config)
		if _, d := req.State.Schema.AttributeAtPath(ctx, p); d.HasError() {
			continue
		}
		var prior types.String
		diags.Append(req.State.GetAttribute(ctx, p, &prior)...)
		if known(prior) {
			body[field.wire] = nil
		}
	}
	if _, ok := body["available_tags"]; ok {
		var configured types.List
		diags.Append(req.Config.GetAttribute(ctx, path.Root("available_tags"), &configured)...)
		if !known(configured) {
			delete(body, "available_tags")
		}
	}
	setChannelFlags(ctx, c, id, req.Config, body, diags)
	delete(body, "type")
}

// Keep the verified snowflake even if a follow-up permission, status or
// refresh request fails. An ambiguous create must not silently become a
// second channel on the next apply.
func rememberChannel(ctx context.Context, resp *resource.CreateResponse, a channelAttributes, serverID types.String, kind int) bool {
	if !validSnowflake(a.ID) || a.Type != kind || a.GuildID != nil && *a.GuildID != serverID.ValueString() {
		resp.Diagnostics.AddError("Unexpected Discord channel identity", "The response did not identify a new channel of the requested type and guild. Inspect the guild before retrying.")
		return false
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), a.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), serverID)...)
	return !resp.Diagnostics.HasError()
}

func importGuildChannel(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid channel ID", "Import using the channel snowflake.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func verifyGuildChannel(a *channelAttributes, id, serverID string, kind int) error {
	if a.ID != id || a.GuildID == nil || *a.GuildID == "" || (serverID != "" && *a.GuildID != serverID) {
		return fmt.Errorf("channel %s does not match the requested guild channel", id)
	}
	if a.Type < 0 {
		return fmt.Errorf("missing or invalid channel type in Discord response")
	}
	if a.Type != kind {
		return fmt.Errorf("channel %s has type %d, expected type %d. Import it using the resource for its channel type", id, a.Type, kind)
	}
	return nil
}

type guildChannelValidator struct{ kind int }

func (v guildChannelValidator) Description(context.Context) string {
	return "Checks channel names, topic lengths, age restrictions and spoiler flags."
}
func (v guildChannelValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (v guildChannelValidator) ValidateResource(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var name types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &name)...)
	if n := utf8.RuneCountInString(name.ValueString()); known(name) && (n < 1 || n > 100) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid channel name", "Use a channel name with 1–100 characters.")
	}
	if v.kind == channelTypeStage || v.kind == channelTypeCategory {
		return
	}
	var spoiler, nsfw types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("is_spoiler_channel"), &spoiler)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("nsfw"), &nsfw)...)
	if nsfw.ValueBool() && spoiler.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("is_spoiler_channel"), "Conflicting channel settings", "A spoiler channel cannot also be age-restricted. Set either is_spoiler_channel or nsfw to false.")
	}
	if v.kind == channelTypeVoice {
		var status types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("status"), &status)...)
		checkStringLength(&resp.Diagnostics, path.Root("status"), status, 0, 500)
		return
	}
	var topic types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("topic"), &topic)...)
	maxLength := 1024
	if v.kind == channelTypeForum || v.kind == channelTypeMedia {
		maxLength = 4096
	}
	if utf8.RuneCountInString(topic.ValueString()) > maxLength {
		resp.Diagnostics.AddAttributeError(path.Root("topic"), "Channel topic too long", fmt.Sprintf("This channel type accepts at most %d characters.", maxLength))
	}
}

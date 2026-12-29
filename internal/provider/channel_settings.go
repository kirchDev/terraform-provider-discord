package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/attr"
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

// Config selects the switches the user manages. Only Plan supplies their
// values, since ignore_changes can make them differ from the HCL.
type channelFlagPlan struct {
	managed int64
	changed int64
	enabled int64
}

func plannedChannelFlags(ctx context.Context, config tfsdk.Config, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) channelFlagPlan {
	var flags channelFlagPlan
	for _, flag := range []struct {
		name string
		bit  int64
	}{
		{"is_spoiler_channel", channelFlagSpoiler},
		{"require_tag", forumChannelFlagRequireTag},
		{"hide_media_download_options", channelFlagHideMediaDownloads},
	} {
		p := path.Root(flag.name)
		if _, d := config.Schema.AttributeAtPath(ctx, p); d.HasError() {
			continue
		}
		var configured, planned, prior types.Bool
		diags.Append(config.GetAttribute(ctx, p, &configured)...)
		if configured.IsNull() {
			continue
		}
		diags.Append(plan.GetAttribute(ctx, p, &planned)...)
		if planned.IsNull() {
			continue
		}
		if state != nil {
			diags.Append(state.GetAttribute(ctx, p, &prior)...)
		}
		if configured.IsUnknown() || planned.IsUnknown() || prior.IsUnknown() {
			diags.AddAttributeError(p, "Unknown channel flag", "Resolve this channel setting before applying the change.")
			continue
		}
		flags.managed |= flag.bit
		if state != nil && !planned.Equal(prior) {
			flags.changed |= flag.bit
		}
		if planned.ValueBool() {
			flags.enabled |= flag.bit
		}
	}
	return flags
}

func setChannelCreateFlags(ctx context.Context, req resource.CreateRequest, body map[string]any, diags *diag.Diagnostics) {
	flags := plannedChannelFlags(ctx, req.Config, req.Plan, nil, diags)
	if !diags.HasError() && flags.managed != 0 {
		body["flags"] = flags.enabled
	}
}

// All checks before an update share one response for the bound channel. Both
// zeroes are valid. Missing or null fields cannot confirm either.
func readChannelUpdate(ctx context.Context, c *client.Client, id string) (*channelUpdateRead, error) {
	live := &channelUpdateRead{channelAttributes: channelAttributes{Type: -1, Flags: -1}}
	if err := c.Get(ctx, channelPath(id), live); err != nil {
		return nil, err
	}
	return live, nil
}

// Return the response used here so that a category sync checks the same one.
func setChannelUpdateFlags(ctx context.Context, c *client.Client, req resource.UpdateRequest, id string, body map[string]any, live *channelUpdateRead, diags *diag.Diagnostics) *channelUpdateRead {
	flags := plannedChannelFlags(ctx, req.Config, req.Plan, &req.State, diags)
	if diags.HasError() || flags.managed == 0 {
		return live
	}
	var priorID, priorGuild, guild types.String
	diags.Append(req.State.GetAttribute(ctx, path.Root("id"), &priorID)...)
	diags.Append(req.State.GetAttribute(ctx, path.Root("server_id"), &priorGuild)...)
	diags.Append(req.Plan.GetAttribute(ctx, path.Root("server_id"), &guild)...)
	if diags.HasError() {
		return live
	}
	kind, ok := body["type"].(int)
	if !ok || !validSnowflakes(id, guild.ValueString()) || id != priorID.ValueString() || !guild.Equal(priorGuild) {
		diags.AddError("Unable to verify Discord channel flags", "The plan and state must identify the same channel and guild.")
		return live
	}

	if live == nil {
		var err error
		if live, err = readChannelUpdate(ctx, c, id); err != nil {
			diags.AddError("Unable to read Discord channel flags", err.Error())
			return nil
		}
	}
	if live.Flags < 0 || verifyGuildChannel(&live.channelAttributes, id, guild.ValueString(), kind) != nil {
		diags.AddError("Unable to verify Discord channel flags", "Expected the requested channel, guild, type and a non-negative flags value. No update was sent.")
		return live
	}
	flags.apply(live.Flags, body, diags)
	return live
}

func (flags channelFlagPlan) apply(live int64, body map[string]any, diags *diag.Diagnostics) {
	// If a known, unchanged setting has drifted since the saved plan,
	// neither overwriting it nor accepting it would honor that plan.
	unchanged := flags.managed &^ flags.changed
	if (live^flags.enabled)&unchanged != 0 {
		diags.AddError("Channel flags changed since planning", "Refresh and review a new plan. No update was sent.")
		return
	}
	// Discord replaces the complete bitfield. Preserve every bit outside
	// the planned changes, including flags introduced after planning.
	next := (live &^ flags.changed) | (flags.enabled & flags.changed)
	if body["nsfw"] == true && next&channelFlagSpoiler != 0 {
		diags.AddAttributeError(path.Root("is_spoiler_channel"), "Conflicting channel settings", "The planned update would enable both spoiler and age restrictions. Review is_spoiler_channel and nsfw, including any ignored changes.")
		return
	}
	if next != live {
		body["flags"] = next
	}
}

// Turning the sync on also covers a previously failed copy (false) and an
// imported channel (null).
// A saved plan can outlive its refresh. Check the bound child before editing
// it. The category and its current overwrites are fetched at the copy itself.
func checkCategorySyncTarget(ctx context.Context, c *client.Client, req resource.UpdateRequest, id string, kind int, live *channelUpdateRead, d *diag.Diagnostics) *channelUpdateRead {
	var before, after types.Bool
	p := path.Root("sync_perms_with_category")
	d.Append(req.Plan.GetAttribute(ctx, p, &after)...)
	if d.HasError() || !after.ValueBool() {
		return live
	}
	d.Append(req.State.GetAttribute(ctx, p, &before)...)
	if d.HasError() || before.ValueBool() {
		return live
	}

	var priorID, priorGuild, guild, parent types.String
	d.Append(req.State.GetAttribute(ctx, path.Root("id"), &priorID)...)
	d.Append(req.State.GetAttribute(ctx, path.Root("server_id"), &priorGuild)...)
	d.Append(req.State.GetAttribute(ctx, path.Root("category"), &parent)...)
	d.Append(req.Plan.GetAttribute(ctx, path.Root("server_id"), &guild)...)
	if d.HasError() {
		return live
	}
	if !validSnowflakes(id, guild.ValueString()) || priorID.ValueString() != id || !guild.Equal(priorGuild) {
		d.AddError("Unexpected channel identity", "The plan and state must identify the same channel and guild. No update was sent.")
		return live
	}
	var err error
	if live == nil {
		live, err = readChannelUpdate(ctx, c, id)
	}
	if err != nil || verifyGuildChannel(&live.channelAttributes, id, guild.ValueString(), kind) != nil || !keepClearedText(parent, live.ParentID).Equal(parent) {
		d.AddError("Unable to verify channel before syncing permissions", "Could not confirm the channel ID, guild, type and previous category. No update was sent. Check the channel in Discord and review a fresh plan with refresh enabled.")
	}
	return live
}

// A typed channel resource never converts a channel to another kind. Distinguish
// removal from omission so a rename cannot reset server or thread defaults.
func prepareChannelUpdate(ctx context.Context, c *client.Client, req resource.UpdateRequest, id string, body map[string]any, current *channelUpdateRead, diags *diag.Diagnostics) {
	if diags.HasError() {
		return
	}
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
	current = setChannelUpdateFlags(ctx, c, req, id, body, current, diags)
	if kind, ok := body["type"].(int); ok && body["parent_id"] != nil && !diags.HasError() {
		current = checkCategorySyncTarget(ctx, c, req, id, kind, current, diags)
	}
	keepUnplannedSettings(ctx, c, req, id, body, current, diags)
	delete(body, "type")
}

// A setting the plan leaves alone must not be sent, since the state behind a
// saved plan can be older than the last edit in Discord. The final read would
// report such an edit as an inconsistent result, so stop before writing.
func keepUnplannedSettings(ctx context.Context, c *client.Client, req resource.UpdateRequest, id string, body map[string]any, live *channelUpdateRead, diags *diag.Diagnostics) {
	if diags.HasError() {
		return
	}
	type value struct {
		name string
		live func(*channelUpdateRead, attr.Value) attr.Value
	}
	text := func(name string, get func(*channelUpdateRead) *string) value {
		return value{name, func(a *channelUpdateRead, planned attr.Value) attr.Value {
			return keepClearedText(planned.(types.String), get(a))
		}}
	}
	number := func(name string, get func(*channelUpdateRead) int64) value {
		return value{name, func(a *channelUpdateRead, _ attr.Value) attr.Value { return types.Int64Value(get(a)) }}
	}
	var unplanned []value
	planned := map[string]attr.Value{}
	for wire, values := range map[string][]value{
		"name":      {text("name", func(a *channelUpdateRead) *string { return a.Name })},
		"topic":     {text("topic", func(a *channelUpdateRead) *string { return a.Topic })},
		"parent_id": {text("category", func(a *channelUpdateRead) *string { return a.ParentID })},
		"nsfw": {{"nsfw", func(a *channelUpdateRead, _ attr.Value) attr.Value {
			return types.BoolValue(a.NSFW)
		}}},
		"position":            {number("position", func(a *channelUpdateRead) int64 { return a.Position })},
		"rate_limit_per_user": {number("rate_limit_per_user", func(a *channelUpdateRead) int64 { return a.RateLimitPerUser })},
		"bitrate":             {number("bitrate", func(a *channelUpdateRead) int64 { return a.Bitrate })},
		"user_limit":          {number("user_limit", func(a *channelUpdateRead) int64 { return a.UserLimit })},
		"video_quality_mode":  {number("video_quality_mode", func(a *channelUpdateRead) int64 { return a.VideoQualityMode })},
		"rtc_region":          {text("rtc_region", func(a *channelUpdateRead) *string { return a.RTCRegion })},
		"default_auto_archive_duration": {number("default_auto_archive_duration", func(a *channelUpdateRead) int64 {
			return a.DefaultAutoArchiveDuration
		})},
		"default_thread_rate_limit_per_user": {number("default_thread_rate_limit_per_user", func(a *channelUpdateRead) int64 {
			return a.DefaultThreadRateLimitPerUser
		})},
		"default_sort_order": {{"default_sort_order", func(a *channelUpdateRead, _ attr.Value) attr.Value {
			return types.Int64PointerValue(a.DefaultSortOrder)
		}}},
		"default_forum_layout": {number("default_forum_layout", func(a *channelUpdateRead) int64 { return a.DefaultForumLayout })},
		// Discord takes the emoji as one object. Changing the kind needs both.
		"default_reaction_emoji": {
			text("default_reaction_emoji_id", func(a *channelUpdateRead) *string {
				if a.DefaultReactionEmoji == nil {
					return nil
				}
				return a.DefaultReactionEmoji.EmojiID
			}),
			text("default_reaction_emoji_name", func(a *channelUpdateRead) *string {
				if a.DefaultReactionEmoji == nil {
					return nil
				}
				return a.DefaultReactionEmoji.EmojiName
			}),
		},
	} {
		if _, ok := body[wire]; !ok {
			continue
		}
		same := true
		for _, v := range values {
			var before, after attr.Value
			diags.Append(req.State.GetAttribute(ctx, path.Root(v.name), &before)...)
			diags.Append(req.Plan.GetAttribute(ctx, path.Root(v.name), &after)...)
			if diags.HasError() {
				return
			}
			planned[v.name] = after
			same = same && after.Equal(before)
		}
		if same {
			unplanned = append(unplanned, values...)
			if wire != "position" {
				delete(body, wire)
			}
		}
	}
	if len(unplanned) == 0 {
		return
	}
	if live == nil {
		var guild types.String
		diags.Append(req.Plan.GetAttribute(ctx, path.Root("server_id"), &guild)...)
		var err error
		if live, err = readChannelUpdate(ctx, c, id); err == nil {
			kind, _ := body["type"].(int)
			err = verifyGuildChannel(&live.channelAttributes, id, guild.ValueString(), kind)
		}
		if err != nil {
			diags.AddError("Unable to verify Discord channel before update", err.Error()+". No update was sent.")
			return
		}
	}
	var changed []string
	for _, v := range unplanned {
		same := v.live(live, planned[v.name]).Equal(planned[v.name])
		if v.name == "position" {
			// Channels are sorted relative to each other. Moving one, also to
			// another category, can shift this one within the same apply. Restore
			// a configured position. Accept any other without sending it.
			var config types.Int64
			diags.Append(req.Config.GetAttribute(ctx, path.Root(v.name), &config)...)
			if _, moved := body["parent_id"]; !config.Equal(planned[v.name]) || !moved && same {
				delete(body, "position")
			}
			continue
		}
		if !same {
			changed = append(changed, v.name)
		}
	}
	if len(changed) != 0 {
		slices.Sort(changed)
		diags.AddError("Channel settings changed since planning", "Changed in Discord: "+strings.Join(changed, ", ")+". No update was sent. Refresh and review a new plan.")
	}
}

// The CLI rejects a result that differs from a known plan. If a position that
// is omitted or ignored shifts during the apply, save the planned value. The
// next refresh reads the current one.
func keepPlannedPosition(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	p := path.Root("position")
	var config, planned types.Int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, p, &config)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, p, &planned)...)
	if !resp.Diagnostics.HasError() && known(planned) && !config.Equal(planned) {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, p, planned)...)
	}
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

// Voice, news and stage channels need a positive type match before binding.
// Only a missing type can be recovered by reading the returned channel ID.
func rememberConfirmedChannel(ctx context.Context, c *client.Client, resp *resource.CreateResponse, a channelAttributes, typeReported bool, serverID types.String, kind int) bool {
	if !typeReported && validSnowflake(a.ID) && (a.GuildID == nil || *a.GuildID == serverID.ValueString()) {
		confirmed, detail := confirmCreatedChannel(ctx, c, a.ID, serverID.ValueString(), kind)
		if detail != "" {
			resp.Diagnostics.AddError("Unable to verify newly created Discord channel", fmt.Sprintf(
				"%s Check channel ID %s in Discord. If it belongs to the intended guild and matches the requested channel type, import it by ID before applying again.", detail, a.ID))
			return false
		}
		a = *confirmed
	}
	return rememberChannel(ctx, resp, a, serverID, kind)
}

func importGuildChannel(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid channel ID", "Import using the channel snowflake.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

type channelIdentityProblem string

func (p channelIdentityProblem) Error() string { return string(p) }

func verifyGuildChannel(a *channelAttributes, id, serverID string, kind int) error {
	if a.ID != id || a.GuildID == nil || *a.GuildID == "" || (serverID != "" && *a.GuildID != serverID) {
		return channelIdentityProblem(fmt.Sprintf("channel %s does not match the requested guild channel", id))
	}
	if a.Type < 0 {
		return channelIdentityProblem("missing or invalid channel type in Discord response")
	}
	if a.Type != kind {
		return channelIdentityProblem(fmt.Sprintf("channel %s has type %d, expected type %d. Import it using the resource for its channel type", id, a.Type, kind))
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

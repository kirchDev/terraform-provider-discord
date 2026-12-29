package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type threadMetadata struct {
	Archived            bool    `json:"archived"`
	AutoArchiveDuration int64   `json:"auto_archive_duration"`
	ArchiveTimestamp    string  `json:"archive_timestamp"`
	Locked              bool    `json:"locked"`
	Invitable           *bool   `json:"invitable"`
	CreateTimestamp     *string `json:"create_timestamp"`
}

type threadMembership struct {
	ID            string `json:"id"`
	UserID        string `json:"user_id"`
	JoinTimestamp string `json:"join_timestamp"`
	Flags         int64  `json:"flags"`
}

// Read-only channel properties. Leave fields absent for unrelated channel kinds.
type channelDetails struct {
	channelAttributes
	DefaultTagSetting json.RawMessage   `json:"default_tag_setting"`
	LastMessageID     *string           `json:"last_message_id"`
	LastPinTimestamp  *string           `json:"last_pin_timestamp"`
	OwnerID           *string           `json:"owner_id"`
	MessageCount      *int64            `json:"message_count"`
	MemberCount       *int64            `json:"member_count"`
	TotalMessageSent  *int64            `json:"total_message_sent"`
	ThreadMetadata    *threadMetadata   `json:"thread_metadata"`
	Member            *threadMembership `json:"member"`
	AppliedTags       []string          `json:"applied_tags"`
}

func tagColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": lookupString("Tag ID."), "name": lookupString("Tag name."), "moderated": lookupBool("Whether applying this tag requires moderator permissions."),
		"emoji_id": lookupString("Custom emoji ID."), "emoji_name": lookupString("Unicode emoji."),
	}
}

// Direct channel and guild inventory lookups can include parent channels.
// Thread-only endpoints never return a parent channel's tag search default.
type channelView int

const (
	threadView channelView = iota
	channelViewWithParents
)

func (view channelView) columns() map[string]schema.Attribute {
	columns := map[string]schema.Attribute{
		"id": lookupString("Channel or thread ID."), "server_id": lookupString("Guild ID."),
		"name": lookupString("Channel name."), "topic": lookupString("Channel topic or post guidelines."),
		"type": lookupInt("[Channel type](https://docs.discord.com/developers/resources/channel#channel-object-channel-types)."),
		"nsfw": lookupBool("Whether the channel is age-restricted."), "position": lookupInt("Channel position."),
		"parent_id": lookupString("Parent category or parent channel ID."), "permissions": channelPermissionsDataSourceAttribute(),
		"last_message_id": lookupString("ID of the latest message or post, if known."), "last_pin_timestamp": lookupString("Time of the latest pin, if present."),
		"flags": lookupInt("Raw channel flags."), "is_spoiler_channel": lookupBool("Whether viewing the channel requires opting in."),
		"rate_limit_per_user": lookupInt("Slowmode in seconds."), "bitrate": lookupInt("Voice bitrate in bits per second."),
		"user_limit": lookupInt("Voice or stage user limit. Zero means unlimited."), "rtc_region": lookupString("Voice region ID, null for automatic selection."),
		"video_quality_mode": lookupInt("Camera video quality mode."), "default_auto_archive_duration": lookupInt("Default inactivity period in minutes for new threads."),
		"default_thread_rate_limit_per_user": lookupInt("Initial slowmode for new threads in seconds."),
		"default_sort_order":                 lookupInt("Default post order (0 latest activity, 1 creation date)."),
		"default_forum_layout":               lookupInt("Default forum layout (0 unspecified, 1 list, 2 gallery)."),
		"require_tag":                        lookupBool("Whether new posts must include a tag."),
		"hide_media_download_options":        lookupBool("Whether embedded media download options are hidden."),
		"default_reaction_emoji_id":          lookupString("Custom emoji ID for the default reaction."),
		"default_reaction_emoji_name":        lookupString("Unicode default reaction."),
		"available_tags":                     lookupRows("Available post tags in display order.", tagColumns()),
		"applied_tags":                       schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Tag IDs applied to this post."},
		"owner_id":                           lookupString("ID of the thread creator."), "pinned": lookupBool("Whether the post is pinned in the parent channel."),
		"message_count":      lookupInt("Number of messages in a thread. Can be inaccurate for older threads."),
		"member_count":       lookupInt("Approximate number of thread members, capped at 50."),
		"total_message_sent": lookupInt("Total messages sent, including deleted messages."),
		"archived":           lookupBool("Whether the thread is archived."), "locked": lookupBool("Whether the thread is locked."),
		"invitable":         lookupBool("Whether non-moderators can invite members to this private thread."),
		"archive_timestamp": lookupString("When the archive status last changed."), "create_timestamp": lookupString("When the thread was created, if available."),
		"auto_archive_duration": lookupInt("Minutes of inactivity before archiving the thread."),
		"bot_join_timestamp":    lookupString("When the bot last joined the thread, if membership is returned."),
		"bot_member_flags":      lookupInt("Bot thread membership flags, if returned."),
	}
	if view == channelViewWithParents {
		columns["default_tag_setting"] = lookupString("Post tag matching mode reported by Discord, usually `match_all` or `match_some`. This [v10 OpenAPI](https://github.com/discord/discord-api-spec#spec-conventions) field is null when absent. An invalid response returns null with a warning for the affected channel.")
	}
	return columns
}

func (a *channelDetails) fields(view channelView, diags *diag.Diagnostics) (lookupFields, error) {
	if !validSnowflake(a.ID) {
		return nil, fmt.Errorf("missing or invalid channel ID")
	}
	perms, err := permissionsFromOverwrites(a.PermissionOverwrites)
	if err != nil {
		return nil, err
	}
	tags, err := lookupList(tagColumns(), a.AvailableTags, func(tag forumTagWire) lookupFields {
		return lookupFields{"id": types.StringValue(tag.ID), "name": types.StringValue(tag.Name), "moderated": types.BoolValue(tag.Moderated), "emoji_id": types.StringPointerValue(tag.EmojiID), "emoji_name": types.StringPointerValue(tag.EmojiName)}
	})
	if err != nil {
		return nil, err
	}
	v := lookupFields{
		"id": types.StringValue(a.ID), "server_id": types.StringPointerValue(a.GuildID), "name": types.StringPointerValue(a.Name), "topic": types.StringPointerValue(a.Topic),
		"type": types.Int64Value(int64(a.Type)), "nsfw": types.BoolValue(a.NSFW), "position": types.Int64Value(a.Position),
		"parent_id": types.StringPointerValue(a.ParentID), "permissions": perms, "last_message_id": types.StringPointerValue(a.LastMessageID), "last_pin_timestamp": types.StringPointerValue(a.LastPinTimestamp),
		"flags": types.Int64Value(a.Flags), "is_spoiler_channel": types.BoolValue(a.Flags&channelFlagSpoiler != 0),
		"rate_limit_per_user": types.Int64Value(a.RateLimitPerUser), "bitrate": types.Int64Null(), "user_limit": types.Int64Null(),
		"rtc_region": types.StringPointerValue(a.RTCRegion), "video_quality_mode": types.Int64Null(),
		"default_auto_archive_duration": types.Int64Null(), "default_thread_rate_limit_per_user": types.Int64Null(),
		"default_sort_order": types.Int64PointerValue(a.DefaultSortOrder), "default_forum_layout": types.Int64Null(),
		"require_tag": types.BoolValue(a.Flags&forumChannelFlagRequireTag != 0), "hide_media_download_options": types.BoolValue(a.Flags&channelFlagHideMediaDownloads != 0),
		"default_reaction_emoji_id": types.StringNull(), "default_reaction_emoji_name": types.StringNull(), "available_tags": tags, "applied_tags": stringSetValue(a.AppliedTags),
		"owner_id": types.StringPointerValue(a.OwnerID), "pinned": types.BoolValue(a.Flags&channelFlagPinned != 0),
		"message_count": types.Int64PointerValue(a.MessageCount), "member_count": types.Int64PointerValue(a.MemberCount), "total_message_sent": types.Int64PointerValue(a.TotalMessageSent),
		"archived": types.BoolNull(), "locked": types.BoolNull(), "invitable": types.BoolNull(), "archive_timestamp": types.StringNull(), "create_timestamp": types.StringNull(), "auto_archive_duration": types.Int64Null(),
		"bot_join_timestamp": types.StringNull(), "bot_member_flags": types.Int64Null(),
	}
	if view == channelViewWithParents {
		mode, err := decodeTagSetting(a.DefaultTagSetting)
		// Preserve new modes on post channels. For other types, only
		// expose a known mode actually present in the response.
		post := a.Type == channelTypeForum || a.Type == channelTypeMedia
		if err != nil || !post && known(mode) && !validTagSetting(mode.ValueString()) {
			diags.AddWarning("Invalid default_tag_setting", fmt.Sprintf("Discord returned an unexpected tag setting for channel %s. Reporting null for that field. Verify the setting in Discord before using it.", a.ID))
			mode = types.StringNull()
		}
		v["default_tag_setting"] = mode
	}
	switch a.Type {
	case channelTypeVoice, channelTypeStage:
		v["bitrate"] = types.Int64Value(a.Bitrate)
		v["user_limit"] = types.Int64Value(a.UserLimit)
		if a.VideoQualityMode != 0 {
			v["video_quality_mode"] = types.Int64Value(a.VideoQualityMode)
		}
	case channelTypeText, channelTypeNews, channelTypeForum, channelTypeMedia:
		v["default_thread_rate_limit_per_user"] = types.Int64Value(a.DefaultThreadRateLimitPerUser)
		if a.DefaultAutoArchiveDuration != 0 {
			v["default_auto_archive_duration"] = types.Int64Value(a.DefaultAutoArchiveDuration)
		}
		if a.Type == channelTypeForum {
			v["default_forum_layout"] = types.Int64Value(a.DefaultForumLayout)
		}
	}
	if e := a.DefaultReactionEmoji; e != nil {
		v["default_reaction_emoji_id"] = types.StringPointerValue(e.EmojiID)
		v["default_reaction_emoji_name"] = types.StringPointerValue(e.EmojiName)
	}
	if m := a.ThreadMetadata; m != nil {
		v["archived"] = types.BoolValue(m.Archived)
		v["locked"] = types.BoolValue(m.Locked)
		v["invitable"] = types.BoolPointerValue(m.Invitable)
		v["archive_timestamp"] = nullIfEmpty(&m.ArchiveTimestamp)
		v["create_timestamp"] = types.StringPointerValue(m.CreateTimestamp)
		v["auto_archive_duration"] = types.Int64Value(m.AutoArchiveDuration)
	}
	if member := a.Member; member != nil {
		v["bot_join_timestamp"] = nullIfEmpty(&member.JoinTimestamp)
		v["bot_member_flags"] = types.Int64Value(member.Flags)
	}
	return v, nil
}

func NewChannelDataSource() datasource.DataSource {
	attrs := channelViewWithParents.columns()
	attrs["channel_id"] = lookupID("channel or thread")
	attrs["category"] = lookupString("Parent ID, retained for compatibility. For threads, this is the parent channel ID.")
	return &lookupDataSource{
		name: "channel", description: "Reads a [channel or thread](https://docs.discord.com/developers/resources/channel#get-channel) visible to the bot. Requires `VIEW_CHANNEL` for guild channels.",
		attributes: attrs,
		readWithDiagnostics: func(ctx context.Context, c *client.Client, v lookupFields, diags *diag.Diagnostics) error {
			var a channelDetails
			// A missing or null type must not become GUILD_TEXT (type 0).
			a.Type = -1
			if err := c.Get(ctx, channelPath(v.text("channel_id")), &a); err != nil {
				return err
			}
			if a.ID != v.text("channel_id") {
				return fmt.Errorf("received a different channel ID from Discord")
			}
			if a.Type < 0 {
				return fmt.Errorf("missing or invalid channel type in Discord response")
			}
			fields, err := a.fields(channelViewWithParents, diags)
			if err != nil {
				return err
			}
			maps.Copy(v, fields)
			v["category"] = v["parent_id"]
			return nil
		},
	}
}

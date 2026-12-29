package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// Discord channel type ids. A guild channel's kind is the integer `type`; the
// provider exposes a typed resource per kind and always sends the right one.
const (
	channelTypeText     = 0
	channelTypeVoice    = 2
	channelTypeCategory = 4
	channelTypeNews     = 5  // GUILD_ANNOUNCEMENT
	channelTypeStage    = 13 // GUILD_STAGE_VOICE
	channelTypeForum    = 15 // GUILD_FORUM
	channelTypeMedia    = 16 // GUILD_MEDIA
)

// permissionOverwrite is a channel permission overwrite (allow/deny are decimal
// string bitfields; type is 0 for a role, 1 for a member).
type permissionOverwrite struct {
	ID    string `json:"id"`
	Type  int    `json:"type"`
	Allow string `json:"allow"`
	Deny  string `json:"deny"`
}

// channelAttributes mirrors the common fields of a Discord channel object across
// the guild channel kinds, including forum and media channels.
type channelAttributes struct {
	Flags                         int64                     `json:"flags"`
	DefaultSortOrder              *int64                    `json:"default_sort_order"`
	DefaultForumLayout            int64                     `json:"default_forum_layout"`
	DefaultReactionEmoji          *forumDefaultReactionWire `json:"default_reaction_emoji"`
	AvailableTags                 []forumTagWire            `json:"available_tags"`
	ID                            string                    `json:"id"`
	Type                          int                       `json:"type"`
	GuildID                       *string                   `json:"guild_id"`
	Name                          *string                   `json:"name"`
	Topic                         *string                   `json:"topic"`
	NSFW                          bool                      `json:"nsfw"`
	Position                      int64                     `json:"position"`
	ParentID                      *string                   `json:"parent_id"`
	RateLimitPerUser              int64                     `json:"rate_limit_per_user"`
	Bitrate                       int64                     `json:"bitrate"`
	UserLimit                     int64                     `json:"user_limit"`
	RTCRegion                     *string                   `json:"rtc_region"`
	VideoQualityMode              int64                     `json:"video_quality_mode"`
	DefaultAutoArchiveDuration    int64                     `json:"default_auto_archive_duration"`
	DefaultThreadRateLimitPerUser int64                     `json:"default_thread_rate_limit_per_user"`
	PermissionOverwrites          []permissionOverwrite     `json:"permission_overwrites"`
}

// Both the channel default and an individual thread search use this exact enum.
func validTagSetting(s string) bool { return s == "match_all" || s == "match_some" }

// guildChannelsPath is the create/list endpoint for a guild's channels.
func guildChannelsPath(guildID string) string {
	return "/guilds/" + guildID + "/channels"
}

// channelPath is the read/update/delete endpoint for a single channel.
func channelPath(id string) string {
	return "/channels/" + id
}

// A create response must distinguish an explicit GUILD_TEXT (zero) from
// an omitted type. Like an int, keep the last number if a repeated key is null.
type channelCreateType struct {
	value   int
	present bool
}

func (t *channelCreateType) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	if err := json.Unmarshal(data, &t.value); err != nil {
		return errors.New("expected an integer for the channel type")
	}
	t.present = true
	return nil
}

func createGuildChannel(ctx context.Context, c *client.Client, guildID string, body map[string]any) (channelAttributes, bool, error) {
	type channelCreateResponse struct {
		channelAttributes
		ReportedType channelCreateType `json:"type"`
	}
	var created channelCreateResponse
	err := c.Write(ctx, "POST", guildChannelsPath(guildID), body, &created)
	created.Type = created.ReportedType.value
	return created.channelAttributes, created.ReportedType.present, err
}

// readChannel GETs a channel by id.
func readChannel(ctx context.Context, c *client.Client, id string) (*channelAttributes, error) {
	// GUILD_TEXT is zero. A missing or null type must not confirm it.
	a := channelAttributes{Type: -1}
	if err := c.Get(ctx, channelPath(id), &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// Confirm the POST identity before a follow-up write. Only return diagnostic
// text authored here, since read errors can include the response body.
func confirmCreatedChannel(ctx context.Context, c *client.Client, id, guildID string, kind int) (*channelAttributes, string) {
	a, err := readChannel(ctx, c, id)
	if err == nil && verifyGuildChannel(a, id, guildID, kind) == nil {
		return a, ""
	}
	if err != nil {
		return nil, newChannelReadFailure(err)
	}
	return nil, "Discord did not confirm the new channel's ID, guild and type."
}

// Create follow-ups need only the numeric response codes. The client error
// can also contain a URL, the submitted status or the entire response body.
func channelCreateHTTPStatus(err error) string {
	var api *client.APIError
	if errors.As(err, &api) {
		return fmt.Sprintf("HTTP %d (code %d)", api.StatusCode, api.Code)
	}
	return ""
}

func newChannelReadFailure(err error) string {
	if status := channelCreateHTTPStatus(err); status != "" {
		return "Discord returned " + status + " when reading the new channel."
	}
	var syntax *json.SyntaxError
	var field *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &field) {
		return "Could not decode the Discord response for the new channel."
	}
	return "Could not read the new channel details."
}

// Only the final read follows a saved binding. Preserve identity errors
// built from the validated ID and numeric types, never raw permission data.
func channelReadAfterCreateError(err error) string {
	var identity channelIdentityProblem
	if errors.As(err, &identity) {
		return identity.Error()
	}
	return newChannelReadFailure(err) + " The channel ID was saved. Check the channel and bot access in Discord."
}

const categorySyncDescription = "On create or update, `true` replaces all channel permission overwrites with the current parent category's list, even when empty. " +
	"Conflicts with `permissions` and separate `discord_channel_permission` overwrites. Later permission drift does not trigger a copy. " +
	"A failed or skipped copy records `false` in state. Verify the channel, category and permissions, then review a fresh plan with refresh enabled. " +
	"Never apply a replacement plan to resume syncing. Run `untaint` after verifying the channel ID. Do not add this attribute to `ignore_changes`, which hides the pending copy. " +
	"Keep `true` to plan the copy or set `false` to skip it. For older failures still recorded as `true`, apply `false` and then `true` in separate reviewed steps only if the copy is still needed."

// An omitted overwrite type must not turn into a role (zero). A repeated
// field must not replace an earlier identity or list with a different one.
type categorySyncField[T any] struct {
	value T
	set   bool
}

func (f *categorySyncField[T]) UnmarshalJSON(data []byte) error {
	if f.set || string(data) == "null" {
		return errors.New("duplicate or null category field")
	}
	f.set = true
	return json.Unmarshal(data, &f.value)
}

// syncPermsWithCategory replaces all child overwrites. Only a confirmed
// category with an explicit array (possibly empty) can authorize that write.
func syncPermsWithCategory(ctx context.Context, c *client.Client, channelID, parentID, guildID string) error {
	if parentID == "" {
		return nil
	}
	if !validSnowflakes(channelID, parentID, guildID) || channelID == parentID {
		return errors.New("check the channel, category and guild IDs. No permission update was sent")
	}
	type overwrite struct {
		ID    categorySyncField[string] `json:"id"`
		Type  categorySyncField[int]    `json:"type"`
		Allow categorySyncField[string] `json:"allow"`
		Deny  categorySyncField[string] `json:"deny"`
	}
	var parent struct {
		channelAttributes
		ID         categorySyncField[string]      `json:"id"`
		GuildID    categorySyncField[string]      `json:"guild_id"`
		Type       categorySyncField[int]         `json:"type"`
		Overwrites categorySyncField[[]overwrite] `json:"permission_overwrites"`
	}
	if err := c.Get(ctx, channelPath(parentID), &parent); err != nil {
		return categoryRequestError(err, http.MethodGet)
	}
	// Gateway-only CHANNEL_OBFUSCATED carries placeholder permissions.
	const obfuscated = 1 << 17
	if parent.ID.value != parentID || parent.GuildID.value != guildID || parent.Type.value != channelTypeCategory || parent.Flags&obfuscated != 0 {
		return errors.New("could not confirm the requested category ID, guild and type. No permission update was sent")
	}
	list := parent.Overwrites.value
	if list == nil || len(list) > 100 {
		return errors.New("expected an explicit category permission_overwrites array with at most 100 entries. No permission update was sent")
	}
	// Discord returns variable-length decimal strings. Preserve neutral
	// overwrites and future permission bits without converting to uint64.
	validBits := func(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }
	seen := make(map[string]bool, len(list))
	out := make([]permissionOverwrite, len(list))
	for i, entry := range list {
		id, kind := entry.ID.value, entry.Type.value
		allow, deny := entry.Allow.value, entry.Deny.value
		if !validSnowflake(id) || seen[id] || !entry.Type.set || (kind != overwriteTypeRole && kind != overwriteTypeUser) ||
			!validBits(allow) || !validBits(deny) {
			return errors.New("invalid or duplicate category permission overwrite. No permission update was sent")
		}
		seen[id] = true
		out[i] = permissionOverwrite{ID: id, Type: kind, Allow: allow, Deny: deny}
	}
	if err := c.Write(ctx, "PATCH", channelPath(channelID), map[string]any{"permission_overwrites": out}, nil); err != nil {
		return categoryRequestError(err, http.MethodPatch)
	}
	return nil
}

const categorySyncRecovery = "Review a fresh plan with refresh enabled before applying. Set sync_perms_with_category to false to skip the copy. " +
	"If the plan replaces a new channel, do not apply it. Verify the channel ID, run untaint for this resource and plan again."

// An ordinary channel edit may already have succeeded. Refresh cannot
// infer whether the copy happened. Keep the binding and make the configured
// opt-in visible in the next plan, even if a PATCH response was lost.
func categorySyncFailed(ctx context.Context, state *tfsdk.State, d *diag.Diagnostics, err error) {
	d.AddError("Unable to sync channel permissions with category", strings.TrimSuffix(err.Error(), ".")+
		". The channel may already have changed. Check the channel and category permissions in Discord now. "+
		categorySyncRecovery)
	d.Append(state.SetAttribute(ctx, path.Root("sync_perms_with_category"), false)...)
}

// A channel edit without a clear rejection may already have moved the channel.
// Refresh would then show the new category next to an unchanged true, and the
// missing copy would never appear in a plan.
func channelEditFailed(ctx context.Context, err error, sync types.Bool, category types.String, state *tfsdk.State, d *diag.Diagnostics) {
	var api *client.APIError
	if !sync.ValueBool() || category.ValueString() == "" || errors.As(err, &api) && api.StatusCode >= 400 && api.StatusCode < 500 {
		return
	}
	categorySyncSkipped(ctx, state, d)
}

func categorySyncSkipped(ctx context.Context, state *tfsdk.State, d *diag.Diagnostics) {
	d.AddWarning("Category permissions not synced", "The channel may already have changed, but its permissions were not copied from the category. "+
		"State now records sync_perms_with_category as false. Check the channel and category permissions in Discord now. "+categorySyncRecovery)
	d.Append(state.SetAttribute(ctx, path.Root("sync_perms_with_category"), false)...)
}

func categoryRequestError(err error, method string) error {
	// Keep the verified route, numeric codes and safe field hints without
	// suggesting that the user repeat an unconfirmed permission change.
	var api *client.APIError
	var detail string
	if errors.As(err, &api) {
		safe := sanitizedChannelAPIError(api)
		detail = fmt.Sprintf("discord API %s %s: status %d", safe.Method, safe.Path, safe.StatusCode)
		if safe.Code != 0 {
			detail += fmt.Sprintf(" (code %d)", safe.Code)
		}
		detail += ": " + safe.Body + ". "
	}
	if method == http.MethodGet {
		return errors.New(detail + "Could not read the category and its permission overwrites. No permission update was sent.")
	}
	if api != nil && api.StatusCode >= 400 && api.StatusCode < 500 {
		return errors.New(detail + "Discord rejected the permission PATCH.")
	}
	return errors.New(detail + "Discord may have applied the permission PATCH.")
}

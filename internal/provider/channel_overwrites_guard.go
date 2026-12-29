package provider

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// Share the pre-update GET with flag merging and the forum checks. The final
// read still needs a new response, after all writes.
type channelUpdateRead struct {
	channelAttributes
	DefaultTagSetting json.RawMessage `json:"default_tag_setting"`
}

// Discord replaces the entire list. An unrelated edit must not replay it,
// even when the configuration explicitly manages permissions.
func prepareChannelOverwrites(ctx context.Context, c *client.Client, req resource.UpdateRequest, resp *resource.UpdateResponse, body map[string]any, planned types.Object) *channelUpdateRead {
	d := &resp.Diagnostics
	if d.HasError() || planned.IsNull() {
		return nil
	}
	var id, guild, priorID, priorGuild types.String
	var prior types.Object
	p := path.Root("permissions")
	d.Append(req.Plan.GetAttribute(ctx, path.Root("id"), &id)...)
	d.Append(req.Plan.GetAttribute(ctx, path.Root("server_id"), &guild)...)
	d.Append(req.State.GetAttribute(ctx, path.Root("id"), &priorID)...)
	d.Append(req.State.GetAttribute(ctx, path.Root("server_id"), &priorGuild)...)
	d.Append(req.State.GetAttribute(ctx, p, &prior)...)
	if d.HasError() {
		return nil
	}
	kind, ok := body["type"].(int)
	if !ok || !validSnowflakes(id.ValueString(), guild.ValueString()) || !id.Equal(priorID) || !guild.Equal(priorGuild) {
		d.AddError("Unexpected channel identity", "The plan and state must identify the same channel and guild. No update was sent.")
		return nil
	}

	// Only the plan reflects lifecycle.ignore_changes, including individual
	// maps and entry fields. Compare the effective bitfields so key aliases stay valid.
	want, err := overwritesFromPermissions(planned)
	if planned.IsUnknown() || prior.IsUnknown() || err != nil {
		d.AddError("Invalid channel permissions", "Could not resolve the planned permission overwrites. No update was sent. Review a fresh plan.")
		return nil
	}

	current, reason := readChannelOverwrites(ctx, c, id.ValueString(), guild.ValueString(), kind)
	if reason != "" {
		d.AddError("Unable to verify channel permissions", reason+" No update was sent. Check the channel in Discord and review a fresh plan.")
		return nil
	}
	actual, err := permissionsFromOverwritesKeeping(current.PermissionOverwrites, prior)
	if err != nil {
		d.AddError("Unable to verify channel permissions", "Could not decode the current permission overwrites. No update was sent. Review a fresh plan.")
		return nil
	}
	// Taking over an unmanaged or imported channel explicitly replaces its
	// list. Once managed, the plan must still describe the starting point.
	if !prior.IsNull() && !actual.Equal(prior) {
		d.Append(resp.State.SetAttribute(ctx, p, actual)...)
		d.AddError("Channel permissions changed since planning", "No update was sent. Review a fresh plan before replacing the current permission overwrites.")
		return nil
	}
	observed, err := overwritesFromPermissions(actual)
	if err != nil {
		d.AddError("Unable to verify channel permissions", "Could not compare the current permission overwrites. No update was sent. Review a fresh plan.")
		return nil
	}
	if !slices.Equal(want, observed) {
		body["permission_overwrites"] = want
	}
	return current
}

// Require explicit identity and an unambiguous array. In particular, text
// channels and role overwrites both have type zero, and [] authorizes a clear.
func readChannelOverwrites(ctx context.Context, c *client.Client, id, guild string, kind int) (*channelUpdateRead, string) {
	type overwrite struct {
		ID    categorySyncField[string] `json:"id"`
		Type  categorySyncField[int]    `json:"type"`
		Allow categorySyncField[string] `json:"allow"`
		Deny  categorySyncField[string] `json:"deny"`
	}
	var response struct {
		channelUpdateRead
		ID         categorySyncField[string]      `json:"id"`
		GuildID    categorySyncField[string]      `json:"guild_id"`
		Type       categorySyncField[int]         `json:"type"`
		Flags      categorySyncField[int64]       `json:"flags"`
		Overwrites categorySyncField[[]overwrite] `json:"permission_overwrites"`
	}
	if err := c.Get(ctx, channelPath(id), &response); err != nil {
		if status := channelCreateHTTPStatus(err); status != "" {
			return nil, "Discord returned " + status + " when reading the channel."
		}
		return nil, "Could not read the channel and its permission overwrites."
	}
	const obfuscated = 1 << 17
	list := response.Overwrites.value
	if response.ID.value != id || response.GuildID.value != guild || !response.Type.set || response.Type.value != kind ||
		response.Flags.value&obfuscated != 0 {
		return nil, "Discord did not confirm the channel ID, guild and type."
	}
	if list == nil {
		// Only requests are limited to 100 entries. A larger list must stay editable.
		return nil, "Expected an explicit permission_overwrites array."
	}
	current := &response.channelUpdateRead
	current.ID, current.GuildID, current.Type, current.Flags = id, &response.GuildID.value, kind, response.Flags.value
	if !response.Flags.set {
		current.Flags = -1
	}
	current.PermissionOverwrites = make([]permissionOverwrite, len(list))
	seen := make(map[string]bool, len(list))
	for i, entry := range list {
		target, typ := entry.ID.value, entry.Type.value
		if !validSnowflake(target) || seen[target] || !entry.Type.set || (typ != overwriteTypeRole && typ != overwriteTypeUser) ||
			entry.Allow.value == "" || entry.Deny.value == "" {
			return nil, "Discord returned an invalid or duplicate permission overwrite."
		}
		seen[target] = true
		current.PermissionOverwrites[i] = permissionOverwrite{ID: target, Type: typ, Allow: entry.Allow.value, Deny: entry.Deny.value}
	}
	return current, ""
}

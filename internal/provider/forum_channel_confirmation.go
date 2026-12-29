package provider

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// Decode only the identity and the new tag field from a write. Discord
// may omit unrelated attributes, or send an unexpected shape for them.
type postChannelWrite struct {
	ID                string          `json:"id"`
	Type              *int            `json:"type"`
	GuildID           *string         `json:"guild_id"`
	DefaultTagSetting json.RawMessage `json:"default_tag_setting"`
}

// The first complete GET establishes visibility, independently of whether
// Discord reports the optional setting. Older and imported states have no key.
const forumPendingRead = "forum_pending_read_v1"

const forumReadRecovery = "The forum ID is still bound. Discard any replacement plan. Restore access with the original bot and refresh. " + forumLossRecovery

const forumLossRecovery = "A 404 or missing access alone never proves deletion. Only after independently confirming deletion of this exact forum ID in the original guild for that bot, " +
	"make a protected state backup, remove only that binding with `tofu state rm ADDRESS` or `terraform state rm ADDRESS`, and review a fresh plan. Never force recreation."

func checkForumRead(pending []byte, d diag.Diagnostics) diag.Diagnostics {
	if len(pending) > 0 {
		d.AddError("New forum not yet verified", forumReadRecovery)
	}
	return d
}

func (r *forumChannelResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	resp.Diagnostics.Append(checkForumRead(req.Private.GetKey(ctx, forumPendingRead))...)
	if resp.Diagnostics.HasError() || req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.Plan.Raw.Equal(req.State.Raw) {
		return
	}

	// With unmanaged tags, the CLI can propose null for a non-empty list.
	// The framework then marks unrelated computed values unknown. Keep them
	// unknown on real edits: changing require_tag, for example, changes flags.
	if req.Config.Raw.IsNull() || !req.Config.Raw.IsFullyKnown() {
		return
	}
	var config, plan, state types.Object
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	configured, previous := config.Attributes(), state.Attributes()
	if !configured["available_tags"].IsNull() || len(previous["available_tags"].(types.List).Elements()) == 0 {
		return
	}

	attributes := req.Plan.Schema.GetAttributes()
	for name, next := range plan.Attributes() {
		if next.IsUnknown() && configured[name].IsNull() && attributes[name].IsComputed() {
			continue
		}
		if !next.Equal(previous[name]) {
			return
		}
	}
	resp.Plan.Raw = req.State.Raw.Copy()
}

func (r *forumChannelResource) missing(err error, id string) bool {
	if r.kind == channelTypeMedia {
		return notFound(err)
	}
	var api *client.APIError
	return errors.As(err, &api) && api.Path == channelPath(id) && api.StatusCode == http.StatusNotFound && api.Code == 10003
}

func decodeTagSetting(raw json.RawMessage) (types.String, error) {
	var mode *string
	if len(raw) != 0 && json.Unmarshal(raw, &mode) != nil {
		return types.StringNull(), forumReadProblem("invalid default_tag_setting response, expected a string or null")
	}
	return types.StringPointerValue(mode), nil
}

// Only provider-authored messages may describe invalid read results. A
// transport or decoding error can also contain a URL or part of the body.
type forumReadProblem string

func (p forumReadProblem) Error() string { return string(p) }

func (r *forumChannelResource) requestError(err error) string {
	if r.kind == channelTypeForum {
		return forumRequestError(err)
	}
	return err.Error()
}

func forumRequestError(err error) string {
	var problem forumReadProblem
	if errors.As(err, &problem) {
		return problem.Error()
	}
	var api *client.APIError
	if !errors.As(err, &api) {
		if errors.Is(err, context.DeadlineExceeded) {
			return "The request timed out. Check the forum in Discord before retrying."
		}
		if errors.Is(err, context.Canceled) {
			return "The request was canceled. Check the forum in Discord before retrying."
		}
		var syntax *json.SyntaxError
		var field *json.UnmarshalTypeError
		if errors.As(err, &syntax) || errors.As(err, &field) {
			return "Could not decode the Discord response. Check the forum in Discord before retrying."
		}
		return "Could not confirm the Discord response. Check the forum in Discord before retrying."
	}
	return channelAPIError(api)
}

func channelAPIError(api *client.APIError) string {
	safe := sanitizedChannelAPIError(api)
	return safe.Error()
}

// Never copy the response body or an unverified route into a diagnostic.
func sanitizedChannelAPIError(api *client.APIError) client.APIError {
	safe := *api
	switch safe.Method {
	case http.MethodGet, http.MethodPost, http.MethodPatch, http.MethodDelete:
	default:
		safe.Method = "request"
	}
	parts := strings.Split(safe.Path, "/")
	switch {
	case len(parts) == 3 && parts[0] == "" && parts[1] == "channels" && validSnowflake(parts[2]):
	case len(parts) == 4 && parts[0] == "" && parts[1] == "guilds" && validSnowflake(parts[2]) && parts[3] == "channels":
	default:
		safe.Path = "(forum channel)"
	}
	switch api.Code {
	case 10003:
		safe.Body = "Unknown channel. Check the ID and bot access"
	case 50001, 50013:
		safe.Body = "Check the bot's access and permissions for the guild and channel"
	case 50035:
		safe.Body = "Invalid form body or content type"
		if fields := forumFormFields(api.Body); len(fields) != 0 {
			safe.Body += ". Check these fields: " + strings.Join(fields, ", ")
		}
	default:
		safe.Body = "Discord response body omitted"
	}
	return safe
}

// Discord's 50035 errors use nested objects keyed by field and array index.
// Construct hints from the wire schema only. Never echo keys, array indexes,
// error messages or values, even if they look like familiar field names.
func forumFormFields(body string) []string {
	var response map[string]any
	if json.Unmarshal([]byte(body), &response) != nil {
		return nil
	}
	fields, _ := response["errors"].(map[string]any)
	if len(fields) == 0 {
		return nil
	}
	names := make(map[string]struct{})
	record := func(name string, node map[string]any) {
		issues, _ := node["_errors"].([]any)
		for _, issue := range issues {
			detail, _ := issue.(map[string]any)
			_, code := detail["code"].(string)
			_, message := detail["message"].(string)
			if code && message {
				names[name] = struct{}{}
				return
			}
		}
	}
	check := func(prefix string, parent map[string]any, keys ...string) {
		for _, key := range keys {
			node, _ := parent[key].(map[string]any)
			record(prefix+key, node)
		}
	}
	check("", fields, "type", "name", "topic", "position", "parent_id", "nsfw", "flags",
		"rate_limit_per_user", "default_auto_archive_duration", "default_thread_rate_limit_per_user",
		"default_sort_order", "default_forum_layout", "default_tag_setting",
		"default_reaction_emoji", "available_tags", "permission_overwrites")
	emoji, _ := fields["default_reaction_emoji"].(map[string]any)
	check("default_reaction_emoji.", emoji, "emoji_id", "emoji_name")
	for key, columns := range map[string][]string{
		"available_tags":        {"id", "name", "moderated", "emoji_id", "emoji_name"},
		"permission_overwrites": {"id", "type", "allow", "deny"},
	} {
		rows, _ := fields[key].(map[string]any)
		for index, row := range rows {
			n, err := strconv.ParseUint(index, 10, 31)
			if err != nil || strconv.FormatUint(n, 10) != index {
				continue
			}
			item, _ := row.(map[string]any)
			record(key+"[]", item)
			check(key+"[].", item, columns...)
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// Return visibility separately from diagnostics. A confirmed channel can
// still have the wrong setting, which must fail the write with its real value.
func (r *forumChannelResource) readApplied(ctx context.Context, model postChannelModel, setting types.String, echo json.RawMessage, state *tfsdk.State, d *diag.Diagnostics) bool {
	current, err := r.readInto(ctx, model)
	reported := current != nil && len(current.DefaultTagSetting) > 0
	if err != nil {
		d.AddError("Unable to read forum or media channel after write", r.requestError(err))
	} else {
		save := state.Set(ctx, model)
		d.Append(save...)
		if save.HasError() {
			return false
		}
	}
	forum, ok := model.(*forumChannelResourceModel)
	if !ok || !known(setting) || reported && err == nil && setting.Equal(forum.DefaultTagSetting) {
		return err == nil
	}

	cause := "Discord reported a different value."
	if forum.DefaultTagSetting.IsNull() {
		cause = "Discord reported explicit null."
	}
	if !reported || err != nil {
		// An absent or unreadable GET cannot undo concrete evidence from
		// the write. Only a new, explicit observation can supersede it.
		posted, decodeErr := decodeTagSetting(echo)
		switch {
		case decodeErr != nil:
			cause = "The write response contained an invalid value and the read did not confirm the requested mode."
		case len(echo) > 0 && !setting.Equal(posted):
			d.Append(state.SetAttribute(ctx, path.Root("default_tag_setting"), posted)...)
			cause = "The write returned a different value and the read did not supersede it."
			if posted.IsNull() {
				cause = "The write returned explicit null and the read did not supersede it."
			}
		case err != nil:
			return false
		case len(echo) > 0 && setting.Equal(posted):
			cause = "The write reported the requested mode, but Discord omitted the field from the subsequent read. The saved setting could not be confirmed."
		default:
			cause = "Discord omitted the field from the read response. Whether it took effect is unknown."
		}
	}
	d.AddAttributeError(path.Root("default_tag_setting"), "Unconfirmed forum tag setting", "Discord did not confirm default_tag_setting. "+cause+" Check the forum ID and guild before retrying. Do not apply a replacement plan.")
	return err == nil
}

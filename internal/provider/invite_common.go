package provider

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// Guild and channel listings also include metadata that is often absent when
// resolving a code. Pointers distinguish missing values from unlimited invites.
type inviteWire struct {
	Code                     string         `json:"code"`
	Type                     *int64         `json:"type"`
	GuildID                  *string        `json:"guild_id"`
	Guild                    *inviteObject  `json:"guild"`
	Channel                  *inviteObject  `json:"channel"`
	Inviter                  *inviteObject  `json:"inviter"`
	TargetType               *int64         `json:"target_type"`
	TargetUser               *inviteObject  `json:"target_user"`
	TargetApplication        *inviteObject  `json:"target_application"`
	Flags                    *int64         `json:"flags"`
	Roles                    []inviteObject `json:"roles"`
	ExpiresAt                *string        `json:"expires_at"`
	CreatedAt                *string        `json:"created_at"`
	Uses                     *int64         `json:"uses"`
	MaxUses                  *int64         `json:"max_uses"`
	MaxAge                   *int64         `json:"max_age"`
	Temporary                *bool          `json:"temporary"`
	ApproximateMemberCount   *int64         `json:"approximate_member_count"`
	ApproximatePresenceCount *int64         `json:"approximate_presence_count"`
	GuildScheduledEvent      *inviteObject  `json:"guild_scheduled_event"`
}

type inviteObject struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

func (o *inviteObject) id() types.String {
	if o == nil || o.ID == "" {
		return types.StringNull()
	}
	return types.StringValue(o.ID)
}

func (inv inviteWire) guildID() types.String {
	if inv.GuildID != nil {
		return types.StringPointerValue(inv.GuildID)
	}
	return inv.Guild.id()
}

func (inv *inviteWire) loadMetadata(ctx context.Context, c *client.Client) error {
	byCode := func(i *inviteWire) string { return i.Code }
	listed, err := findInList(ctx, c, "/channels/"+inv.Channel.ID+"/invites", inv.Code, byCode)
	// A bot with Manage Guild may be able to revoke and inspect invites
	// without having Manage Channels on this particular channel.
	var apiErr *client.APIError
	if guildID := inv.guildID(); !guildID.IsNull() && errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusForbidden {
		listed, err = findInList(ctx, c, "/guilds/"+guildID.ValueString()+"/invites", inv.Code, byCode)
	}
	if err != nil {
		return err
	}
	inv.Uses = cmp.Or(listed.Uses, inv.Uses)
	inv.MaxUses = cmp.Or(listed.MaxUses, inv.MaxUses)
	inv.MaxAge = cmp.Or(listed.MaxAge, inv.MaxAge)
	inv.Temporary = cmp.Or(listed.Temporary, inv.Temporary)
	inv.CreatedAt = cmp.Or(listed.CreatedAt, inv.CreatedAt)
	return nil
}

func (inv inviteWire) roleIDs(ctx context.Context) (types.Set, error) {
	ids := make([]string, 0, len(inv.Roles))
	for _, role := range inv.Roles {
		ids = append(ids, role.ID)
	}
	set, failed := setOfStrings(ctx, ids)
	if failed {
		return set, fmt.Errorf("converting role_ids")
	}
	return set, nil
}

func invitePath(code string) string {
	return "/invites/" + url.PathEscape(code)
}

func inviteURL(code string) types.String {
	return types.StringValue("https://discord.gg/" + url.PathEscape(code))
}

func validInviteCode(code string) bool {
	return code != "" && code != "." && code != ".." && !strings.ContainsAny(code, "/\\?# \r\n\t")
}

func validInviteSnowflake(id string) bool {
	n, err := strconv.ParseUint(id, 10, 64)
	return err == nil && n != 0 && id[0] != '0'
}

type inviteStringValidator struct {
	valid       func(string) bool
	description string
}

var (
	inviteCodeValidator      = inviteStringValidator{validInviteCode, "Specify the invite code alone, without the URL."}
	inviteSnowflakeValidator = inviteStringValidator{validInviteSnowflake, "Specify a Discord snowflake ID as a positive decimal string."}
)

func (v inviteStringValidator) Description(context.Context) string { return v.description }
func (v inviteStringValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v inviteStringValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if value := req.ConfigValue; !value.IsNull() && !value.IsUnknown() && !v.valid(value.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid invite attribute", v.description)
	}
}

package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// Discord addresses invites by code. Only the list of users allowed to accept
// an invite can be edited in place. Voice targets are separate, immutable inputs.

var (
	_ resource.Resource                   = (*inviteResource)(nil)
	_ resource.ResourceWithConfigure      = (*inviteResource)(nil)
	_ resource.ResourceWithImportState    = (*inviteResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*inviteResource)(nil)
	_ resource.ResourceWithValidateConfig = (*inviteResource)(nil)
)

// NewInviteResource returns a new discord_invite resource.
func NewInviteResource() resource.Resource {
	return &inviteResource{}
}

type inviteResource struct {
	client *client.Client
}

type inviteResourceModel struct {
	ChannelID           types.String `tfsdk:"channel_id"`
	MaxAge              types.Int64  `tfsdk:"max_age"`
	MaxUses             types.Int64  `tfsdk:"max_uses"`
	Temporary           types.Bool   `tfsdk:"temporary"`
	Unique              types.Bool   `tfsdk:"unique"`
	Code                types.String `tfsdk:"code"`
	URL                 types.String `tfsdk:"url"`
	RoleIDs             types.Set    `tfsdk:"role_ids"`
	TargetType          types.Int64  `tfsdk:"target_type"`
	TargetUserID        types.String `tfsdk:"target_user_id"`
	TargetApplicationID types.String `tfsdk:"target_application_id"`
	TargetUserIDs       types.Set    `tfsdk:"target_user_ids"`
	GuildID             types.String `tfsdk:"guild_id"`
	InviterID           types.String `tfsdk:"inviter_id"`
	Flags               types.Int64  `tfsdk:"flags"`
	CreatedAt           types.String `tfsdk:"created_at"`
	ExpiresAt           types.String `tfsdk:"expires_at"`
}

func (r *inviteResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_invite"
}

func (r *inviteResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	fixedString := func(description string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: description,
			Computed:            true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates a guild channel invite. The bot needs **Create Instant Invite** to create it " +
			"and **Manage Channels** or **Manage Guild** to revoke it. Only `target_user_ids` can change in place. " +
			"Import using the invite code. Discord omits `unique` on read. Import needs **Manage Channels** or **Manage Guild** to recover " +
			"creation metadata when absent from the invite, and access to the target list to recover targeted users. " +
			"Omit unavailable creation settings until the bot has permission to read them and the state has been refreshed.",
		Attributes: map[string]schema.Attribute{
			"channel_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the channel the invite points to.",
				Required:            true,
				Validators:          []validator.String{inviteSnowflakeValidator},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"max_age": schema.Int64Attribute{
				MarkdownDescription: "Lifetime in seconds from 0 to 604800 (7 days). Defaults to 86400. 0 never expires. " +
					"An existing longer lifetime can stay unchanged until the invite needs replacement.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplaceIfConfigured()},
			},
			"max_uses": schema.Int64Attribute{
				MarkdownDescription: "Maximum number of uses from 0 to 100. Defaults to 0 for unlimited uses.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.Int64{int64Between(0, 100)},
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplaceIfConfigured()},
			},
			"temporary": schema.BoolAttribute{
				MarkdownDescription: "Whether the invite grants temporary membership. Defaults to false on creation.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown(), boolplanmodifier.RequiresReplaceIfConfigured()},
			},
			"unique": schema.BoolAttribute{
				MarkdownDescription: "Whether to always create a new invite. Targeted invites require a new code and default to true. " +
					"Other invites default to false and may reuse an existing code. Setting this creation option for the first time after import keeps the code.",
				Optional: true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplaceIf(
					func(_ context.Context, req planmodifier.BoolRequest, resp *boolplanmodifier.RequiresReplaceIfFuncResponse) {
						resp.RequiresReplace = !req.StateValue.IsNull()
					}, "Replace when changing an existing setting.", "Replace when changing an existing setting.",
				)},
			},
			"role_ids": schema.SetAttribute{
				MarkdownDescription: "Up to 250 snowflake IDs of roles granted automatically to a user who joins through this invite. " +
					"The bot needs **Manage Roles**. Each role must sit **below the bot's highest role**. Integration-managed roles cannot be granted. " +
					"Roles are granted **on join only** (existing members get nothing), and a granted role **stays** after " +
					"the invite expires or is deleted. Refreshed from the invite's `roles` on read, so a change made outside " +
					"Terraform shows as drift. If Discord omits `roles`, the configured value is kept. Changing the set creates a new invite.",
				ElementType:   types.StringType,
				Optional:      true,
				PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()},
			},
			"target_type": schema.Int64Attribute{
				MarkdownDescription: "Voice channel invite target. Set 1 for a stream with `target_user_id` or 2 for an embedded application with `target_application_id`.",
				Optional:            true,
				Validators:          []validator.Int64{int64OneOf(1, 2)},
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"target_user_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the user currently streaming in the voice channel. Requires `target_type = 1`.",
				Optional:            true,
				Validators:          []validator.String{inviteSnowflakeValidator},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"target_application_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of an application with Discord's EMBEDDED flag. Requires `target_type = 2`.",
				Optional:            true,
				Validators:          []validator.String{inviteSnowflakeValidator},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"target_user_ids": schema.SetAttribute{
				MarkdownDescription: "Complete set of user IDs allowed to see and accept the invite. Do not combine with `discord_invite_target_user` " +
					"for this invite. When adopting a list, include all current users first. Later plans remove users outside the set. " +
					"Omit to stop managing the list without changing it. An empty set is rejected because removing all targets may open the invite to everyone. " +
					"Revoke the invite to prevent all joins. Creation includes up to 1000 IDs immediately and adds any remaining IDs in batches of 1000. " +
					"Updates require the inviter or **Manage Guild**. IDs are stored in state.",
				ElementType: types.StringType,
				Optional:    true,
			},
			"guild_id":   fixedString("Snowflake ID of the guild the invite belongs to."),
			"inviter_id": fixedString("Snowflake ID of the user who created the invite."),
			"flags": schema.Int64Attribute{
				MarkdownDescription: "Guild invite flags. Bit 0 marks a guest invite for a voice channel.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"created_at": fixedString("ISO 8601 creation timestamp, when available."),
			"expires_at": fixedString("ISO 8601 expiration timestamp, or null if absent or permanent."),
			"code":       fixedString("The invite code."),
			"url":        fixedString("The full invite URL."),
		},
	}
}

func (r *inviteResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	r.client = c
}

func (r *inviteResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config inviteResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	config.validateTargets(&resp.Diagnostics)
}

// The channel documentation takes precedence over the wider range in
// Discord's preview OpenAPI schema. Earlier provider versions passed max_age
// through, so compare against prior state before rejecting a long lifetime.
func (r *inviteResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var config, prior inviteResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
		if resp.Diagnostics.HasError() {
			return
		}
		// Avoid replacing an imported link based on unavailable metadata.
		if (prior.MaxAge.IsNull() && known(config.MaxAge)) ||
			(prior.MaxUses.IsNull() && known(config.MaxUses)) ||
			(prior.Temporary.IsNull() && known(config.Temporary)) {
			resp.Diagnostics.AddError("Cannot verify Discord invite settings",
				"Grant Manage Channels or Manage Guild and refresh the state to read existing invite metadata, or omit unavailable max_age, max_uses and temporary settings.")
			return
		}
	}
	validateInviteAge(config.MaxAge, prior.MaxAge, &resp.Diagnostics)
}

func validateInviteAge(age, prior types.Int64, diags *diag.Diagnostics) {
	const maxAge = 604800
	if !known(age) || (age.ValueInt64() >= 0 && age.ValueInt64() <= maxAge) {
		return
	}
	if age.ValueInt64() > maxAge && age.Equal(prior) {
		diags.AddAttributeWarning(path.Root("max_age"), "Keeping existing Discord invite lifetime",
			"Discord documents a maximum lifetime of 604800 seconds. Omit max_age to keep this lifetime until replacement, or choose a supported value for a new invite.")
		return
	}
	diags.AddAttributeError(path.Root("max_age"), "Invalid Discord invite lifetime",
		"max_age must be between 0 and 604800 seconds (7 days) for new or replacement invites. Set 0 for no expiration or omit max_age to keep an existing lifetime.")
}

func (m inviteResourceModel) validateTargets(diags *diag.Diagnostics) {
	if known(m.TargetUserIDs) {
		if len(m.TargetUserIDs.Elements()) == 0 {
			diags.AddAttributeError(path.Root("target_user_ids"), "Empty invite target list",
				"Removing the last target user may open the invite to everyone. Revoke the invite to prevent all joins, or omit target_user_ids to leave the list unmanaged.")
		}
		if known(m.Unique) && !m.Unique.ValueBool() {
			diags.AddAttributeError(path.Root("unique"), "Targeted invites require a unique code",
				"Omit unique or set it to true when configuring target_user_ids to avoid reusing another invite.")
		}
	}
	if len(m.RoleIDs.Elements()) > 250 {
		diags.AddAttributeError(path.Root("role_ids"), "Too many roles", "An invite can grant at most 250 roles.")
	}
	for name, ids := range map[string]types.Set{"role_ids": m.RoleIDs, "target_user_ids": m.TargetUserIDs} {
		for _, id := range ids.Elements() {
			if id.IsNull() || (!id.IsUnknown() && !validInviteSnowflake(id.(types.String).ValueString())) {
				diags.AddAttributeError(path.Root(name), "Invalid invite ID", "Each element must be a Discord snowflake ID as a positive decimal string.")
				break
			}
		}
	}

	if m.TargetType.IsUnknown() || m.TargetUserID.IsUnknown() || m.TargetApplicationID.IsUnknown() {
		return
	}
	switch m.TargetType.ValueInt64() {
	case 1:
		if m.TargetUserID.IsNull() || !m.TargetApplicationID.IsNull() {
			diags.AddAttributeError(path.Root("target_type"), "Invalid stream target", "target_type = 1 requires target_user_id and excludes target_application_id.")
		}
	case 2:
		if m.TargetApplicationID.IsNull() || !m.TargetUserID.IsNull() {
			diags.AddAttributeError(path.Root("target_type"), "Invalid application target", "target_type = 2 requires target_application_id and excludes target_user_id.")
		}
	default:
		if !m.TargetUserID.IsNull() || !m.TargetApplicationID.IsNull() {
			diags.AddAttributeError(path.Root("target_type"), "Missing invite target type", "Set target_type = 1 for target_user_id or 2 for target_application_id.")
		}
	}
}

func (r *inviteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan inviteResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Recheck combinations deferred while inputs were unknown during planning.
	plan.validateTargets(&resp.Diagnostics)
	validateInviteAge(plan.MaxAge, types.Int64Null(), &resp.Diagnostics)
	if plan.TargetUserIDs.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("target_user_ids"), "Unknown invite targets", "Resolve the target user IDs before creating the invite.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{}
	if known(plan.MaxAge) {
		body["max_age"] = plan.MaxAge.ValueInt64()
	}
	if known(plan.MaxUses) {
		body["max_uses"] = plan.MaxUses.ValueInt64()
	}
	if !known(plan.Temporary) {
		plan.Temporary = types.BoolValue(false)
	}
	body["temporary"] = plan.Temporary.ValueBool()
	if known(plan.Unique) {
		body["unique"] = plan.Unique.ValueBool()
	}
	if known(plan.TargetType) {
		body["target_type"] = plan.TargetType.ValueInt64()
	}
	if known(plan.TargetUserID) {
		body["target_user_id"] = plan.TargetUserID.ValueString()
	}
	if known(plan.TargetApplicationID) {
		body["target_application_id"] = plan.TargetApplicationID.ValueString()
	}
	roleIDs, _, err := strSet(ctx, plan.RoleIDs)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read role_ids", err.Error())
		return
	}
	if len(roleIDs) > 0 {
		if err := r.checkGrantable(ctx, plan.ChannelID.ValueString(), roleIDs); err != nil {
			resp.Diagnostics.AddError("Unable to create Discord invite", err.Error())
			return
		}
		body["role_ids"] = roleIDs
	}

	targets, managed, err := strSet(ctx, plan.TargetUserIDs)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read target_user_ids", err.Error())
		return
	}
	// Restrict the invite in the initial JSON request, including for large
	// audiences. A later failure can only leave a subset of the intended users.
	requestedTargets := plan.TargetUserIDs
	if managed {
		slices.Sort(targets)
		first := targets[:min(len(targets), inviteJSONTargetLimit)]
		body["target_user_ids"] = first
		body["unique"] = true
		if len(first) < len(targets) {
			set, diags := types.SetValueFrom(ctx, types.StringType, first)
			resp.Diagnostics.Append(diags...)
			if resp.Diagnostics.HasError() {
				return
			}
			plan.TargetUserIDs = set
		}
	}
	var inv inviteWire
	endpoint := "/channels/" + plan.ChannelID.ValueString() + "/invites"
	if err := r.client.Write(ctx, "POST", endpoint, body, &inv); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord invite", explainInviteError(err, len(roleIDs) > 0).Error())
		return
	}
	if !validInviteCode(inv.Code) {
		resp.Diagnostics.AddError("Unable to track Discord invite", "Discord returned no usable invite code. Check the channel's invite list before retrying.")
		return
	}
	plan.Code = types.StringValue(inv.Code)
	plan.URL = inviteURL(inv.Code)
	requestedAge := plan.MaxAge
	if !known(plan.MaxAge) {
		plan.MaxAge = types.Int64Value(86400)
	}
	if !known(plan.MaxUses) {
		plan.MaxUses = types.Int64Value(0)
	}
	plan.GuildID = inv.guildID()
	plan.InviterID = inv.Inviter.id()
	plan.Flags = types.Int64PointerValue(inv.Flags)
	plan.ExpiresAt = types.StringPointerValue(inv.ExpiresAt)
	plan.applyMetadata(inv)

	// A non-unique POST may have returned someone else's existing invite.
	// Only retain a partial resource for cleanup if a fresh code was requested.
	if managed || plan.Unique.ValueBool() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	if known(requestedAge) && !plan.MaxAge.Equal(requestedAge) {
		resp.Diagnostics.AddError("Unexpected Discord invite lifetime",
			fmt.Sprintf("Discord returned max_age %d for the requested %d seconds. Review the invite before retrying.", plan.MaxAge.ValueInt64(), requestedAge.ValueInt64()))
		return
	}
	initialTargets := plan.TargetUserIDs
	if err := r.readInto(ctx, &plan, &resp.Diagnostics); err != nil {
		resp.Diagnostics.AddError("Unable to read invite after create", err.Error())
		return
	}
	if managed && !plan.TargetUserIDs.Equal(initialTargets) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		resp.Diagnostics.AddError("Unexpected Discord invite targets", "Discord returned a different target list. Do not share the invite. Review or revoke it before retrying.")
		return
	}
	if len(targets) > inviteJSONTargetLimit {
		if err := writeInviteTargets(ctx, r.client, inv.Code, "bulk-add", targets[inviteJSONTargetLimit:]); err != nil {
			resp.Diagnostics.AddError("Unable to add remaining Discord invite targets", err.Error())
			return
		}
		if err := confirmInviteTargets(ctx, r.client, inv.Code, targets); err != nil {
			resp.Diagnostics.AddError("Unable to verify Discord invite targets", err.Error())
			return
		}
		plan.TargetUserIDs = requestedTargets
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *inviteResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state inviteResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state, &resp.Diagnostics); err != nil {
		if errors.Is(err, errNotInCollection) || inviteAPIError(err, unknownInviteCode) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord invite", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *inviteResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state inviteResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Omitting the attribute relinquishes ownership without changing Discord.
	if !plan.TargetUserIDs.IsNull() {
		if plan.TargetUserIDs.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("target_user_ids"), "Unknown invite targets", "Resolve the target user IDs before updating the invite.")
			return
		}
		plan.validateTargets(&resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		if err := updateInviteTargets(ctx, r.client, state.Code.ValueString(), state.TargetUserIDs, plan.TargetUserIDs); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord invite targets", err.Error())
			return
		}
	}
	// All other inputs require replacement. Keep the prior computed values,
	// including null metadata on an imported code with limited permissions.
	state.TargetUserIDs = plan.TargetUserIDs
	state.Unique = plan.Unique
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *inviteResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state inviteResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, invitePath(state.Code.ValueString())); err != nil && !notFound(err) && !inviteAPIError(err, unknownInviteCode) {
		resp.Diagnostics.AddError("Unable to delete Discord invite", err.Error())
	}
}

// ImportState accepts the invite code.
func (r *inviteResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validInviteCode(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected an invite code without the URL.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("code"), req.ID)...)
}

// checkGrantable refuses, before the write, a role the app could not grant — the
// same rules discord_role_order checks, since Discord answers either with a bare
// 50013 for the whole request. Best effort, like appCeiling: where the channel's
// guild or its roles cannot be read, it answers nil and the invite is sent anyway;
// where the app's own role cannot be found, only the hierarchy half is skipped.
func (r *inviteResource) checkGrantable(ctx context.Context, channelID string, roleIDs []string) error {
	roles := r.channelGuildRoles(ctx, channelID)
	if roles == nil {
		return nil
	}
	appID, appTop := appCeiling(ctx, r.client, roles)
	for _, id := range roleIDs {
		role, ok := roles[id]
		switch {
		case !ok:
			return fmt.Errorf("no role %s in this server — role_ids may only list roles that exist", id)
		case id == appID:
			return fmt.Errorf("role %q (%s) is this app's own highest role, which it cannot grant — remove it from role_ids", role.Name, id)
		case appID != "" && role.Position >= appTop:
			return fmt.Errorf("role %q (%s) does not sit below %q (%s), this app's highest role — Discord only lets the app "+
				"grant roles below it. Move the role below it or remove it from role_ids", role.Name, id, roles[appID].Name, appID)
		case role.Managed:
			return fmt.Errorf("role %q (%s) is managed by an integration and cannot be granted — remove it from role_ids", role.Name, id)
		}
	}
	return nil
}

// channelGuildRoles loads the roles of the guild a channel belongs to, or nil
// where either read fails — the lookup is best effort, so a failure is not an
// error for checkGrantable to return but the absence of anything to check.
func (r *inviteResource) channelGuildRoles(ctx context.Context, channelID string) map[string]rolePos {
	var ch struct {
		GuildID string `json:"guild_id"`
	}
	if err := r.client.Get(ctx, "/channels/"+channelID, &ch); err != nil || ch.GuildID == "" {
		return nil
	}
	roles, err := guildRoles(ctx, r.client, ch.GuildID)
	if err != nil {
		return nil
	}
	return roles
}

// explainInviteError reports Discord's 50013 "Missing Permissions" as the
// permissions creating this invite needs, rather than as a bare API error.
func explainInviteError(err error, withRoles bool) error {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 50013 {
		return err
	}
	if withRoles {
		return fmt.Errorf("missing Manage Roles / Create Instant Invite: the bot needs both permissions, and every role in "+
			"role_ids must sit below its own highest role and not be managed by an integration (%w)", err)
	}
	return fmt.Errorf("missing Create Instant Invite: the bot lacks the permission on this channel (%w)", err)
}

func (m *inviteResourceModel) applyMetadata(inv inviteWire) {
	if inv.MaxAge != nil {
		m.MaxAge = types.Int64Value(*inv.MaxAge)
	}
	if inv.MaxUses != nil {
		m.MaxUses = types.Int64Value(*inv.MaxUses)
	}
	if inv.Temporary != nil {
		m.Temporary = types.BoolValue(*inv.Temporary)
	}
	if inv.CreatedAt != nil || m.CreatedAt.IsUnknown() {
		m.CreatedAt = types.StringPointerValue(inv.CreatedAt)
	}
}

// A code-only import has no channel or metadata yet. Retry unavailable
// metadata on refresh so newly granted permissions are picked up.
func (r *inviteResource) readInto(ctx context.Context, m *inviteResourceModel, diags *diag.Diagnostics) error {
	code := m.Code.ValueString()
	var inv inviteWire
	if err := r.client.Get(ctx, invitePath(code), &inv); err != nil {
		if notFound(err) {
			return errNotInCollection
		}
		return err
	}
	if inv.Channel.id().IsNull() {
		return fmt.Errorf("missing channel in the Discord invite response")
	}
	importing := m.ChannelID.IsNull()
	if importing && inv.TargetType != nil && *inv.TargetType != 1 && *inv.TargetType != 2 {
		return fmt.Errorf("cannot import invite target type %d because Discord does not support creating it. Use the discord_invite data source", *inv.TargetType)
	}
	needMetadata := m.MaxAge.IsNull() || m.MaxUses.IsNull() || m.Temporary.IsNull()
	if (needMetadata && (inv.MaxAge == nil || inv.MaxUses == nil || inv.Temporary == nil)) || (importing && inv.CreatedAt == nil) {
		if err := inv.loadMetadata(ctx, r.client); err != nil && !unavailableInviteDetails(err) {
			return fmt.Errorf("reading invite metadata: %w", err)
		}
	}
	m.ChannelID = inv.Channel.id()
	m.URL = inviteURL(code)
	m.applyMetadata(inv)
	if importing && (m.MaxAge.IsNull() || m.MaxUses.IsNull() || m.Temporary.IsNull()) {
		diags.AddWarning("Discord invite metadata is unavailable",
			"Grant Manage Channels or Manage Guild before configuring unavailable max_age, max_uses or temporary settings. Omit these settings to preserve the existing invite.")
	}
	if id := inv.guildID(); !id.IsNull() {
		m.GuildID = id
	}
	if inv.Inviter != nil {
		m.InviterID = inv.Inviter.id()
	}
	if inv.Flags != nil {
		m.Flags = types.Int64PointerValue(inv.Flags)
	}
	if inv.ExpiresAt != nil {
		m.ExpiresAt = types.StringPointerValue(inv.ExpiresAt)
	}
	if inv.TargetType != nil && (*inv.TargetType == 1 || *inv.TargetType == 2) {
		m.TargetType = types.Int64PointerValue(inv.TargetType)
	}
	if inv.TargetUser != nil {
		m.TargetUserID = inv.TargetUser.id()
	}
	if inv.TargetApplication != nil {
		m.TargetApplicationID = inv.TargetApplication.id()
	}
	if inv.Roles != nil && (len(inv.Roles) > 0 || !m.RoleIDs.IsNull()) {
		set, err := inv.roleIDs(ctx)
		if err != nil {
			return err
		}
		m.RoleIDs = set
	}
	if importing || known(m.TargetUserIDs) {
		ids, err := readInviteTargets(ctx, r.client, code)
		if err != nil {
			if importing && unavailableInviteDetails(err) && !inviteAPIError(err, unknownInviteCode) {
				diags.AddWarning("Discord invite target users were not imported",
					"The existing target list is left unmanaged. Check access as the inviter or with Manage Guild or View Audit Log, and confirm any CSV job has completed.")
				return nil
			}
			return fmt.Errorf("reading invite target users: %w", err)
		}
		if len(ids) > 0 || !m.TargetUserIDs.IsNull() {
			set, failed := setOfStrings(ctx, ids)
			if failed {
				return fmt.Errorf("converting target_user_ids")
			}
			m.TargetUserIDs = set
		}
	}
	return nil
}

func unavailableInviteDetails(err error) bool {
	var apiErr *client.APIError
	return notFound(err) || errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusForbidden ||
		apiErr.StatusCode == http.StatusMethodNotAllowed || apiErr.Code == inviteFileUnprocessed)
}

package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

var (
	_ resource.Resource                = (*inviteTargetUserResource)(nil)
	_ resource.ResourceWithConfigure   = (*inviteTargetUserResource)(nil)
	_ resource.ResourceWithImportState = (*inviteTargetUserResource)(nil)
)

// NewInviteTargetUserResource returns a new discord_invite_target_user resource.
func NewInviteTargetUserResource() resource.Resource {
	return &inviteTargetUserResource{}
}

type inviteTargetUserResource struct {
	client *client.Client
}

type inviteTargetUserModel struct {
	Code   types.String `tfsdk:"code"`
	UserID types.String `tfsdk:"user_id"`
}

func (r *inviteTargetUserResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_invite_target_user"
}

func (r *inviteTargetUserResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Adds one user to an existing invite's target list. Destroy removes only that user. " +
			"The bot must be the inviter or have **Manage Guild**. Import with `code/user_id`. " +
			"Do not configure `discord_invite.target_user_ids` for the same invite. It owns the entire list " +
			"and can remove users managed here. Use that attribute to restrict a new invite from creation. " +
			"**Removing the last target user may make the link usable by anyone.** Revoke the invite to prevent all further joins.",
		Attributes: map[string]schema.Attribute{
			"code": schema.StringAttribute{
				MarkdownDescription: "Code of the existing invite.",
				Required:            true,
				Validators:          []validator.String{inviteCodeValidator},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"user_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the user allowed to see and accept the invite.",
				Required:            true,
				Validators:          []validator.String{inviteSnowflakeValidator},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
		},
	}
}

func (r *inviteTargetUserResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (m inviteTargetUserModel) userPath() string {
	return inviteTargetsPath(m.Code.ValueString()) + "/" + m.UserID.ValueString()
}

func (r *inviteTargetUserResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan inviteTargetUserModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Write(ctx, "PUT", plan.userPath(), nil, nil); err != nil {
		resp.Diagnostics.AddError("Unable to add Discord invite target user", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *inviteTargetUserResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state inviteTargetUserModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	users, err := readInviteTargets(ctx, r.client, state.Code.ValueString())
	if err != nil {
		if notFound(err) || inviteAPIError(err, unknownInviteCode) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord invite target users", err.Error())
		return
	}
	if !slices.Contains(users, state.UserID.ValueString()) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Both parts of the identity require replacement.
func (r *inviteTargetUserResource) Update(_ context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.State.Raw = req.Plan.Raw
}

func (r *inviteTargetUserResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state inviteTargetUserModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, state.userPath()); err != nil && !notFound(err) && !inviteAPIError(err, unknownInviteCode) && !inviteAPIError(err, noInviteTargets) {
		resp.Diagnostics.AddError("Unable to remove Discord invite target user", err.Error())
	}
}

func (r *inviteTargetUserResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	code, userID, ok := strings.Cut(req.ID, "/")
	if !ok || !validInviteCode(code) || !validInviteSnowflake(userID) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected code/user_id with an invite code and a Discord user snowflake.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("code"), code)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), userID)...)
}

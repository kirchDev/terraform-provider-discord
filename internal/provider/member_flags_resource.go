package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The only writable guild member flag in v10. Keep all other bits from a
// fresh member response, including flags this provider does not know about.
const memberFlagBypassesVerification int64 = 1 << 2

type memberFlagsResource struct{ resourceClient }
type memberFlagsModel struct {
	ServerID             types.String `tfsdk:"server_id"`
	UserID               types.String `tfsdk:"user_id"`
	BypassesVerification types.Bool   `tfsdk:"bypasses_verification"`
	Flags                types.Int64  `tfsdk:"flags"`
}

func NewMemberFlagsResource() resource.Resource { return &memberFlagsResource{} }

func (r *memberFlagsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_member_flags"
}

func (r *memberFlagsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the editable [guild member flag](https://docs.discord.com/developers/resources/guild#guild-member-object-guild-member-flags) for one member. Requires the [permissions to modify member flags](https://docs.discord.com/developers/resources/guild#modify-guild-member). Import with `server_id/user_id`. Destroy removes a managed verification exemption. No roles, nicknames or other flags are managed.",
		Attributes: map[string]schema.Attribute{
			"server_id":             resourceID("guild"),
			"user_id":               resourceID("member"),
			"bypasses_verification": schema.BoolAttribute{Required: true, MarkdownDescription: "Set `false` to require the normal guild verification checks. **Setting this to true exempts this member from guild verification requirements.**"},
			"flags":                 schema.Int64Attribute{Computed: true, MarkdownDescription: "Raw member flags, including read-only bits."},
		},
	}
}

type memberFlagResponse struct {
	User struct {
		ID string `json:"id"`
	} `json:"user"`
	Flags *int64 `json:"flags"`
}

func (m *memberFlagsModel) refresh(a memberFlagResponse) error {
	if a.User.ID != m.UserID.ValueString() || a.Flags == nil {
		return fmt.Errorf("missing member flags or mismatched member ID")
	}
	m.Flags = types.Int64Value(*a.Flags)
	m.BypassesVerification = types.BoolValue(*a.Flags&memberFlagBypassesVerification != 0)
	return nil
}

func (r *memberFlagsResource) read(ctx context.Context, m *memberFlagsModel) error {
	var a memberFlagResponse
	if err := r.client.Get(ctx, memberPath(m.ServerID.ValueString(), m.UserID.ValueString()), &a); err != nil {
		return err
	}
	return m.refresh(a)
}

func (r *memberFlagsResource) apply(ctx context.Context, m *memberFlagsModel) error {
	want := m.BypassesVerification
	if !known(want) {
		return fmt.Errorf("bypasses_verification must be set explicitly")
	}
	if err := r.read(ctx, m); err != nil {
		return err
	}
	if want.Equal(m.BypassesVerification) {
		return nil
	}
	flags := m.Flags.ValueInt64() &^ memberFlagBypassesVerification
	if want.ValueBool() {
		flags |= memberFlagBypassesVerification
	}
	var a memberFlagResponse
	if err := r.client.Write(ctx, "PATCH", memberPath(m.ServerID.ValueString(), m.UserID.ValueString()), map[string]int64{"flags": flags}, &a); err != nil {
		return err
	}
	if err := m.refresh(a); err != nil {
		return err
	}
	if !m.BypassesVerification.Equal(want) {
		return fmt.Errorf("the member's verification exemption was not changed by Discord")
	}
	return nil
}

func (r *memberFlagsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan memberFlagsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to apply Discord member flags", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *memberFlagsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m memberFlagsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.read(ctx, &m); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord member flags", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *memberFlagsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan memberFlagsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to apply Discord member flags", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *memberFlagsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m memberFlagsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !m.BypassesVerification.ValueBool() {
		return
	}
	m.BypassesVerification = types.BoolValue(false)
	if err := r.apply(ctx, &m); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to remove the Discord member verification exemption", err.Error())
	}
}

func (r *memberFlagsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	server, user, ok := strings.Cut(req.ID, "/")
	if !ok || !validSnowflake(server) || !validSnowflake(user) {
		resp.Diagnostics.AddError("Invalid member flags import ID", "Expected server_id/user_id.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), server)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), user)...)
}

package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type memberTimeoutResource struct{ resourceClient }
type memberTimeoutModel struct {
	ServerID     types.String `tfsdk:"server_id"`
	UserID       types.String `tfsdk:"user_id"`
	Until        types.String `tfsdk:"communication_disabled_until"`
	Reason       types.String `tfsdk:"reason"`
	Active       types.Bool   `tfsdk:"active"`
	CurrentUntil types.String `tfsdk:"current_until"`
}

func NewMemberTimeoutResource() resource.Resource { return &memberTimeoutResource{} }
func (r *memberTimeoutResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_member_timeout"
}

func (r *memberTimeoutResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Manages a fixed [member timeout](https://docs.discord.com/developers/resources/guild#modify-guild-member). Requires MODERATE_MEMBERS. Guild owners and administrators cannot be timed out. Import with `server_id/user_id`. An elapsed deadline never renews a timeout. Destroy stops managing it and lets it expire. To lift a timeout early, first apply an empty string.",
		Attributes: map[string]schema.Attribute{
			"server_id": resourceID("guild"), "user_id": resourceID("member"),
			"communication_disabled_until": schema.StringAttribute{Required: true, MarkdownDescription: "Fixed RFC3339 deadline at most 28 days ahead. An empty string explicitly removes the current timeout. Avoid a moving value such as `timestamp()`."},
			"reason":                       schema.StringAttribute{Optional: true, MarkdownDescription: "Audit reason for changes. An empty string disables the provider default. A change to this input alone does not modify the member."},
			"active":                       schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the member is currently timed out."},
			"current_until":                schema.StringAttribute{Computed: true, MarkdownDescription: "Timestamp currently reported by Discord, including changes made after a managed timeout expired."},
		}}
}

func (r *memberTimeoutResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var conf memberTimeoutModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &conf)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkDeadline(&resp.Diagnostics, "communication_disabled_until", conf.Until, timeoutLimit, time.Now())
	checkStringLength(&resp.Diagnostics, path.Root("reason"), conf.Reason, 0, 512)
}

func (r *memberTimeoutResource) current(ctx context.Context, m memberTimeoutModel) (*string, error) {
	var member memberAttributes
	if err := r.client.Get(ctx, memberPath(m.ServerID.ValueString(), m.UserID.ValueString()), &member); err != nil {
		return nil, err
	}
	if member.User.ID != m.UserID.ValueString() {
		return nil, fmt.Errorf("received a different guild member")
	}
	return member.CommunicationDisabledUntil, nil
}

func (m *memberTimeoutModel) refresh(current *string, now time.Time) error {
	var err error
	m.CurrentUntil = types.StringPointerValue(current)
	m.Until, m.Active, err = refreshDeadline(m.Until, current, now)
	return err
}

func (r *memberTimeoutResource) apply(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, d *diag.Diagnostics) {
	var m memberTimeoutModel
	d.Append(plan.Get(ctx, &m)...)
	if d.HasError() {
		return
	}
	current, err := r.current(ctx, m)
	if err != nil {
		d.AddError("Unable to read Discord member timeout", err.Error())
		return
	}
	now := time.Now()
	body := map[string]any{}
	if err := addDeadline(body, "communication_disabled_until", m.Until, current, timeoutLimit, now); err != nil {
		d.AddError("Invalid member timeout", err.Error())
		return
	}
	if len(body) > 0 {
		c := r.client
		if known(m.Reason) {
			c = c.WithAuditLogReason(m.Reason.ValueString())
		}
		var updated memberAttributes
		if err := c.Write(ctx, "PATCH", memberPath(m.ServerID.ValueString(), m.UserID.ValueString()), body, &updated); err != nil {
			d.AddError("Unable to modify Discord timeout", err.Error())
			return
		}
		if updated.User.ID != m.UserID.ValueString() {
			d.AddError("Unexpected Discord member", "The timeout response did not identify the expected member.")
			return
		}
		current = updated.CommunicationDisabledUntil
	}
	desired := m.Until
	if err := m.refresh(current, now); err != nil {
		d.AddError("Invalid member timeout response", err.Error())
		return
	}
	if !m.Until.Equal(desired) {
		d.AddError("Unexpected Discord timeout", "Discord returned a different timeout. Check the current restriction before retrying.")
		return
	}
	d.Append(state.Set(ctx, &m)...)
}

func (r *memberTimeoutResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}
func (r *memberTimeoutResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *memberTimeoutResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m memberTimeoutModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := r.current(ctx, m)
	if err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord member timeout", err.Error())
		return
	}
	if m.Until.IsNull() {
		m.Until = types.StringValue("")
	}
	if err := m.refresh(current, time.Now()); err != nil {
		resp.Diagnostics.AddError("Invalid member timeout response", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Relinquishing management must not lift a moderator's active restriction.
func (r *memberTimeoutResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *memberTimeoutResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	server, user, ok := strings.Cut(req.ID, "/")
	if !ok || !validSnowflake(server) || !validSnowflake(user) {
		resp.Diagnostics.AddError("Invalid timeout import ID", "Expected server_id/user_id.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), server)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), user)...)
}

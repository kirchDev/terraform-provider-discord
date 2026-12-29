package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type guildIncidentActionsResource struct{ resourceClient }
type guildIncidentActionsModel struct {
	ServerID            types.String `tfsdk:"server_id"`
	InvitesUntil        types.String `tfsdk:"invites_disabled_until"`
	DMsUntil            types.String `tfsdk:"dms_disabled_until"`
	InvitesActive       types.Bool   `tfsdk:"invites_disabled"`
	DMsActive           types.Bool   `tfsdk:"dms_disabled"`
	CurrentInvitesUntil types.String `tfsdk:"current_invites_disabled_until"`
	CurrentDMsUntil     types.String `tfsdk:"current_dms_disabled_until"`
}

func NewGuildIncidentActionsResource() resource.Resource { return &guildIncidentActionsResource{} }
func (r *guildIncidentActionsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_guild_incident_actions"
}

func (r *guildIncidentActionsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Manages fixed [guild incident actions](https://docs.discord.com/developers/resources/guild#modify-guild-incident-actions) for at most 24 hours. Requires MANAGE_GUILD. Import by guild ID. Specify at least one deadline. Omit a setting to leave it untouched or supply an empty string to cancel the current restriction. Expired deadlines never renew. Destroy lets active measures expire. This is separate from the permanent INVITES_DISABLED guild feature.",
		Attributes: map[string]schema.Attribute{
			"server_id":                      resourceID("guild"),
			"invites_disabled_until":         schema.StringAttribute{Optional: true, MarkdownDescription: "Absolute RFC3339 time to resume invites. Avoid a moving value such as `timestamp()`."},
			"dms_disabled_until":             schema.StringAttribute{Optional: true, MarkdownDescription: "Absolute RFC3339 time to resume direct messages."},
			"invites_disabled":               schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether an invitation incident action is currently active."},
			"dms_disabled":                   schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether a direct-message incident action is currently active."},
			"current_invites_disabled_until": schema.StringAttribute{Computed: true, MarkdownDescription: "Invite expiry currently reported by Discord."},
			"current_dms_disabled_until":     schema.StringAttribute{Computed: true, MarkdownDescription: "Direct message expiry currently reported by Discord."},
		}}
}

func (r *guildIncidentActionsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var conf guildIncidentActionsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &conf)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if conf.InvitesUntil.IsNull() && conf.DMsUntil.IsNull() {
		resp.Diagnostics.AddError("Missing incident action", "Set invites_disabled_until, dms_disabled_until, or both.")
	}
	now := time.Now()
	checkDeadline(&resp.Diagnostics, "invites_disabled_until", conf.InvitesUntil, incidentLimit, now)
	checkDeadline(&resp.Diagnostics, "dms_disabled_until", conf.DMsUntil, incidentLimit, now)
}

func (r *guildIncidentActionsResource) current(ctx context.Context, server string) (guildIncidents, error) {
	var guild struct {
		ID        string         `json:"id"`
		Incidents guildIncidents `json:"incidents_data"`
	}
	if err := r.client.Get(ctx, "/guilds/"+server, &guild); err != nil {
		return guildIncidents{}, err
	}
	if guild.ID != server {
		return guildIncidents{}, fmt.Errorf("received a different guild")
	}
	return guild.Incidents, nil
}

func (m *guildIncidentActionsModel) refresh(live guildIncidents, now time.Time) error {
	m.CurrentInvitesUntil = types.StringPointerValue(live.InvitesDisabledUntil)
	m.CurrentDMsUntil = types.StringPointerValue(live.DMsDisabledUntil)
	var err error
	m.InvitesUntil, m.InvitesActive, err = refreshDeadline(m.InvitesUntil, live.InvitesDisabledUntil, now)
	if err != nil {
		return err
	}
	m.DMsUntil, m.DMsActive, err = refreshDeadline(m.DMsUntil, live.DMsDisabledUntil, now)
	return err
}

func (r *guildIncidentActionsResource) apply(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, d *diag.Diagnostics) {
	var m guildIncidentActionsModel
	d.Append(plan.Get(ctx, &m)...)
	if d.HasError() {
		return
	}
	server := m.ServerID.ValueString()
	live, err := r.current(ctx, server)
	if err != nil {
		d.AddError("Unable to read Discord incident actions", err.Error())
		return
	}
	now := time.Now()
	body := map[string]any{}
	if err := addDeadline(body, "invites_disabled_until", m.InvitesUntil, live.InvitesDisabledUntil, incidentLimit, now); err != nil {
		d.AddError("Invalid invite restriction", err.Error())
		return
	}
	if err := addDeadline(body, "dms_disabled_until", m.DMsUntil, live.DMsDisabledUntil, incidentLimit, now); err != nil {
		d.AddError("Invalid DM restriction", err.Error())
		return
	}
	if len(body) > 0 {
		var updated guildIncidents
		if err := r.client.Write(ctx, "PUT", "/guilds/"+server+"/incident-actions", body, &updated); err != nil {
			d.AddError("Unable to modify Discord incident actions", err.Error())
			return
		}
		live = updated
	}
	invites, dms := m.InvitesUntil, m.DMsUntil
	if err := m.refresh(live, now); err != nil {
		d.AddError("Invalid Discord incident response", err.Error())
		return
	}
	if !invites.Equal(m.InvitesUntil) || !dms.Equal(m.DMsUntil) {
		d.AddError("Unexpected Discord incident response", "Discord returned different limits. Inspect the active measures before retrying.")
		return
	}
	d.Append(state.Set(ctx, &m)...)
}

func (r *guildIncidentActionsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}
func (r *guildIncidentActionsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *guildIncidentActionsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m guildIncidentActionsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	live, err := r.current(ctx, m.ServerID.ValueString())
	if err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord incident actions", err.Error())
		return
	}
	if m.InvitesUntil.IsNull() && m.DMsUntil.IsNull() {
		// Import starts with the guild ID only. Subsequent refreshes leave
		// intentionally omitted actions unmanaged.
		m.InvitesUntil = types.StringPointerValue(live.InvitesDisabledUntil)
		m.DMsUntil = types.StringPointerValue(live.DMsDisabledUntil)
	}
	if err := m.refresh(live, time.Now()); err != nil {
		resp.Diagnostics.AddError("Invalid Discord incident response", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// A destroy must not reopen invitations or DMs during an ongoing incident.
func (r *guildIncidentActionsResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}
func (r *guildIncidentActionsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid incident import ID", "Expected a guild ID.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("server_id"), req, resp)
}

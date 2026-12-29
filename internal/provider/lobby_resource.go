package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type lobbyResource struct{ resourceClient }

type lobbyModel struct {
	ID              types.String `tfsdk:"id"`
	ApplicationID   types.String `tfsdk:"application_id"`
	Metadata        types.Map    `tfsdk:"metadata"`
	IdleTimeout     types.Int64  `tfsdk:"idle_timeout_seconds"`
	LinkedChannelID types.String `tfsdk:"linked_channel_id"`
	Flags           types.Int64  `tfsdk:"flags"`
}

func NewLobbyResource() resource.Resource { return &lobbyResource{} }

func (r *lobbyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_lobby"
}

func (r *lobbyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a [server-side lobby](https://docs.discord.com/developers/resources/lobby#create-lobby) for the bot's application. Use `discord_lobby_member` for individual members. Lobby edits leave the member list intact. An [idle lobby](https://docs.discord.com/developers/discord-social-sdk/development-guides/managing-lobbies) without a linked channel expires after five minutes by default, even with members. Use `idle_timeout_seconds = 604800` for the longest timeout (seven days). After expiry, the next apply can create a new ID and restore only managed memberships. Social SDK clients cannot join or leave these lobbies themselves. Import with the lobby ID. Destroy deletes the lobby and its memberships.",
		Attributes: map[string]schema.Attribute{
			"id": assignedID("lobby"), "application_id": resourceID("current bot's application"),
			"metadata":             lobbyMetadataSchema(),
			"idle_timeout_seconds": schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64Between(5, 604800)}, MarkdownDescription: "Seconds without connected clients before Discord shuts down the lobby, 5 to 604800. A linked channel [prevents automatic deletion](https://discord.com/developers/docs/social-sdk/classdiscordpp_1_1LobbyHandle.html). The API does not return this setting. Omit to stop managing it."},
			"linked_channel_id":    schema.StringAttribute{Computed: true, MarkdownDescription: "Guild channel linked by an authorized user, if any."},
			"flags":                schema.Int64Attribute{Computed: true, MarkdownDescription: "Lobby flags, when included by the API."},
		},
	}
}

func (r *lobbyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m lobbyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if !resp.Diagnostics.HasError() {
		checkLobbyMetadata(&resp.Diagnostics, m.Metadata)
	}
}

func (m *lobbyModel) apply(l lobbyWire) {
	m.ID = types.StringValue(l.ID)
	m.ApplicationID = types.StringValue(l.ApplicationID)
	m.Metadata = lobbyMetadataValue(l.Metadata)
	m.LinkedChannelID = l.linkedID()
	m.Flags = types.Int64PointerValue(l.Flags)
}

func (r *lobbyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m lobbyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := currentApplicationID(ctx, r.client, m.ApplicationID); err != nil {
		resp.Diagnostics.AddError("Cannot verify lobby application", err.Error())
		return
	}
	body, err := lobbyMetadataBody(ctx, m.Metadata)
	if err != nil {
		resp.Diagnostics.AddError("Invalid metadata", err.Error())
		return
	}
	if known(m.IdleTimeout) {
		body["idle_timeout_seconds"] = m.IdleTimeout.ValueInt64()
	}
	var l lobbyWire
	if err := r.client.Write(ctx, "POST", "/lobbies", body, &l); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord lobby", err.Error())
		return
	}
	if validSnowflake(l.ID) && l.ApplicationID == m.ApplicationID.ValueString() {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), l.ID)...)
	}
	if err := l.valid("", m.ApplicationID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Unexpected lobby response", err.Error())
		return
	}
	m.apply(l)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *lobbyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m lobbyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	l, err := readLobby(ctx, r.client, m.ID.ValueString(), m.ApplicationID)
	if err != nil {
		if lobbyMissing(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord lobby", err.Error())
		return
	}
	m.apply(l)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *lobbyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, prior lobbyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := prior.ID.ValueString()
	live, err := readLobby(ctx, r.client, id, prior.ApplicationID)
	if err != nil {
		resp.Diagnostics.AddError("Unable to verify Discord lobby", err.Error())
		return
	}
	body, err := lobbyMetadataBody(ctx, m.Metadata)
	if err != nil {
		resp.Diagnostics.AddError("Invalid metadata", err.Error())
		return
	}
	if m.Metadata.Equal(lobbyMetadataValue(live.Metadata)) {
		delete(body, "metadata")
	}
	if known(m.IdleTimeout) && !m.IdleTimeout.Equal(prior.IdleTimeout) {
		body["idle_timeout_seconds"] = m.IdleTimeout.ValueInt64()
	}
	// PATCH members replaces every membership, including external users.
	// Individual memberships have their own endpoint and Terraform resource.
	if len(body) > 0 {
		var changed lobbyWire
		if err := r.client.Write(ctx, "PATCH", "/lobbies/"+id, body, &changed); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord lobby", err.Error())
			return
		}
		if err := changed.valid(id, prior.ApplicationID.ValueString()); err != nil {
			resp.Diagnostics.AddError("Unexpected lobby response", err.Error())
			return
		}
		live = changed
	}
	m.apply(live)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *lobbyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m lobbyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := readLobby(ctx, r.client, m.ID.ValueString(), m.ApplicationID); err != nil {
		if !lobbyMissing(err) {
			resp.Diagnostics.AddError("Unable to verify Discord lobby", err.Error())
		}
		return
	}
	if err := r.client.Delete(ctx, "/lobbies/"+m.ID.ValueString()); err != nil && !lobbyMissing(err) {
		resp.Diagnostics.AddError("Unable to delete Discord lobby", err.Error())
	}
}

func (r *lobbyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid lobby ID", "Import using the lobby snowflake.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

package provider

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type lobbyResource struct{ resourceClient }

type lobbyModel struct {
	ID                  types.String `tfsdk:"id"`
	ApplicationID       types.String `tfsdk:"application_id"`
	Metadata            types.Map    `tfsdk:"metadata"`
	IdleTimeout         types.Int64  `tfsdk:"idle_timeout_seconds"`
	LinkedChannelID     types.String `tfsdk:"linked_channel_id"`
	Flags               types.Int64  `tfsdk:"flags"`
	OverrideURL         types.String `tfsdk:"override_event_webhooks_url"`
	OverrideURLVerified types.Bool   `tfsdk:"override_event_webhooks_url_verified"`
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
			"metadata":      lobbyMetadataSchema(),
			lobbyWebhookKey: schema.StringAttribute{Optional: true, Sensitive: true, MarkdownDescription: "Optional destination for this lobby’s [webhook events](https://docs.discord.com/developers/events/webhook-events#lobby-message-create), which can include message content. Use a trusted HTTP or HTTPS URL of at most 512 characters. Only the [v10 OpenAPI](https://github.com/discord/discord-api-spec#spec-conventions) defines this override. Omit it or set it to null to stop managing the URL without clearing it in Discord. Import leaves it out of state. Protect state and plans when you configure it."},
			"override_event_webhooks_url_verified": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether Discord reported the stored URL. Missing or malformed echoes leave the requested or last reported value in state with this flag set to false. " +
				"A conflicting write fails. The flag is null when unmanaged or after a refresh confirms removal. " +
				"For critical lobbies, create or import first and verify the ID and application before setting the URL in a second apply. " +
				"Before allowing traffic, check both this flag and equality with the intended destination. A matching create response can confirm the URL even if the first read fails. " +
				"Apply any changes that require a readable lobby separately after a successful refresh. Verify delivery separately. " +
				"A failed create can taint the lobby. Discard replacement plans, make a protected state backup and verify the ID, application, memberships and actual settings in Discord. " +
				"Only for a verified instance marked in error, run `tofu untaint ADDRESS` or `terraform untaint ADDRESS`, then plan again with refresh enabled. " +
				"If no ID was saved, check Discord before retrying and import only the matching lobby at a free address. " +
				"If a saved ID is never readable, first restore access with the original bot. " + lobbyLossRecovery + " " +
				"While configured, `prevent_destroy` blocks planned destruction. It cannot prevent expiry or a new creation after state loss. " +
				"Avoid `-refresh=false`. For a tainted instance, `create_before_destroy` can create another lobby before the original is checked."},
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
		checkLobbyWebhook(m.OverrideURL, false, &resp.Diagnostics)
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
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	checkLobbyWebhook(m.OverrideURL, true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := lobbyApplicationID(ctx, r.client, m.ApplicationID); err != nil {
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
	if known(m.OverrideURL) {
		body[lobbyWebhookKey] = m.OverrideURL.ValueString()
	}
	var raw json.RawMessage
	if err := r.client.Write(ctx, "POST", "/lobbies", body, &raw); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord lobby", lobbyRequestError(err).Error())
		return
	}
	// Decode identity alone first, so an invalid member list or a
	// malformed optional field cannot erase a successfully created ID.
	var created struct {
		ID            string `json:"id"`
		ApplicationID string `json:"application_id"`
	}
	if json.Unmarshal(raw, &created) != nil || !validSnowflake(created.ID) || created.ApplicationID != m.ApplicationID.ValueString() {
		resp.Diagnostics.AddError("Unexpected lobby response", "The response did not identify a new lobby of the requested application. Inspect the application before retrying.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), created.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("application_id"), m.ApplicationID)...)
	var l lobbyWire
	if json.Unmarshal(raw, &l) != nil || l.valid(created.ID, created.ApplicationID) != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, lobbyPendingRead, []byte("true"))...)
		resp.Diagnostics.AddError("Unexpected lobby response", "Discord created the lobby but returned incomplete or invalid data. "+lobbyReadRecovery)
		return
	}
	l, visible := r.confirmLobby(ctx, l, m.OverrideURL, lobbyReadRecovery, &resp.Diagnostics)
	if !visible {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, lobbyPendingRead, []byte("true"))...)
	}
	m.apply(l)
	m.applyWebhook(l, true, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *lobbyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m lobbyModel
	pending, d := req.Private.GetKey(ctx, lobbyPendingRead)
	resp.Diagnostics.Append(d...)
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	l, err := readLobby(ctx, r.client, m.ID.ValueString(), m.ApplicationID)
	if err != nil {
		if len(pending) > 0 {
			resp.Diagnostics.AddError("New lobby not yet verified", err.Error()+". "+lobbyReadRecovery)
		} else if lobbyMissing(err) {
			resp.State.RemoveResource(ctx)
		} else {
			resp.Diagnostics.AddError("Unable to read Discord lobby", err.Error())
		}
		return
	}
	m.apply(l)
	m.applyWebhook(l, false, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
	if len(pending) > 0 && !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, lobbyPendingRead, nil)...)
	}
}

func (r *lobbyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, prior lobbyModel
	resp.Diagnostics.Append(checkLobbyRead(req.Private.GetKey(ctx, lobbyPendingRead))...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	checkLobbyMetadata(&resp.Diagnostics, m.Metadata)
	checkLobbyWebhook(m.OverrideURL, true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !validSnowflakes(prior.ID.ValueString(), prior.ApplicationID.ValueString()) || !m.ApplicationID.Equal(prior.ApplicationID) || known(m.ID) && !m.ID.Equal(prior.ID) {
		resp.Diagnostics.AddError("Unexpected lobby application", "The plan and state must identify the same application.")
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
	// A metadata PATCH replaces the entire map, including ignored keys.
	current := lobbyMetadataValue(live.Metadata)
	if m.Metadata.Equal(current) {
		delete(body, "metadata")
	} else if known(m.Metadata) && !current.Equal(prior.Metadata) {
		resp.Diagnostics.AddError("Lobby metadata changed since planning", "Refresh and review a new plan before changing this lobby. No update was sent.")
		return
	}
	if known(m.IdleTimeout) && !m.IdleTimeout.Equal(prior.IdleTimeout) {
		body["idle_timeout_seconds"] = m.IdleTimeout.ValueInt64()
	}
	if known(m.OverrideURL) {
		actual, reported, _ := live.webhook()
		if !reported {
			// A partial GET must not resend a previously accepted value on
			// every unrelated edit. A new explicit value still needs a PATCH.
			actual = prior.OverrideURL
		}
		if !m.OverrideURL.Equal(actual) {
			if known(prior.OverrideURL) && !actual.Equal(prior.OverrideURL) {
				prior.apply(live)
				prior.applyWebhook(live, false, &resp.Diagnostics)
				resp.Diagnostics.Append(resp.State.Set(ctx, &prior)...)
				resp.Diagnostics.AddError("Lobby event URL changed since planning", "Refresh and review a new plan before changing this lobby. No update was sent.")
				return
			}
			body[lobbyWebhookKey] = m.OverrideURL.ValueString()
		}
	}
	// PATCH members replaces every membership, including external users.
	// Individual memberships have their own endpoint and Terraform resource.
	if len(body) > 0 {
		var changed lobbyWire
		if err := r.client.Write(ctx, "PATCH", "/lobbies/"+id, body, &changed); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord lobby", lobbyRequestError(err).Error())
			return
		}
		if err := changed.valid(id, prior.ApplicationID.ValueString()); err != nil {
			resp.Diagnostics.AddError("Unexpected lobby response", err.Error())
			return
		}
		if value, reported, _ := changed.webhook(); known(m.OverrideURL) && (!reported || !value.Equal(m.OverrideURL)) {
			changed, _ = r.confirmLobby(ctx, changed, m.OverrideURL, lobbyUpdateRecovery, &resp.Diagnostics)
		}
		live = changed
	}
	plannedMetadata := m.Metadata
	m.apply(live)
	if known(plannedMetadata) && !plannedMetadata.Equal(m.Metadata) {
		resp.Diagnostics.AddError("Lobby metadata not confirmed", "Discord reported different metadata after the update. Refresh and review the lobby before retrying.")
	}
	m.applyWebhook(live, true, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *lobbyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m lobbyModel
	resp.Diagnostics.Append(checkLobbyRead(req.Private.GetKey(ctx, lobbyPendingRead))...)
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !validSnowflakes(m.ID.ValueString(), m.ApplicationID.ValueString()) {
		resp.Diagnostics.AddError("Incomplete lobby identity", "Refresh to verify the lobby ID and application before deleting a lobby.")
		return
	}
	if _, err := readLobby(ctx, r.client, m.ID.ValueString(), m.ApplicationID); err != nil {
		if !lobbyMissing(err) {
			resp.Diagnostics.AddError("Unable to verify Discord lobby before deletion", err.Error())
		}
		return
	}
	if err := r.client.Delete(ctx, "/lobbies/"+m.ID.ValueString()); err != nil && !lobbyMissing(err) {
		resp.Diagnostics.AddError("Unable to delete Discord lobby", lobbyRequestError(err).Error())
	}
}

func (r *lobbyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid lobby ID", "Import using the lobby snowflake.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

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

type lobbyMemberResource struct{ resourceClient }

type lobbyMemberModel struct {
	ID            types.String `tfsdk:"id"`
	ApplicationID types.String `tfsdk:"application_id"`
	LobbyID       types.String `tfsdk:"lobby_id"`
	UserID        types.String `tfsdk:"user_id"`
	Metadata      types.Map    `tfsdk:"metadata"`
	Name          types.String `tfsdk:"additional_name"`
	Flags         types.Int64  `tfsdk:"flags"`
	CanLink       types.Bool   `tfsdk:"can_link_lobby"`
}

func NewLobbyMemberResource() resource.Resource { return &lobbyMemberResource{} }

func (r *lobbyMemberResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_lobby_member"
}

func (r *lobbyMemberResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages one [server-side lobby member](https://docs.discord.com/developers/resources/lobby#add-a-member-to-a-lobby). An existing membership is adopted. Destroy removes this user from the lobby. Other members are never replaced. Import with `lobby_id/user_id`. Membership does not keep an idle lobby alive.\n\n**Access warning** Every member can read and reply in a [linked channel](https://docs.discord.com/developers/discord-social-sdk/development-guides/linked-channels#private-channels), even a private one. Verify the channel and user before granting membership. Member flags are read-only. Discord does not guarantee their preservation on update, so the provider only edits existing members when Discord explicitly reports zero flags.",
		Attributes: map[string]schema.Attribute{
			"id":             schema.StringAttribute{Computed: true, MarkdownDescription: "Composite identifier `lobby_id/user_id`."},
			"application_id": assignedID("application managing the lobby"),
			"lobby_id":       resourceID("lobby"), "user_id": resourceID("user"),
			"metadata":        lobbyMetadataSchema(),
			"additional_name": schema.StringAttribute{Optional: true, Computed: true, Sensitive: true, MarkdownDescription: "Additional display name (1–80 characters). Set an empty string to clear or omit to leave unmanaged."},
			"flags":           schema.Int64Attribute{Computed: true, MarkdownDescription: "Lobby member flags, when present."},
			"can_link_lobby":  schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this user can link a guild text channel to the lobby, when reported."},
		},
	}
}

func (r *lobbyMemberResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m lobbyMemberModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkLobbyMetadata(&resp.Diagnostics, m.Metadata)
	checkStringLength(&resp.Diagnostics, path.Root("additional_name"), m.Name, 0, 80)
}

func lobbyCanLink(flags *int64) types.Bool {
	if flags == nil {
		return types.BoolNull()
	}
	return types.BoolValue(*flags&1 != 0)
}

func (m *lobbyMemberModel) apply(l lobbyWire, member lobbyMemberWire) {
	m.ID = types.StringValue(l.ID + "/" + member.ID)
	m.ApplicationID = types.StringValue(l.ApplicationID)
	m.Metadata = lobbyMetadataValue(member.Metadata)
	m.Name = keepClearedText(m.Name, member.Name)
	m.Flags = types.Int64PointerValue(member.Flags)
	m.CanLink = lobbyCanLink(member.Flags)
}

func (m lobbyMemberModel) route() string {
	return "/lobbies/" + m.LobbyID.ValueString() + "/members/" + m.UserID.ValueString()
}

func (r *lobbyMemberResource) put(ctx context.Context, m, prior *lobbyMemberModel) error {
	l, err := readLobby(ctx, r.client, m.LobbyID.ValueString(), m.ApplicationID)
	if err != nil {
		return err
	}
	old := l.member(m.UserID.ValueString())
	if prior != nil && old == nil {
		return fmt.Errorf("cannot confirm the existing lobby membership. Refresh and verify access before applying a new plan")
	}
	body, err := lobbyMetadataBody(ctx, m.Metadata)
	if err != nil {
		return err
	}
	if known(m.Name) {
		body["additional_name"] = nullableText(m.Name)
	}
	expectedName, expectedMetadata := m.Name, m.Metadata
	if old != nil {
		liveMetadata := lobbyMetadataValue(old.Metadata)
		liveName := keepClearedText(m.Name, old.Name)
		if prior != nil {
			// A PUT can replace the whole map. Keep unmanaged values from
			// this GET, but never overwrite drift that conflicts with the plan.
			if known(m.Metadata) && !m.Metadata.Equal(liveMetadata) && !prior.Metadata.Equal(liveMetadata) {
				return fmt.Errorf("lobby member metadata changed since planning. Refresh and review a new plan")
			}
			if known(m.Name) && !m.Name.Equal(liveName) && !prior.Name.Equal(keepClearedText(prior.Name, old.Name)) {
				return fmt.Errorf("lobby member display name changed since planning. Refresh and review a new plan")
			}
		}
		if !known(expectedMetadata) {
			expectedMetadata = liveMetadata
		}
		if !known(expectedName) {
			expectedName = liveName
		}
		if expectedName.Equal(liveName) && expectedMetadata.Equal(liveMetadata) {
			m.apply(l, *old)
			return nil
		}
		// The upsert has no documented way to reset or preserve flags.
		// Never replay a privilege, even one just read from Discord.
		if old.Flags == nil || *old.Flags != 0 {
			return fmt.Errorf("cannot safely edit a lobby member with missing or nonzero flags. Discord does not guarantee that the upsert preserves their permissions")
		}
		if expectedName.Equal(liveName) {
			delete(body, "additional_name")
		}
		if !known(m.Metadata) && len(old.Metadata) > 0 {
			body["metadata"] = old.Metadata
		}
	}
	var member lobbyMemberWire
	if err = r.client.Write(ctx, "PUT", m.route(), body, &member); err != nil {
		return err
	}
	if member.ID != m.UserID.ValueString() {
		return fmt.Errorf("unexpected lobby member ID")
	}
	updated := *m
	updated.apply(l, member)
	if old == nil {
		// Record a confirmed creation even if the response below is
		// unexpected. Never take ownership of a failed adoption.
		*m = updated
	}
	if member.Flags != nil && *member.Flags != 0 || old != nil && member.Flags == nil {
		return fmt.Errorf("unexpected lobby member flags in the Discord response. Check the current permissions before retrying")
	}
	if known(expectedMetadata) && !expectedMetadata.Equal(updated.Metadata) || (old != nil || known(expectedName)) && !expectedName.Equal(updated.Name) {
		return fmt.Errorf("unexpected lobby member metadata or display name in the Discord response. Check the membership before retrying")
	}
	*m = updated
	return nil
}

func (r *lobbyMemberResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m lobbyMemberModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m, nil); err != nil {
		if known(m.ID) {
			// A confirmed PUT can succeed even when Discord returns unexpected
			// attributes. Keep its identity so it can be inspected and managed.
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
		}
		resp.Diagnostics.AddError("Unable to add Discord lobby member", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *lobbyMemberResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m lobbyMemberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	l, err := readLobby(ctx, r.client, m.LobbyID.ValueString(), m.ApplicationID)
	if err != nil {
		if lobbyMissing(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord lobby member", err.Error())
		return
	}
	member := l.member(m.UserID.ValueString())
	if member == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m.apply(l, *member)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *lobbyMemberResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, prior lobbyMemberModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	checkLobbyMetadata(&resp.Diagnostics, m.Metadata)
	if resp.Diagnostics.HasError() {
		return
	}
	if !validSnowflakes(prior.ApplicationID.ValueString(), prior.LobbyID.ValueString(), prior.UserID.ValueString()) ||
		prior.ID.ValueString() != prior.LobbyID.ValueString()+"/"+prior.UserID.ValueString() ||
		!m.LobbyID.Equal(prior.LobbyID) || !m.UserID.Equal(prior.UserID) ||
		known(m.ID) && !m.ID.Equal(prior.ID) || known(m.ApplicationID) && !m.ApplicationID.Equal(prior.ApplicationID) {
		resp.Diagnostics.AddError("Unexpected lobby membership", "The plan and state must identify the same application, lobby and user.")
		return
	}
	m.ApplicationID = prior.ApplicationID
	if err := r.put(ctx, &m, &prior); err != nil {
		resp.Diagnostics.AddError("Unable to update Discord lobby member", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *lobbyMemberResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m lobbyMemberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	l, err := readLobby(ctx, r.client, m.LobbyID.ValueString(), m.ApplicationID)
	if err != nil {
		if !lobbyMissing(err) {
			resp.Diagnostics.AddError("Unable to verify Discord lobby", err.Error())
		}
		return
	}
	if l.member(m.UserID.ValueString()) == nil {
		return
	}
	if err := r.client.Delete(ctx, m.route()); err != nil && !lobbyMissing(err) {
		resp.Diagnostics.AddError("Unable to remove Discord lobby member", err.Error())
	}
}

func (r *lobbyMemberResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	lobby, user, ok := strings.Cut(req.ID, "/")
	if !ok || !validSnowflakes(lobby, user) {
		resp.Diagnostics.AddError("Invalid lobby membership ID", "Import using lobby_id/user_id.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("lobby_id"), lobby)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), user)...)
}

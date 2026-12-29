package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type guildBotProfileResource struct{ resourceClient }
type guildBotProfileModel struct {
	ServerID      types.String `tfsdk:"server_id"`
	UserID        types.String `tfsdk:"user_id"`
	Bio           types.String `tfsdk:"bio"`
	AvatarDataURI types.String `tfsdk:"avatar_data_uri"`
	BannerDataURI types.String `tfsdk:"banner_data_uri"`
	AvatarHash    types.String `tfsdk:"avatar_hash"`
	BannerHash    types.String `tfsdk:"banner_hash"`
}

func NewGuildBotProfileResource() resource.Resource { return &guildBotProfileResource{} }

func (r *guildBotProfileResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_guild_bot_profile"
}

func (r *guildBotProfileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Adopts the [current bot's profile in one guild](https://docs.discord.com/developers/resources/guild#modify-current-member). Use `discord_member_nickname` for the nickname and `discord_application_bot` for the global profile. Import with the guild ID. Destroy leaves the profile intact. Omit a setting to stop managing it or set it to an empty string to reset it. Discord only returns hashes for images and does not return the bio. The configured values remain in state.",
		Attributes: map[string]schema.Attribute{
			"server_id": resourceID("guild"), "user_id": assignedID("current bot"),
			"bio":             schema.StringAttribute{Optional: true, MarkdownDescription: "Guild bio (up to 300 characters)."},
			"avatar_data_uri": schema.StringAttribute{Optional: true, MarkdownDescription: "Guild avatar as a base64 image data URI."},
			"banner_data_uri": schema.StringAttribute{Optional: true, MarkdownDescription: "Guild banner as a base64 image data URI."},
			"avatar_hash":     schema.StringAttribute{Computed: true, MarkdownDescription: "Guild-specific avatar hash."},
			"banner_hash":     schema.StringAttribute{Computed: true, MarkdownDescription: "Guild-specific banner hash."},
		},
	}
}

func (r *guildBotProfileResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m guildBotProfileModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkProfileImage(&resp.Diagnostics, "avatar_data_uri", m.AvatarDataURI)
	checkProfileImage(&resp.Diagnostics, "banner_data_uri", m.BannerDataURI)
	checkStringLength(&resp.Diagnostics, path.Root("bio"), m.Bio, 0, 300)
}

func (r *guildBotProfileResource) identify(ctx context.Context, m *guildBotProfileModel, prior types.String) error {
	id, err := r.client.BotUserID(ctx)
	if err != nil {
		return err
	}
	if err := checkApplicationIdentity("bot", prior, id); err != nil {
		return err
	}
	if !validSnowflake(id) {
		return fmt.Errorf("invalid bot ID")
	}
	m.UserID = types.StringValue(id)
	return nil
}

func (m *guildBotProfileModel) refresh(member memberAttributes) error {
	if member.User.ID != m.UserID.ValueString() {
		return fmt.Errorf("received a different member ID for the guild bot profile")
	}
	m.AvatarHash = types.StringPointerValue(member.Avatar)
	m.BannerHash = types.StringPointerValue(member.Banner)
	return nil
}

func (r *guildBotProfileResource) apply(ctx context.Context, plan tfsdk.Plan, prior guildBotProfileModel, state *tfsdk.State, diags *diag.Diagnostics) {
	var m guildBotProfileModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return
	}
	if known(prior.ServerID) && !m.ServerID.Equal(prior.ServerID) {
		diags.AddError("Unexpected Discord guild bot profile", "Changing the guild requires replacing the profile binding. Create a new plan.")
		return
	}
	if err := r.identify(ctx, &m, prior.UserID); err != nil {
		diags.AddError("Unable to identify Discord bot", err.Error())
		return
	}
	body := map[string]any{}
	applicationPatchString(body, "bio", m.Bio, prior.Bio)
	applicationPatchString(body, "avatar", m.AvatarDataURI, prior.AvatarDataURI)
	applicationPatchString(body, "banner", m.BannerDataURI, prior.BannerDataURI)
	var a memberAttributes
	var err error
	if len(body) > 0 {
		err = r.client.Write(ctx, "PATCH", memberPath(m.ServerID.ValueString(), "@me"), body, &a)
	} else {
		err = r.client.Get(ctx, memberPath(m.ServerID.ValueString(), m.UserID.ValueString()), &a)
	}
	if err == nil {
		err = m.refresh(a)
	}
	if err != nil {
		diags.AddError("Unable to apply Discord guild bot profile", err.Error())
		return
	}
	diags.Append(state.Set(ctx, &m)...)
}

func (r *guildBotProfileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, guildBotProfileModel{}, &resp.State, &resp.Diagnostics)
}

func (r *guildBotProfileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m guildBotProfileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.identify(ctx, &m, m.UserID); err != nil {
		resp.Diagnostics.AddError("Unable to identify Discord bot", err.Error())
		return
	}
	var member memberAttributes
	if err := r.client.Get(ctx, memberPath(m.ServerID.ValueString(), m.UserID.ValueString()), &member); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord guild bot profile", err.Error())
		return
	}
	if err := m.refresh(member); err != nil {
		resp.Diagnostics.AddError("Unexpected Discord member", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *guildBotProfileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var prior guildBotProfileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if !resp.Diagnostics.HasError() {
		r.apply(ctx, req.Plan, prior, &resp.State, &resp.Diagnostics)
	}
}

func (r *guildBotProfileResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *guildBotProfileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid guild bot profile import ID", "Expected a guild ID.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), req.ID)...)
}

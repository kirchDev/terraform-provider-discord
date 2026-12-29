package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.ResourceWithConfigure      = (*applicationBotResource)(nil)
	_ resource.ResourceWithImportState    = (*applicationBotResource)(nil)
	_ resource.ResourceWithValidateConfig = (*applicationBotResource)(nil)
)

// NewApplicationBotResource returns a new discord_application_bot resource.
func NewApplicationBotResource() resource.Resource { return &applicationBotResource{} }

type applicationBotResource struct{ applicationSelfResource }

type applicationBotResourceModel struct {
	applicationBotModel
	AvatarDataURI types.String `tfsdk:"avatar_data_uri"`
	BannerDataURI types.String `tfsdk:"banner_data_uri"`
}

func (r *applicationBotResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_bot"
}

func (r *applicationBotResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{}
	for name, a := range applicationBotAttributes() {
		attrs[name] = a
	}
	attrs["id"] = schema.StringAttribute{MarkdownDescription: "Snowflake ID of the bot user.", Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
	attrs["username"] = schema.StringAttribute{MarkdownDescription: "Bot username (2–32 characters). Discord may change the discriminator when the username changes.", Optional: true, Computed: true}
	attrs["avatar_data_uri"] = schema.StringAttribute{MarkdownDescription: "Global avatar as a base64 image data URI from `discord_local_image`. Use an empty string to remove it. Only the hash is refreshed.", Optional: true}
	attrs["banner_data_uri"] = schema.StringAttribute{MarkdownDescription: "Global banner as a base64 image data URI. Use an empty string to remove it. Only the hash is refreshed.", Optional: true}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the existing [bot user](https://docs.discord.com/developers/resources/user#modify-current-user) selected by the provider token. Only configured settings are managed. Use one resource per bot. Import by bot user ID. Destroy leaves the profile intact.",
		Attributes:          attrs,
	}
}

func (r *applicationBotResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data applicationBotResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkStringLength(&resp.Diagnostics, path.Root("username"), data.Username, 2, 32)
	checkProfileImage(&resp.Diagnostics, "avatar_data_uri", data.AvatarDataURI)
	checkProfileImage(&resp.Diagnostics, "banner_data_uri", data.BannerDataURI)
}

func (r *applicationBotResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, applicationBotResourceModel{}, &resp.State, &resp.Diagnostics)
}

func (r *applicationBotResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var prior applicationBotResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if !resp.Diagnostics.HasError() {
		r.apply(ctx, req.Plan, prior, &resp.State, &resp.Diagnostics)
	}
}

func (r *applicationBotResource) apply(ctx context.Context, plan tfsdk.Plan, prior applicationBotResourceModel, state *tfsdk.State, diags *diag.Diagnostics) {
	var data applicationBotResourceModel
	diags.Append(plan.Get(ctx, &data)...)
	if diags.HasError() {
		return
	}

	var bot applicationBotWire
	if err := r.client.Get(ctx, "/users/@me", &bot); err != nil {
		diags.AddError("Unable to read Discord bot user", err.Error())
		return
	}
	if err := checkApplicationIdentity("bot user", prior.ID, bot.ID); err != nil {
		diags.AddError("Unexpected Discord bot user", err.Error())
		return
	}
	body := map[string]any{}
	applicationPatchString(body, "avatar", data.AvatarDataURI, prior.AvatarDataURI)
	applicationPatchString(body, "banner", data.BannerDataURI, prior.BannerDataURI)
	if v := data.Username; known(v) && v.ValueString() != bot.Username {
		if v.Equal(prior.Username) {
			diags.AddError("Discord bot username changed", "The current username differs from the unchanged username in the plan. Refresh and create a new plan before updating the bot.")
			return
		}
		body["username"] = v.ValueString()
	}
	if len(body) > 0 {
		// BotAccountPatchRequest includes username even for an image-only update.
		if _, ok := body["username"]; !ok {
			body["username"] = bot.Username
		}
		var updated applicationBotWire
		if err := r.client.Write(ctx, "PATCH", "/users/@me", body, &updated); err != nil {
			diags.AddError("Unable to update Discord bot user", err.Error())
			return
		}
		if err := checkApplicationIdentity("bot user", types.StringValue(bot.ID), updated.ID); err != nil {
			diags.AddError("Unexpected Discord bot user", err.Error())
			return
		}
		bot = updated
	}
	data.applicationBotModel = bot.model()
	diags.Append(state.Set(ctx, &data)...)
}

func (r *applicationBotResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data applicationBotResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var bot applicationBotWire
	if err := r.client.Get(ctx, "/users/@me", &bot); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord bot user", err.Error())
		return
	}
	if err := checkApplicationIdentity("bot user", data.ID, bot.ID); err != nil {
		resp.Diagnostics.AddError("Unexpected Discord bot user", err.Error())
		return
	}
	data.applicationBotModel = bot.model()
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

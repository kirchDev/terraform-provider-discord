package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ datasource.DataSourceWithConfigure = (*applicationBotDataSource)(nil)

// NewApplicationBotDataSource returns a new discord_application_bot data source.
func NewApplicationBotDataSource() datasource.DataSource {
	return &applicationBotDataSource{}
}

type applicationBotDataSource struct{ applicationDataSourceClient }

type applicationBotWire struct {
	ID            string  `json:"id"`
	Username      string  `json:"username"`
	GlobalName    *string `json:"global_name"`
	Discriminator string  `json:"discriminator"`
	Avatar        *string `json:"avatar"`
	Banner        *string `json:"banner"`
	AccentColor   *int64  `json:"accent_color"`
	PublicFlags   *int64  `json:"public_flags"`
}

type applicationBotModel struct {
	ID            types.String `tfsdk:"id"`
	Username      types.String `tfsdk:"username"`
	GlobalName    types.String `tfsdk:"global_name"`
	Discriminator types.String `tfsdk:"discriminator"`
	AvatarHash    types.String `tfsdk:"avatar_hash"`
	BannerHash    types.String `tfsdk:"banner_hash"`
	AccentColor   types.Int64  `tfsdk:"accent_color"`
	PublicFlags   types.Int64  `tfsdk:"public_flags"`
}

func (a applicationBotWire) model() applicationBotModel {
	return applicationBotModel{
		ID:            types.StringValue(a.ID),
		Username:      types.StringValue(a.Username),
		GlobalName:    types.StringPointerValue(a.GlobalName),
		Discriminator: types.StringValue(a.Discriminator),
		AvatarHash:    types.StringPointerValue(a.Avatar),
		BannerHash:    types.StringPointerValue(a.Banner),
		AccentColor:   types.Int64PointerValue(a.AccentColor),
		PublicFlags:   types.Int64PointerValue(a.PublicFlags),
	}
}

func (d *applicationBotDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_bot"
}

func applicationBotAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":            schema.StringAttribute{MarkdownDescription: "Snowflake ID of the current bot user.", Computed: true},
		"username":      schema.StringAttribute{MarkdownDescription: "Bot username.", Computed: true},
		"global_name":   schema.StringAttribute{MarkdownDescription: "Global display name, if set.", Computed: true},
		"discriminator": schema.StringAttribute{MarkdownDescription: "Discord username discriminator.", Computed: true},
		"avatar_hash":   schema.StringAttribute{MarkdownDescription: "Global avatar hash, if set.", Computed: true},
		"banner_hash":   schema.StringAttribute{MarkdownDescription: "Global profile banner hash, if set.", Computed: true},
		"accent_color":  schema.Int64Attribute{MarkdownDescription: "Profile accent color as a decimal RGB value, if set.", Computed: true},
		"public_flags":  schema.Int64Attribute{MarkdownDescription: "Public user flags, if returned by Discord.", Computed: true},
	}
}

func (d *applicationBotDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Reads the global [bot user profile](https://docs.discord.com/developers/resources/user#get-current-user) associated with the provider token.", Attributes: applicationBotAttributes()}
}

func (d *applicationBotDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var a applicationBotWire
	if err := d.client.Get(ctx, "/users/@me", &a); err != nil {
		resp.Diagnostics.AddError("Unable to read Discord bot user", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, a.model())...)
}

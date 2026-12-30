package provider

import (
	"context"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ datasource.DataSourceWithConfigure = (*applicationDataSource)(nil)

// NewApplicationDataSource returns a new discord_application data source.
func NewApplicationDataSource() datasource.DataSource { return &applicationDataSource{} }

type applicationDataSource struct{ applicationDataSourceClient }

type applicationIDWire struct {
	ID string `json:"id"`
}

func (a *applicationIDWire) value() types.String {
	if a == nil {
		return types.StringNull()
	}
	return types.StringValue(a.ID)
}

type applicationWire struct {
	ID                                string                                `json:"id"`
	Name                              string                                `json:"name"`
	Description                       *string                               `json:"description"`
	Bot                               *applicationIDWire                    `json:"bot"`
	Owner                             *applicationIDWire                    `json:"owner"`
	Team                              *applicationIDWire                    `json:"team"`
	Icon                              *string                               `json:"icon"`
	CoverImage                        *string                               `json:"cover_image"`
	GuildID                           *string                               `json:"guild_id"`
	PrimarySKUID                      *string                               `json:"primary_sku_id"`
	Slug                              *string                               `json:"slug"`
	VerifyKey                         *string                               `json:"verify_key"`
	BotPublic                         *bool                                 `json:"bot_public"`
	BotRequireCodeGrant               *bool                                 `json:"bot_require_code_grant"`
	TermsOfServiceURL                 *string                               `json:"terms_of_service_url"`
	PrivacyPolicyURL                  *string                               `json:"privacy_policy_url"`
	RPCOrigins                        []string                              `json:"rpc_origins"`
	RedirectURIs                      []string                              `json:"redirect_uris"`
	Flags                             *int64                                `json:"flags"`
	FlagsNew                          *string                               `json:"flags_new"`
	ApproximateGuildCount             *int64                                `json:"approximate_guild_count"`
	ApproximateUserInstallCount       *int64                                `json:"approximate_user_install_count"`
	ApproximateUserAuthorizationCount *int64                                `json:"approximate_user_authorization_count"`
	CustomInstallURL                  *string                               `json:"custom_install_url"`
	RoleConnectionsVerificationURL    *string                               `json:"role_connections_verification_url"`
	InteractionsEndpointURL           *string                               `json:"interactions_endpoint_url"`
	EventWebhooksURL                  *string                               `json:"event_webhooks_url"`
	ExplicitContentFilter             *int64                                `json:"explicit_content_filter"`
	MaxParticipants                   *int64                                `json:"max_participants"`
	EligibleOAuth2Scopes              []string                              `json:"eligible_oauth2_scopes"`
	EventWebhooksStatus               *int64                                `json:"event_webhooks_status"`
	EventWebhooksTypes                []string                              `json:"event_webhooks_types"`
	Tags                              []string                              `json:"tags"`
	InstallParams                     *applicationInstallParamsWire         `json:"install_params"`
	IntegrationTypesConfig            map[string]applicationIntegrationWire `json:"integration_types_config"`
}

type applicationDataSourceModel struct {
	ID                                types.String `tfsdk:"id"`
	Name                              types.String `tfsdk:"name"`
	Description                       types.String `tfsdk:"description"`
	BotID                             types.String `tfsdk:"bot_id"`
	OwnerID                           types.String `tfsdk:"owner_id"`
	TeamID                            types.String `tfsdk:"team_id"`
	IconHash                          types.String `tfsdk:"icon_hash"`
	CoverImageHash                    types.String `tfsdk:"cover_image_hash"`
	GuildID                           types.String `tfsdk:"guild_id"`
	PrimarySKUID                      types.String `tfsdk:"primary_sku_id"`
	Slug                              types.String `tfsdk:"slug"`
	VerifyKey                         types.String `tfsdk:"verify_key"`
	BotPublic                         types.Bool   `tfsdk:"bot_public"`
	BotRequireCodeGrant               types.Bool   `tfsdk:"bot_require_code_grant"`
	TermsOfServiceURL                 types.String `tfsdk:"terms_of_service_url"`
	PrivacyPolicyURL                  types.String `tfsdk:"privacy_policy_url"`
	RPCOrigins                        types.Set    `tfsdk:"rpc_origins"`
	RedirectURIs                      types.Set    `tfsdk:"redirect_uris"`
	Flags                             types.Int64  `tfsdk:"flags"`
	FlagsNew                          types.String `tfsdk:"flags_new"`
	GatewayPresenceLimited            types.Bool   `tfsdk:"gateway_presence_limited"`
	GatewayGuildMembersLimited        types.Bool   `tfsdk:"gateway_guild_members_limited"`
	GatewayMessageContentLimited      types.Bool   `tfsdk:"gateway_message_content_limited"`
	ApproximateGuildCount             types.Int64  `tfsdk:"approximate_guild_count"`
	ApproximateUserInstallCount       types.Int64  `tfsdk:"approximate_user_install_count"`
	ApproximateUserAuthorizationCount types.Int64  `tfsdk:"approximate_user_authorization_count"`
	CustomInstallURL                  types.String `tfsdk:"custom_install_url"`
	RoleConnectionsVerificationURL    types.String `tfsdk:"role_connections_verification_url"`
	InteractionsEndpointURL           types.String `tfsdk:"interactions_endpoint_url"`
	EventWebhooksURL                  types.String `tfsdk:"event_webhooks_url"`
	ExplicitContentFilter             types.Int64  `tfsdk:"explicit_content_filter"`
	MaxParticipants                   types.Int64  `tfsdk:"max_participants"`
	EligibleOAuth2Scopes              types.Set    `tfsdk:"eligible_oauth2_scopes"`
	EventWebhooksStatus               types.Int64  `tfsdk:"event_webhooks_status"`
	EventWebhooksTypes                types.Set    `tfsdk:"event_webhooks_types"`
	Tags                              types.Set    `tfsdk:"tags"`
	InstallParams                     types.Object `tfsdk:"install_params"`
	IntegrationTypesConfig            types.Map    `tfsdk:"integration_types_config"`
}

const (
	applicationPresenceLimited       int64 = 1 << 13
	applicationGuildMembersLimited   int64 = 1 << 15
	applicationMessageContentLimited int64 = 1 << 19
)

func (d *applicationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application"
}

func applicationReadOnlyAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"name":                                 schema.StringAttribute{MarkdownDescription: "Application name.", Computed: true},
		"bot_id":                               schema.StringAttribute{MarkdownDescription: "Snowflake ID of the application's bot user.", Computed: true},
		"owner_id":                             schema.StringAttribute{MarkdownDescription: "Snowflake ID of the application owner.", Computed: true},
		"team_id":                              schema.StringAttribute{MarkdownDescription: "Snowflake ID of the team that owns the application, if any.", Computed: true},
		"icon_hash":                            schema.StringAttribute{MarkdownDescription: "Current application icon hash.", Computed: true},
		"cover_image_hash":                     schema.StringAttribute{MarkdownDescription: "Hash of the default rich presence invite cover image.", Computed: true},
		"guild_id":                             schema.StringAttribute{MarkdownDescription: "Snowflake ID of the associated guild, if any.", Computed: true},
		"primary_sku_id":                       schema.StringAttribute{MarkdownDescription: "Snowflake ID of the game's primary SKU, if present.", Computed: true},
		"slug":                                 schema.StringAttribute{MarkdownDescription: "Store page slug, if present.", Computed: true},
		"verify_key":                           schema.StringAttribute{MarkdownDescription: "Hex-encoded public key for verifying interactions.", Computed: true},
		"bot_public":                           schema.BoolAttribute{MarkdownDescription: "Whether users other than the owner can add the bot to guilds.", Computed: true},
		"bot_require_code_grant":               schema.BoolAttribute{MarkdownDescription: "Whether adding the bot requires a full OAuth2 authorization code grant.", Computed: true},
		"terms_of_service_url":                 schema.StringAttribute{MarkdownDescription: "Application terms of service URL.", Computed: true},
		"privacy_policy_url":                   schema.StringAttribute{MarkdownDescription: "Application privacy policy URL.", Computed: true},
		"rpc_origins":                          schema.SetAttribute{MarkdownDescription: "Allowed RPC origins, if enabled.", ElementType: types.StringType, Computed: true},
		"explicit_content_filter":              schema.Int64Attribute{MarkdownDescription: "Application setting for interactions, reported by the [v10 OpenAPI](https://github.com/discord/discord-api-spec#spec-conventions) only. `0` inherits the guild filter and `1` always scans interactions. Null if unavailable.", Computed: true},
		"max_participants":                     schema.Int64Attribute{MarkdownDescription: "Raw [Activity](https://docs.discord.com/developers/activities/development-guides/assets-and-metadata) participant limit from the [v10 OpenAPI](https://github.com/discord/discord-api-spec#spec-conventions). Preserves `-1` as returned. Null if unavailable.", Computed: true},
		"eligible_oauth2_scopes":               schema.SetAttribute{MarkdownDescription: "OAuth2 scopes the application is eligible to request, as reported by the [v10 OpenAPI](https://github.com/discord/discord-api-spec#spec-conventions). Eligibility does not grant authorization. Null if unavailable. An empty set means Discord returned no scopes.", ElementType: types.StringType, Computed: true},
		"redirect_uris":                        schema.SetAttribute{MarkdownDescription: "OAuth2 redirect URIs registered for the application.", ElementType: types.StringType, Computed: true},
		"flags":                                schema.Int64Attribute{MarkdownDescription: "Legacy numeric application flags (bits 0–30). Use `flags_new` for the full set.", Computed: true},
		"flags_new":                            schema.StringAttribute{MarkdownDescription: "Full application flags as a decimal string, including bits above 30.", Computed: true},
		"approximate_guild_count":              schema.Int64Attribute{MarkdownDescription: "Approximate number of guilds with the application installed.", Computed: true},
		"approximate_user_install_count":       schema.Int64Attribute{MarkdownDescription: "Approximate number of user installations.", Computed: true},
		"approximate_user_authorization_count": schema.Int64Attribute{MarkdownDescription: "Approximate number of users who authorized the application.", Computed: true},
	}
}

func (d *applicationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := applicationReadOnlyAttributes()
	attrs["id"] = schema.StringAttribute{MarkdownDescription: "Snowflake ID of the application.", Computed: true}
	for name, attribute := range applicationSettings(false) {
		attrs[name] = attribute
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads the bot's own [Discord application](https://docs.discord.com/developers/resources/application#get-current-application). Use its `id` for commands, emojis and linked role metadata.",
		Attributes:          attrs,
	}
}

func (d *applicationDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var a applicationWire
	if err := d.client.Get(ctx, "/applications/@me", &a); err != nil {
		resp.Diagnostics.AddError("Unable to read Discord application", err.Error())
		return
	}
	var data applicationDataSourceModel
	data.refresh(ctx, a, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

func (m *applicationDataSourceModel) refresh(ctx context.Context, a applicationWire, diags *diag.Diagnostics) {
	m.ID = types.StringValue(a.ID)
	m.Name = types.StringValue(a.Name)
	m.Description = types.StringPointerValue(a.Description)
	m.BotID = a.Bot.value()
	m.OwnerID = a.Owner.value()
	m.TeamID = a.Team.value()
	m.IconHash = types.StringPointerValue(a.Icon)
	m.CoverImageHash = types.StringPointerValue(a.CoverImage)
	m.GuildID = types.StringPointerValue(a.GuildID)
	m.PrimarySKUID = types.StringPointerValue(a.PrimarySKUID)
	m.Slug = types.StringPointerValue(a.Slug)
	m.VerifyKey = types.StringPointerValue(a.VerifyKey)
	m.BotPublic = types.BoolPointerValue(a.BotPublic)
	m.BotRequireCodeGrant = types.BoolPointerValue(a.BotRequireCodeGrant)
	m.TermsOfServiceURL = types.StringPointerValue(a.TermsOfServiceURL)
	m.PrivacyPolicyURL = types.StringPointerValue(a.PrivacyPolicyURL)
	m.Flags = types.Int64PointerValue(a.Flags)
	m.FlagsNew = types.StringPointerValue(a.FlagsNew)
	limited := func(mask int64) types.Bool {
		if a.Flags == nil {
			return types.BoolNull()
		}
		return types.BoolValue(*a.Flags&mask != 0)
	}
	m.GatewayPresenceLimited = limited(applicationPresenceLimited)
	m.GatewayGuildMembersLimited = limited(applicationGuildMembersLimited)
	m.GatewayMessageContentLimited = limited(applicationMessageContentLimited)
	m.ApproximateGuildCount = types.Int64PointerValue(a.ApproximateGuildCount)
	m.ApproximateUserInstallCount = types.Int64PointerValue(a.ApproximateUserInstallCount)
	m.ApproximateUserAuthorizationCount = types.Int64PointerValue(a.ApproximateUserAuthorizationCount)
	m.CustomInstallURL = applicationNullableString(m.CustomInstallURL, a.CustomInstallURL)
	m.RoleConnectionsVerificationURL = applicationNullableString(m.RoleConnectionsVerificationURL, a.RoleConnectionsVerificationURL)
	m.InteractionsEndpointURL = applicationNullableString(m.InteractionsEndpointURL, a.InteractionsEndpointURL)
	m.EventWebhooksURL = applicationNullableString(m.EventWebhooksURL, a.EventWebhooksURL)
	m.ExplicitContentFilter = types.Int64PointerValue(a.ExplicitContentFilter)
	m.MaxParticipants = types.Int64PointerValue(a.MaxParticipants)
	m.EventWebhooksStatus = types.Int64PointerValue(a.EventWebhooksStatus)
	set := func(values []string) types.Set {
		if values == nil {
			values = []string{}
		}
		result, d := types.SetValueFrom(ctx, types.StringType, values)
		diags.Append(d...)
		return result
	}
	m.EligibleOAuth2Scopes = types.SetNull(types.StringType)
	if a.EligibleOAuth2Scopes != nil {
		// The API returns an array and does not guarantee unique scopes.
		scopes := slices.Sorted(slices.Values(a.EligibleOAuth2Scopes))
		m.EligibleOAuth2Scopes = set(slices.Compact(scopes))
	}
	m.RPCOrigins = set(a.RPCOrigins)
	m.RedirectURIs = set(a.RedirectURIs)
	m.EventWebhooksTypes = set(a.EventWebhooksTypes)
	m.Tags = set(a.Tags)
	m.InstallParams = applicationInstallObject(ctx, a.InstallParams, diags)
	m.IntegrationTypesConfig = applicationIntegrationMap(ctx, a.IntegrationTypesConfig, diags)
}

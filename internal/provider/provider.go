package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// Ensure DiscordProvider satisfies the provider.Provider interface.
var _ provider.Provider = (*DiscordProvider)(nil)

// DiscordProvider is the provider implementation.
type DiscordProvider struct {
	// version is set to the release version on build, or "dev" for local builds.
	version string
}

// defaultAuditLogReason is recorded in the guild audit log for changes this
// provider makes, unless overridden (or disabled with an empty string).
const defaultAuditLogReason = "Managed by OpenTofu (terraform-provider-discord)"

// DiscordProviderModel maps provider schema data to a Go type.
type DiscordProviderModel struct {
	Token          types.String `tfsdk:"token"`
	Endpoint       types.String `tfsdk:"endpoint"`
	AuditLogReason types.String `tfsdk:"audit_log_reason"`
}

// New returns a function that instantiates the provider.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &DiscordProvider{version: version}
	}
}

func (p *DiscordProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "discord"
	resp.Version = p.version
}

func (p *DiscordProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage [Discord](https://discord.com) guild infrastructure — servers, roles, channels, " +
			"permissions, members, webhooks, events and moderation — as code. One bot token manages every guild the " +
			"bot is a member of.",
		Attributes: map[string]schema.Attribute{
			"token": schema.StringAttribute{
				MarkdownDescription: "Discord bot token. The provider authenticates as `Bot <token>`. " +
					"May also be set via the `DISCORD_TOKEN` environment variable.",
				Optional:  true,
				Sensitive: true,
			},
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "Base URL of the Discord REST API. Defaults to `https://discord.com/api/v10`. " +
					"May also be set via `DISCORD_ENDPOINT` (mainly for testing).",
				Optional: true,
			},
			"audit_log_reason": schema.StringAttribute{
				MarkdownDescription: "Reason recorded in the guild audit log (`X-Audit-Log-Reason`) for every change this " +
					"provider makes. Supply plain text up to 512 characters. The provider URL-encodes the UTF-8 header. Defaults to `" + defaultAuditLogReason + "`. Set to an empty string to disable. " +
					"May also be set via `DISCORD_AUDIT_LOG_REASON`.",
				Optional: true,
			},
		},
	}
}

func (p *DiscordProvider) ValidateConfig(ctx context.Context, req provider.ValidateConfigRequest, resp *provider.ValidateConfigResponse) {
	var reason types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("audit_log_reason"), &reason)...)
	checkStringLength(&resp.Diagnostics, path.Root("audit_log_reason"), reason, 0, 512)
}

func (p *DiscordProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config DiscordProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if config.Token.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("token"),
			"Unknown Discord bot token",
			"The provider cannot create the Discord API client because the token is unknown. "+
				"Set the value statically in the configuration or via the DISCORD_TOKEN environment variable.",
		)
		return
	}

	if config.Endpoint.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Unknown Discord endpoint", "Set a known API endpoint before configuring the client.")
	}
	if config.AuditLogReason.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("audit_log_reason"), "Unknown Discord audit log reason", "Set a known audit log reason before configuring the client.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	// Env vars are the default; explicit config wins.
	token := os.Getenv("DISCORD_TOKEN")
	if !config.Token.IsNull() {
		token = config.Token.ValueString()
	}

	endpoint := os.Getenv("DISCORD_ENDPOINT")
	if !config.Endpoint.IsNull() {
		endpoint = config.Endpoint.ValueString()
	}

	if token == "" {
		resp.Diagnostics.AddAttributeError(
			path.Root("token"),
			"Missing Discord bot token",
			"Set the provider `token` argument or the DISCORD_TOKEN environment variable.",
		)
		return
	}

	// Audit-log reason: explicit config wins, else the env var (if present),
	// else the default. An empty string disables the header.
	reason := defaultAuditLogReason
	if v, ok := os.LookupEnv("DISCORD_AUDIT_LOG_REASON"); ok {
		reason = v
	}
	if !config.AuditLogReason.IsNull() {
		reason = config.AuditLogReason.ValueString()
	}

	checkStringLength(&resp.Diagnostics, path.Root("audit_log_reason"), types.StringValue(reason), 0, 512)
	if resp.Diagnostics.HasError() {
		return
	}
	c := client.New(endpoint, token, reason)
	resp.DataSourceData = c
	resp.ResourceData = c
}

func (p *DiscordProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		// Guilds
		NewManagedServerResource,
		NewGuildTemplateResource,
		NewGuildWidgetResource,
		NewWelcomeScreenResource,
		NewServerOnboardingResource,
		NewMemberVerificationResource,

		// Roles and permissions
		NewRoleResource,
		NewRoleEveryoneResource,
		NewRoleOrderResource,
		NewChannelPermissionResource,

		// Channels
		NewCategoryChannelResource,
		NewTextChannelResource,
		NewVoiceChannelResource,
		NewNewsChannelResource,
		NewStageChannelResource,
		NewForumChannelResource,
		NewMediaChannelResource,
		NewChannelOrderResource,
		NewChannelFollowResource,

		// Threads and posts
		NewThreadResource,
		NewThreadMemberResource,
		NewForumPostResource,

		// Members and moderation
		NewGuildBotProfileResource,
		NewMemberNicknameResource,
		NewMemberRoleResource,
		NewMemberRolesResource,
		NewMemberFlagsResource,
		NewMemberTimeoutResource,
		NewGuildBanResource,
		NewGuildIncidentActionsResource,
		NewAutoModerationRuleResource,

		// Messages
		NewMessageResource,
		NewMessagePinResource,
		NewMessageReactionResource,

		// Invites and webhooks
		NewInviteResource,
		NewInviteTargetUserResource,
		NewWebhookResource,

		// Events and stages
		NewScheduledEventResource,
		NewScheduledEventExceptionResource,
		NewStageInstanceResource,

		// Guild assets
		NewEmojiResource,
		NewStickerResource,
		NewSoundboardSoundResource,

		// Applications
		NewApplicationResource,
		NewApplicationBotResource,
		NewApplicationCommandResource,
		NewApplicationEmojiResource,
		NewApplicationRoleConnectionMetadataResource,

		// Subscriptions
		NewTestEntitlementResource,

		// Server-side lobbies
		NewLobbyResource,
		NewLobbyMemberResource,
	}
}

func (p *DiscordProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		// Guilds
		NewServerDataSource,
		NewServersDataSource,
		NewGuildPreviewDataSource,
		NewGuildTemplateDataSource,
		NewGuildTemplatesDataSource,
		NewGuildWidgetDataSource,
		NewGuildVanityURLDataSource,
		NewWelcomeScreenDataSource,
		NewServerOnboardingDataSource,
		NewGuildHomeSettingsDataSource,
		NewGuildIntegrationsDataSource,
		NewGuildJoinRequestsDataSource,
		NewGuildPruneCountDataSource,
		NewGuildAuditLogDataSource,

		// Roles and permissions
		NewRoleDataSource,
		NewRolesDataSource,
		NewRoleMemberCountsDataSource,
		NewPermissionDataSource,
		NewGuildMemberPermissionsDataSource,
		NewGuildRolePermissionsDataSource,
		NewChannelMemberPermissionsDataSource,
		NewChannelRolePermissionsDataSource,

		// Channels
		NewChannelDataSource,
		NewChannelsDataSource,
		NewVoiceRegionsDataSource,
		NewVoiceStateDataSource,

		// Threads and posts
		NewActiveThreadsDataSource,
		NewArchivedThreadsDataSource,
		NewThreadSearchDataSource,
		NewThreadMemberDataSource,
		NewThreadMembersDataSource,

		// Members and moderation
		NewUserDataSource,
		NewMemberDataSource,
		NewMembersDataSource,
		NewGuildBanDataSource,
		NewBansDataSource,
		NewAutoModerationRuleDataSource,
		NewAutoModerationRulesDataSource,

		// Messages
		NewMessageDataSource,
		NewMessagesDataSource,
		NewChannelPinsDataSource,
		NewGuildMessageSearchDataSource,
		NewMessageReactionUsersDataSource,
		NewPollAnswerVotersDataSource,

		// Invites and webhooks
		NewInviteDataSource,
		NewChannelInvitesDataSource,
		NewGuildInvitesDataSource,
		NewInviteTargetUsersDataSource,
		NewWebhookDataSource,
		NewChannelWebhooksDataSource,
		NewGuildWebhooksDataSource,

		// Events and stages
		NewScheduledEventDataSource,
		NewScheduledEventsDataSource,
		NewScheduledEventUsersDataSource,
		NewScheduledEventUserCountsDataSource,
		NewStageInstanceDataSource,

		// Guild assets
		NewEmojiDataSource,
		NewEmojisDataSource,
		NewStickerDataSource,
		NewStickersDataSource,
		NewStickerPackDataSource,
		NewStickerPacksDataSource,
		NewSoundboardSoundDataSource,
		NewSoundboardSoundsDataSource,

		// Applications
		NewApplicationDataSource,
		NewApplicationBotDataSource,
		NewApplicationCommandDataSource,
		NewApplicationCommandsDataSource,
		NewApplicationCommandPermissionsDataSource,
		NewApplicationEmojiDataSource,
		NewApplicationEmojisDataSource,
		NewApplicationRoleConnectionMetadataDataSource,
		NewApplicationActivityInstanceDataSource,
		NewApplicationIdentitiesDataSource,
		NewApplicationIdentitiesByExternalIDDataSource,
		NewApplicationIdentityProfileDataSource,
		NewGatewayDataSource,

		// Subscriptions
		NewApplicationSKUsDataSource,
		NewApplicationEntitlementDataSource,
		NewApplicationEntitlementsDataSource,
		NewSKUSubscriptionDataSource,
		NewSKUSubscriptionsDataSource,

		// Server-side lobbies
		NewLobbyDataSource,

		// Local helpers
		NewColorDataSource,
		NewLocalImageDataSource,
		NewLocalFileDataSource,
	}
}

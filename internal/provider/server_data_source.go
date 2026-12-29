package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// --- API-read data-source exemplar. Fetches a single Discord guild by id. New
// data sources follow this shape: an *Attributes struct, a *DataSourceModel,
// Configure (grabs *client.Client), and a Read that GETs and maps. ---

var (
	_ datasource.DataSource              = (*serverDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*serverDataSource)(nil)
)

// NewServerDataSource returns a new discord_server data source.
func NewServerDataSource() datasource.DataSource {
	return &serverDataSource{}
}

type serverDataSource struct {
	client *client.Client
}

type serverDataSourceModel struct {
	ApplicationID                          types.String `tfsdk:"application_id"`
	MFALevel                               types.Int64  `tfsdk:"mfa_level"`
	NSFWLevel                              types.Int64  `tfsdk:"nsfw_level"`
	PremiumTier                            types.Int64  `tfsdk:"premium_tier"`
	PremiumSubscriptionCount               types.Int64  `tfsdk:"premium_subscription_count"`
	MaxPresences                           types.Int64  `tfsdk:"max_presences"`
	MaxMembers                             types.Int64  `tfsdk:"max_members"`
	MaxVideoChannelUsers                   types.Int64  `tfsdk:"max_video_channel_users"`
	MaxStageVideoChannelUsers              types.Int64  `tfsdk:"max_stage_video_channel_users"`
	WidgetEnabled                          types.Bool   `tfsdk:"widget_enabled"`
	WidgetChannelID                        types.String `tfsdk:"widget_channel_id"`
	HomeHeaderHash                         types.String `tfsdk:"home_header_hash"`
	PremiumProgressBarEnabledUserUpdatedAt types.String `tfsdk:"premium_progress_bar_enabled_user_updated_at"`
	BannerHash                             types.String `tfsdk:"banner_hash"`
	DiscoverySplashHash                    types.String `tfsdk:"discovery_splash_hash"`
	VanityURLCode                          types.String `tfsdk:"vanity_url_code"`
	PublicUpdatesChannelID                 types.String `tfsdk:"public_updates_channel_id"`
	SafetyAlertsChannelID                  types.String `tfsdk:"safety_alerts_channel_id"`
	ApproximateMemberCount                 types.Int64  `tfsdk:"approximate_member_count"`
	ApproximatePresenceCount               types.Int64  `tfsdk:"approximate_presence_count"`
	DefaultMessageNotifications            types.Int64  `tfsdk:"default_message_notifications"`
	ExplicitContentFilter                  types.Int64  `tfsdk:"explicit_content_filter"`
	SystemChannelFlags                     types.Int64  `tfsdk:"system_channel_flags"`
	InvitesDisabledUntil                   types.String `tfsdk:"invites_disabled_until"`
	DMsDisabledUntil                       types.String `tfsdk:"dms_disabled_until"`
	DMSpamDetectedAt                       types.String `tfsdk:"dm_spam_detected_at"`
	RaidDetectedAt                         types.String `tfsdk:"raid_detected_at"`
	Features                               types.Set    `tfsdk:"features"`
	RoleIDs                                types.Set    `tfsdk:"role_ids"`
	EmojiIDs                               types.Set    `tfsdk:"emoji_ids"`
	StickerIDs                             types.Set    `tfsdk:"sticker_ids"`
	ServerID                               types.String `tfsdk:"server_id"`
	Name                                   types.String `tfsdk:"name"`
	Description                            types.String `tfsdk:"description"`
	OwnerID                                types.String `tfsdk:"owner_id"`
	AfkChannelID                           types.String `tfsdk:"afk_channel_id"`
	AfkTimeout                             types.Int64  `tfsdk:"afk_timeout"`
	VerificationLevel                      types.Int64  `tfsdk:"verification_level"`
	IconHash                               types.String `tfsdk:"icon_hash"`
	SplashHash                             types.String `tfsdk:"splash_hash"`
	SystemChannelID                        types.String `tfsdk:"system_channel_id"`
	RulesChannelID                         types.String `tfsdk:"rules_channel_id"`
	PreferredLocale                        types.String `tfsdk:"preferred_locale"`
	PremiumProgressBarEnabled              types.Bool   `tfsdk:"premium_progress_bar_enabled"`
}

func (d *serverDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server"
}

func (d *serverDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single Discord guild (server) by id.",
		Attributes: map[string]schema.Attribute{
			"application_id":                schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the application that created the guild, if any."},
			"mfa_level":                     schema.Int64Attribute{Computed: true, MarkdownDescription: "MFA requirement for moderation actions."},
			"nsfw_level":                    schema.Int64Attribute{Computed: true, MarkdownDescription: "Guild age-restriction level."},
			"premium_tier":                  schema.Int64Attribute{Computed: true, MarkdownDescription: "Server Boost tier."},
			"premium_subscription_count":    schema.Int64Attribute{Computed: true, MarkdownDescription: "Current number of boosts."},
			"max_presences":                 schema.Int64Attribute{Computed: true, MarkdownDescription: "Maximum number of presences, when available."},
			"max_members":                   schema.Int64Attribute{Computed: true, MarkdownDescription: "Maximum number of guild members."},
			"max_video_channel_users":       schema.Int64Attribute{Computed: true, MarkdownDescription: "Maximum participants in video channels."},
			"max_stage_video_channel_users": schema.Int64Attribute{Computed: true, MarkdownDescription: "Maximum video participants in stage channels."},
			"widget_enabled":                schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the guild widget is enabled."},
			"widget_channel_id":             schema.StringAttribute{Computed: true, MarkdownDescription: "Channel selected for widget invites."},
			"home_header_hash":              schema.StringAttribute{Computed: true, MarkdownDescription: "Guild home header image hash."},
			"premium_progress_bar_enabled_user_updated_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When a user last updated the boost progress bar setting."},
			"banner_hash":                   schema.StringAttribute{Computed: true, MarkdownDescription: "Guild banner hash."},
			"discovery_splash_hash":         schema.StringAttribute{Computed: true, MarkdownDescription: "Discovery splash hash."},
			"vanity_url_code":               schema.StringAttribute{Computed: true, MarkdownDescription: "Vanity invite code."},
			"public_updates_channel_id":     schema.StringAttribute{Computed: true, MarkdownDescription: "Community updates channel ID."},
			"safety_alerts_channel_id":      schema.StringAttribute{Computed: true, MarkdownDescription: "Safety alerts channel ID."},
			"approximate_member_count":      schema.Int64Attribute{Computed: true, MarkdownDescription: "Approximate member count."},
			"approximate_presence_count":    schema.Int64Attribute{Computed: true, MarkdownDescription: "Approximate number of online members."},
			"default_message_notifications": schema.Int64Attribute{Computed: true, MarkdownDescription: "Default notification setting."},
			"explicit_content_filter":       schema.Int64Attribute{Computed: true, MarkdownDescription: "Explicit content filter level."},
			"system_channel_flags":          schema.Int64Attribute{Computed: true, MarkdownDescription: "System message flags."},
			"invites_disabled_until":        schema.StringAttribute{Computed: true, MarkdownDescription: "Expiration of an incident-related invite pause."},
			"dms_disabled_until":            schema.StringAttribute{Computed: true, MarkdownDescription: "Expiration of an incident-related direct message pause."},
			"dm_spam_detected_at":           schema.StringAttribute{Computed: true, MarkdownDescription: "When Discord detected direct message spam."},
			"raid_detected_at":              schema.StringAttribute{Computed: true, MarkdownDescription: "When Discord detected a raid."},
			"features":                      schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "All enabled features."},
			"role_ids":                      schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Role IDs."},
			"emoji_ids":                     schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Custom emoji IDs."},
			"sticker_ids":                   schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Custom sticker IDs."},
			"server_id":                     schema.StringAttribute{MarkdownDescription: "Snowflake ID of the guild.", Required: true},
			"name":                          schema.StringAttribute{MarkdownDescription: "Guild name.", Computed: true},
			"description":                   schema.StringAttribute{MarkdownDescription: "Guild description.", Computed: true},
			"owner_id":                      schema.StringAttribute{MarkdownDescription: "Snowflake ID of the owner.", Computed: true},
			"afk_channel_id":                schema.StringAttribute{MarkdownDescription: "Snowflake ID of the AFK channel.", Computed: true},
			"afk_timeout":                   schema.Int64Attribute{MarkdownDescription: "AFK timeout in seconds.", Computed: true},
			"verification_level":            schema.Int64Attribute{MarkdownDescription: "Verification level.", Computed: true},
			"icon_hash":                     schema.StringAttribute{MarkdownDescription: "Guild icon hash.", Computed: true},
			"splash_hash":                   schema.StringAttribute{MarkdownDescription: "Invite splash hash.", Computed: true},
			"system_channel_id":             schema.StringAttribute{MarkdownDescription: "Snowflake ID of the system channel.", Computed: true},
			"rules_channel_id":              schema.StringAttribute{MarkdownDescription: "Snowflake ID of the rules channel.", Computed: true},
			"preferred_locale":              schema.StringAttribute{MarkdownDescription: "Preferred locale.", Computed: true},
			"premium_progress_bar_enabled":  schema.BoolAttribute{MarkdownDescription: "Whether the boost progress bar is enabled.", Computed: true},
		},
	}
}

func (d *serverDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	d.client = c
}

func (d *serverDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data serverDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var a guildAttributes
	if err := d.client.Get(ctx, "/guilds/"+data.ServerID.ValueString()+"?with_counts=true", &a); err != nil {
		resp.Diagnostics.AddError("Unable to read Discord guild", err.Error())
		return
	}

	data.ApplicationID = types.StringPointerValue(a.ApplicationID)
	data.MFALevel = types.Int64PointerValue(a.MFALevel)
	data.NSFWLevel = types.Int64PointerValue(a.NSFWLevel)
	data.PremiumTier = types.Int64PointerValue(a.PremiumTier)
	data.PremiumSubscriptionCount = types.Int64PointerValue(a.PremiumSubscriptionCount)
	data.MaxPresences = types.Int64PointerValue(a.MaxPresences)
	data.MaxMembers = types.Int64PointerValue(a.MaxMembers)
	data.MaxVideoChannelUsers = types.Int64PointerValue(a.MaxVideoChannelUsers)
	data.MaxStageVideoChannelUsers = types.Int64PointerValue(a.MaxStageVideoChannelUsers)
	data.WidgetEnabled = types.BoolPointerValue(a.WidgetEnabled)
	data.WidgetChannelID = types.StringPointerValue(a.WidgetChannelID)
	data.HomeHeaderHash = types.StringPointerValue(a.HomeHeader)
	data.PremiumProgressBarEnabledUserUpdatedAt = types.StringPointerValue(a.PremiumProgressBarEnabledUserUpdatedAt)
	data.BannerHash = types.StringPointerValue(a.Banner)
	data.DiscoverySplashHash = types.StringPointerValue(a.DiscoverySplash)
	data.VanityURLCode = types.StringPointerValue(a.VanityURLCode)
	data.PublicUpdatesChannelID = types.StringPointerValue(a.PublicUpdatesChannelID)
	data.SafetyAlertsChannelID = types.StringPointerValue(a.SafetyAlertsChannelID)
	data.ApproximateMemberCount = types.Int64PointerValue(a.ApproximateMemberCount)
	data.ApproximatePresenceCount = types.Int64PointerValue(a.ApproximatePresenceCount)
	data.DefaultMessageNotifications = types.Int64Value(a.DefaultMessageNotifications)
	data.ExplicitContentFilter = types.Int64Value(a.ExplicitContentFilter)
	data.SystemChannelFlags = types.Int64Value(a.SystemChannelFlags)
	data.InvitesDisabledUntil = types.StringPointerValue(a.Incidents.InvitesDisabledUntil)
	data.DMsDisabledUntil = types.StringPointerValue(a.Incidents.DMsDisabledUntil)
	data.DMSpamDetectedAt = types.StringPointerValue(a.Incidents.DMSpamDetectedAt)
	data.RaidDetectedAt = types.StringPointerValue(a.Incidents.RaidDetectedAt)
	data.Features = stringSetValue(a.Features)
	data.RoleIDs = assetIDs(a.Roles)
	data.StickerIDs = assetIDs(a.Stickers)
	data.EmojiIDs = assetIDs(a.Emojis)
	data.Name = types.StringValue(a.Name)
	data.Description = types.StringPointerValue(a.Description)
	data.OwnerID = types.StringValue(a.OwnerID)
	data.AfkChannelID = types.StringPointerValue(a.AfkChannelID)
	data.AfkTimeout = types.Int64Value(a.AfkTimeout)
	data.VerificationLevel = types.Int64Value(a.VerificationLevel)
	data.IconHash = types.StringPointerValue(a.Icon)
	data.SplashHash = types.StringPointerValue(a.Splash)
	data.SystemChannelID = types.StringPointerValue(a.SystemChannelID)
	data.RulesChannelID = types.StringPointerValue(a.RulesChannelID)
	data.PreferredLocale = types.StringValue(a.PreferredLocale)
	data.PremiumProgressBarEnabled = types.BoolValue(a.PremiumProgressBarEnabled)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

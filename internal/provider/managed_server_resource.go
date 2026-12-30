package provider

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// --- Manage-not-create exemplar. A bot cannot create or delete a guild, so this
// resource *adopts* an existing one: Create PATCHes the live guild to match the
// config (it never POSTs), Delete is a no-op that only drops the guild from state
// (the guild itself is left untouched). Import-first: bring the live guild under
// management with `tofu import`. Pair with `prevent_destroy` in config. ---

var (
	_ resource.Resource                = (*managedServerResource)(nil)
	_ resource.ResourceWithConfigure   = (*managedServerResource)(nil)
	_ resource.ResourceWithImportState = (*managedServerResource)(nil)
)

// NewManagedServerResource returns a new discord_managed_server resource.
func NewManagedServerResource() resource.Resource {
	return &managedServerResource{}
}

type managedServerResource struct {
	client *client.Client
}

// guildAttributes mirrors the fields of a Discord guild object this resource maps.
type guildAttributes struct {
	ID                                     string         `json:"id"`
	ApproximateMemberCount                 *int64         `json:"approximate_member_count"`
	ApproximatePresenceCount               *int64         `json:"approximate_presence_count"`
	Incidents                              guildIncidents `json:"incidents_data"`
	Roles                                  []guildAssetID `json:"roles"`
	Emojis                                 []guildAssetID `json:"emojis"`
	Stickers                               []guildAssetID `json:"stickers"`
	ApplicationID                          *string        `json:"application_id"`
	MFALevel                               *int64         `json:"mfa_level"`
	NSFWLevel                              *int64         `json:"nsfw_level"`
	PremiumTier                            *int64         `json:"premium_tier"`
	PremiumSubscriptionCount               *int64         `json:"premium_subscription_count"`
	MaxPresences                           *int64         `json:"max_presences"`
	MaxMembers                             *int64         `json:"max_members"`
	MaxVideoChannelUsers                   *int64         `json:"max_video_channel_users"`
	MaxStageVideoChannelUsers              *int64         `json:"max_stage_video_channel_users"`
	WidgetEnabled                          *bool          `json:"widget_enabled"`
	WidgetChannelID                        *string        `json:"widget_channel_id"`
	HomeHeader                             *string        `json:"home_header"`
	PremiumProgressBarEnabledUserUpdatedAt *string        `json:"premium_progress_bar_enabled_user_updated_at"`
	Name                                   string         `json:"name"`
	Description                            *string        `json:"description"`
	Region                                 *string        `json:"region"`
	OwnerID                                string         `json:"owner_id"`
	AfkChannelID                           *string        `json:"afk_channel_id"`
	AfkTimeout                             int64          `json:"afk_timeout"`
	DefaultMessageNotifications            int64          `json:"default_message_notifications"`
	ExplicitContentFilter                  int64          `json:"explicit_content_filter"`
	VerificationLevel                      int64          `json:"verification_level"`
	Icon                                   *string        `json:"icon"`
	Splash                                 *string        `json:"splash"`
	Banner                                 *string        `json:"banner"`
	DiscoverySplash                        *string        `json:"discovery_splash"`
	SystemChannelID                        *string        `json:"system_channel_id"`
	RulesChannelID                         *string        `json:"rules_channel_id"`
	PublicUpdatesChannelID                 *string        `json:"public_updates_channel_id"`
	SafetyAlertsChannelID                  *string        `json:"safety_alerts_channel_id"`
	SystemChannelFlags                     int64          `json:"system_channel_flags"`
	PreferredLocale                        string         `json:"preferred_locale"`
	PremiumProgressBarEnabled              bool           `json:"premium_progress_bar_enabled"`
	Features                               []string       `json:"features"`
	VanityURLCode                          *string        `json:"vanity_url_code"`
}

type guildIncidents struct {
	InvitesDisabledUntil *string `json:"invites_disabled_until"`
	DMsDisabledUntil     *string `json:"dms_disabled_until"`
	DMSpamDetectedAt     *string `json:"dm_spam_detected_at"`
	RaidDetectedAt       *string `json:"raid_detected_at"`
}

type guildAssetID struct {
	ID string `json:"id"`
}

type managedServerResourceModel struct {
	HomeHeaderDataURI                      types.String `tfsdk:"home_header_data_uri"`
	Community                              types.Bool   `tfsdk:"community"`
	Discoverable                           types.Bool   `tfsdk:"discoverable"`
	InvitesDisabled                        types.Bool   `tfsdk:"invites_disabled"`
	RaidAlertsDisabled                     types.Bool   `tfsdk:"raid_alerts_disabled"`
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
	ServerID                               types.String `tfsdk:"server_id"`
	ID                                     types.String `tfsdk:"id"`
	Name                                   types.String `tfsdk:"name"`
	Description                            types.String `tfsdk:"description"`
	Region                                 types.String `tfsdk:"region"`
	OwnerID                                types.String `tfsdk:"owner_id"`
	AfkChannelID                           types.String `tfsdk:"afk_channel_id"`
	AfkTimeout                             types.Int64  `tfsdk:"afk_timeout"`
	DefaultMessageNotifications            types.Int64  `tfsdk:"default_message_notifications"`
	ExplicitContentFilter                  types.Int64  `tfsdk:"explicit_content_filter"`
	VerificationLevel                      types.Int64  `tfsdk:"verification_level"`
	IconDataURI                            types.String `tfsdk:"icon_data_uri"`
	IconHash                               types.String `tfsdk:"icon_hash"`
	SplashDataURI                          types.String `tfsdk:"splash_data_uri"`
	SplashHash                             types.String `tfsdk:"splash_hash"`
	BannerDataURI                          types.String `tfsdk:"banner_data_uri"`
	BannerHash                             types.String `tfsdk:"banner_hash"`
	DiscoverySplashDataURI                 types.String `tfsdk:"discovery_splash_data_uri"`
	DiscoverySplashHash                    types.String `tfsdk:"discovery_splash_hash"`
	SystemChannelID                        types.String `tfsdk:"system_channel_id"`
	RulesChannelID                         types.String `tfsdk:"rules_channel_id"`
	PublicUpdatesChannelID                 types.String `tfsdk:"public_updates_channel_id"`
	SafetyAlertsChannelID                  types.String `tfsdk:"safety_alerts_channel_id"`
	SystemChannelFlags                     types.Int64  `tfsdk:"system_channel_flags"`
	PreferredLocale                        types.String `tfsdk:"preferred_locale"`
	PremiumProgressBarEnabled              types.Bool   `tfsdk:"premium_progress_bar_enabled"`
	Features                               types.Set    `tfsdk:"features"`
	VanityURLCode                          types.String `tfsdk:"vanity_url_code"`
}

func (r *managedServerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_managed_server"
}

func (r *managedServerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	optComputedStr := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: desc,
			Optional:            true,
			Computed:            true,
		}
	}
	optComputedInt := func(desc string, vs ...validator.Int64) schema.Int64Attribute {
		return schema.Int64Attribute{
			MarkdownDescription: desc,
			Optional:            true,
			Computed:            true,
			PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			Validators:          vs,
		}
	}

	region := optComputedStr("Legacy voice region ID. Use `rtc_region` on voice and stage channels.")
	region.DeprecationMessage = "Discord deprecated the guild-wide region. Set rtc_region on each voice or stage channel instead."
	owner := optComputedStr("Current owner ID. A configured value only checks that the owner matches. Bots cannot transfer ownership.")
	owner.DeprecationMessage = "Remove owner_id from configuration. To reference the owner, use data.discord_server.<name>.owner_id."
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the settings of an **existing** Discord guild (server). A bot cannot create or " +
			"delete a guild, so this resource adopts a live guild: import it first, then manage its settings. " +
			"Destroying the resource only removes it from state — the guild is left intact. Use `prevent_destroy`.",
		Attributes: map[string]schema.Attribute{
			"server_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the guild to manage.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Guild ID (equal to `server_id`).",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name":                          optComputedStr("Guild name."),
			"description":                   optComputedStr("Guild description (Community guilds)."),
			"region":                        region,
			"owner_id":                      owner,
			"afk_channel_id":                optComputedStr("Snowflake ID of the AFK voice channel."),
			"afk_timeout":                   optComputedInt("AFK timeout in seconds (60, 300, 900, 1800 or 3600).", int64OneOf(60, 300, 900, 1800, 3600)),
			"default_message_notifications": optComputedInt("Default message notification level (`0` = all messages, `1` = only mentions).", int64OneOf(0, 1)),
			"explicit_content_filter":       optComputedInt("Explicit content filter level (`0` disabled, `1` members without roles, `2` all members).", int64OneOf(0, 1, 2)),
			"verification_level":            optComputedInt("Verification level (`0` none … `4` highest).", int64OneOf(0, 1, 2, 3, 4)),
			"icon_data_uri": schema.StringAttribute{
				MarkdownDescription: "Guild icon as a base64 data URI (e.g. from `discord_local_image`). Write-only input; Discord stores it and returns a hash in `icon_hash`. Not refreshed from the API, so it never drifts.",
				Optional:            true,
			},
			"icon_hash": schema.StringAttribute{MarkdownDescription: "Current guild icon hash.", Computed: true},
			"splash_data_uri": schema.StringAttribute{
				MarkdownDescription: "Invite splash image as a base64 data URI. Write-only input; see `icon_data_uri`.",
				Optional:            true,
			},
			"splash_hash": schema.StringAttribute{MarkdownDescription: "Current invite splash hash.", Computed: true},
			"banner_data_uri": schema.StringAttribute{
				MarkdownDescription: "Guild banner image as a base64 data URI (e.g. from `discord_local_file`). Write-only; see `icon_data_uri`.",
				Optional:            true,
			},
			"banner_hash": schema.StringAttribute{MarkdownDescription: "Current guild banner hash.", Computed: true},
			"discovery_splash_data_uri": schema.StringAttribute{
				MarkdownDescription: "Discovery splash image as a base64 data URI (Discoverable guilds). Write-only; see `icon_data_uri`.",
				Optional:            true,
			},
			"discovery_splash_hash":                        schema.StringAttribute{MarkdownDescription: "Current discovery splash hash.", Computed: true},
			"system_channel_id":                            optComputedStr("Snowflake ID of the system message channel."),
			"rules_channel_id":                             optComputedStr("Snowflake ID of the rules channel (Community guilds)."),
			"public_updates_channel_id":                    optComputedStr("Snowflake ID of the public updates channel (Community guilds)."),
			"safety_alerts_channel_id":                     optComputedStr("Snowflake ID of the safety alerts channel (Community guilds)."),
			"system_channel_flags":                         optComputedInt("System channel flags bitfield (e.g. suppress join / boost notifications)."),
			"preferred_locale":                             optComputedStr("Preferred locale of a Community guild (e.g. `en-US`)."),
			"premium_progress_bar_enabled":                 schema.BoolAttribute{MarkdownDescription: "Whether the boost progress bar is shown.", Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}},
			"home_header_data_uri":                         schema.StringAttribute{Optional: true, MarkdownDescription: "Guild home header image as a base64 data URI. Write-only input from Discord's v10 OpenAPI schema. An empty string clears the image."},
			"community":                                    schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Enable Community features. Changing this requires `ADMINISTRATOR`. Configure the rules and public updates channels as appropriate. Omit to leave unmanaged."},
			"discoverable":                                 schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "List the guild publicly. Changing this requires `ADMINISTRATOR` and the discovery requirements must be met. Omit to leave unmanaged."},
			"invites_disabled":                             schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Pause access through invitations. Requires `MANAGE_GUILD`. Omit to leave unmanaged."},
			"raid_alerts_disabled":                         schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Disable join raid alerts in the safety alerts channel. Requires `MANAGE_GUILD`. Omit to leave unmanaged."},
			"application_id":                               schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the application that created the guild, if any."},
			"mfa_level":                                    schema.Int64Attribute{Computed: true, MarkdownDescription: "MFA requirement for moderation actions."},
			"nsfw_level":                                   schema.Int64Attribute{Computed: true, MarkdownDescription: "Guild age-restriction level."},
			"premium_tier":                                 schema.Int64Attribute{Computed: true, MarkdownDescription: "Server Boost tier."},
			"premium_subscription_count":                   schema.Int64Attribute{Computed: true, MarkdownDescription: "Current number of boosts."},
			"max_presences":                                schema.Int64Attribute{Computed: true, MarkdownDescription: "Maximum number of presences, when available."},
			"max_members":                                  schema.Int64Attribute{Computed: true, MarkdownDescription: "Maximum number of guild members."},
			"max_video_channel_users":                      schema.Int64Attribute{Computed: true, MarkdownDescription: "Maximum participants in video channels."},
			"max_stage_video_channel_users":                schema.Int64Attribute{Computed: true, MarkdownDescription: "Maximum video participants in stage channels."},
			"widget_enabled":                               schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the guild widget is enabled."},
			"widget_channel_id":                            schema.StringAttribute{Computed: true, MarkdownDescription: "Channel selected for widget invites."},
			"home_header_hash":                             schema.StringAttribute{Computed: true, MarkdownDescription: "Guild home header image hash."},
			"premium_progress_bar_enabled_user_updated_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When a user last updated the boost progress bar setting."},
			"features": schema.SetAttribute{
				MarkdownDescription: "All enabled features. Configure individual switches to manage only those flags and preserve every other feature.",
				ElementType:         types.StringType,
				Computed:            true,
			},
			"vanity_url_code": schema.StringAttribute{
				MarkdownDescription: "Read-only vanity invite code when available. Use `discord_guild_vanity_url` for its usage count.",
				Computed:            true,
			},
		},
	}
}

func (r *managedServerResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	r.client = c
}

// buildBody collects the settable guild fields that are set in the plan.
func (r *managedServerResource) buildBody(m *managedServerResourceModel) map[string]any {
	body := map[string]any{}
	if v := m.Name; !v.IsNull() && !v.IsUnknown() {
		body["name"] = v.ValueString()
	}
	if v := m.Description; !v.IsNull() && !v.IsUnknown() {
		body["description"] = nullableText(v)
	}
	if v := m.Region; !v.IsNull() && !v.IsUnknown() {
		body["region"] = v.ValueString()
	}
	if v := m.AfkChannelID; !v.IsNull() && !v.IsUnknown() {
		body["afk_channel_id"] = nullableText(v)
	}
	if v := m.AfkTimeout; !v.IsNull() && !v.IsUnknown() {
		body["afk_timeout"] = v.ValueInt64()
	}
	if v := m.DefaultMessageNotifications; !v.IsNull() && !v.IsUnknown() {
		body["default_message_notifications"] = v.ValueInt64()
	}
	if v := m.ExplicitContentFilter; !v.IsNull() && !v.IsUnknown() {
		body["explicit_content_filter"] = v.ValueInt64()
	}
	if v := m.VerificationLevel; !v.IsNull() && !v.IsUnknown() {
		body["verification_level"] = v.ValueInt64()
	}
	if known(m.HomeHeaderDataURI) {
		body["home_header"] = nullableText(m.HomeHeaderDataURI)
	}
	if v := m.IconDataURI; !v.IsNull() && !v.IsUnknown() {
		body["icon"] = nullableText(v)
	}
	if v := m.SplashDataURI; !v.IsNull() && !v.IsUnknown() {
		body["splash"] = nullableText(v)
	}
	if v := m.BannerDataURI; !v.IsNull() && !v.IsUnknown() {
		body["banner"] = nullableText(v)
	}
	if v := m.DiscoverySplashDataURI; !v.IsNull() && !v.IsUnknown() {
		body["discovery_splash"] = nullableText(v)
	}
	if v := m.SystemChannelID; !v.IsNull() && !v.IsUnknown() {
		body["system_channel_id"] = nullableText(v)
	}
	if v := m.RulesChannelID; !v.IsNull() && !v.IsUnknown() {
		body["rules_channel_id"] = nullableText(v)
	}
	if v := m.PublicUpdatesChannelID; !v.IsNull() && !v.IsUnknown() {
		body["public_updates_channel_id"] = nullableText(v)
	}
	if v := m.SafetyAlertsChannelID; !v.IsNull() && !v.IsUnknown() {
		body["safety_alerts_channel_id"] = nullableText(v)
	}
	if v := m.SystemChannelFlags; !v.IsNull() && !v.IsUnknown() {
		body["system_channel_flags"] = v.ValueInt64()
	}
	if v := m.PreferredLocale; !v.IsNull() && !v.IsUnknown() {
		body["preferred_locale"] = v.ValueString()
	}
	if v := m.PremiumProgressBarEnabled; !v.IsNull() && !v.IsUnknown() {
		body["premium_progress_bar_enabled"] = v.ValueBool()
	}
	return body
}

// Adoption has no prior Terraform state. Only the settings supplied for
// adoption may be written to the existing guild.
func (r *managedServerResource) apply(ctx context.Context, plan *managedServerResourceModel) error {
	return r.patch(ctx, plan, nil)
}

// Compare the same scalar wire values used by buildBody, including JSON null
// for explicit clears. Image bytes only exist in state, so guard a new upload
// or clear with the hash observed when planning.
func (r *managedServerResource) filterPatch(body map[string]any, prior, live *managedServerResourceModel) error {
	before, current := r.buildBody(prior), r.buildBody(live)
	images := map[string][2]types.String{
		"icon":             {prior.IconHash, live.IconHash},
		"splash":           {prior.SplashHash, live.SplashHash},
		"banner":           {prior.BannerHash, live.BannerHash},
		"discovery_splash": {prior.DiscoverySplashHash, live.DiscoverySplashHash},
		"home_header":      {prior.HomeHeaderHash, live.HomeHeaderHash},
	}
	for key, want := range body {
		if hashes, image := images[key]; image {
			if old, set := before[key]; (set && want == old) || (want == nil && hashes[1].IsNull()) {
				delete(body, key)
			} else if !hashes[0].Equal(hashes[1]) {
				return fmt.Errorf("guild %s changed since planning. Review the image and plan again", key)
			}
		} else if want == current[key] {
			delete(body, key)
		} else if current[key] != before[key] {
			return fmt.Errorf("guild %s changed since planning. Review the guild and plan again", key)
		}
	}
	return nil
}

// Discord accepts a full features array. Merge planned switch changes into
// a fresh snapshot, preserving all other flags including unknown ones.
func (r *managedServerResource) patch(ctx context.Context, plan, prior *managedServerResourceModel) error {
	route := "/guilds/" + plan.ServerID.ValueString()
	body := r.buildBody(plan)
	var before managedServerResourceModel
	if prior != nil {
		before = *prior
	}
	switches := []struct {
		name          string
		value, before types.Bool
	}{
		{"COMMUNITY", plan.Community, before.Community},
		{"DISCOVERABLE", plan.Discoverable, before.Discoverable},
		{"INVITES_DISABLED", plan.InvitesDisabled, before.InvitesDisabled},
		{"RAID_ALERTS_DISABLED", plan.RaidAlertsDisabled, before.RaidAlertsDisabled},
	}
	needsFeatures := false
	for _, feature := range switches {
		needsFeatures = needsFeatures || known(feature.value)
	}
	if prior != nil || needsFeatures || known(plan.OwnerID) {
		// Both levels are required, non-negative fields. A missing or
		// null value must not look like an intentional downgrade to zero.
		current := guildAttributes{VerificationLevel: -1, ExplicitContentFilter: -1}
		if err := r.getGuild(ctx, plan.ServerID.ValueString(), &current); err != nil {
			return err
		}
		if known(plan.OwnerID) && current.OwnerID != plan.OwnerID.ValueString() {
			return fmt.Errorf("owner_id differs from the current guild owner. Bots cannot transfer guild ownership. Remove owner_id from configuration")
		}
		if needsFeatures && current.Features == nil {
			return fmt.Errorf("response omitted the guild features. Refusing to replace an unknown feature list")
		}
		if prior != nil {
			if known(plan.VerificationLevel) && current.VerificationLevel < 0 ||
				known(plan.ExplicitContentFilter) && current.ExplicitContentFilter < 0 {
				return fmt.Errorf("response omitted the guild verification level or explicit content filter")
			}
			live := *prior
			if err := live.refresh(ctx, &current); err != nil {
				return err
			}
			if err := r.filterPatch(body, prior, &live); err != nil {
				return err
			}
		}
		features := slices.Clone(current.Features)
		for _, feature := range switches {
			if !known(feature.value) {
				continue
			}
			enabled := feature.value.ValueBool()
			active := slices.Contains(features, feature.name)
			if enabled == active {
				continue
			}
			if prior != nil && !feature.before.Equal(types.BoolValue(active)) {
				return fmt.Errorf("guild feature %s changed since planning. Review the guild and plan again", feature.name)
			}
			if enabled {
				features = append(features, feature.name)
			} else {
				features = slices.DeleteFunc(features, func(flag string) bool { return flag == feature.name })
			}
		}
		if !slices.Equal(current.Features, features) {
			body["features"] = features
		}
	}
	if len(body) == 0 {
		return nil
	}
	return r.client.Write(ctx, "PATCH", route, body, nil)
}

func (r *managedServerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan managedServerResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Adopt the live guild: apply the configured settings (never POST a new guild).
	if err := r.apply(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to adopt Discord guild", err.Error())
		return
	}
	plan.ID = plan.ServerID

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read guild after adopt", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *managedServerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state managedServerResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord guild", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *managedServerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior managedServerResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !known(plan.ServerID) || !plan.ServerID.Equal(prior.ServerID) || !plan.ID.Equal(prior.ID) || !plan.ID.Equal(plan.ServerID) {
		resp.Diagnostics.AddError("Unexpected guild identity", "The planned guild differs from the one in state. Plan again.")
		return
	}

	if err := r.patch(ctx, &plan, &prior); err != nil {
		resp.Diagnostics.AddError("Unable to update Discord guild", err.Error())
		return
	}
	plan.ID = plan.ServerID

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read guild after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete is a no-op: a bot must not delete the guild it manages. Removing the
// resource only drops it from state; the guild is left untouched.
func (r *managedServerResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState adopts a live guild by its snowflake id.
func (r *managedServerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

func (r *managedServerResource) getGuild(ctx context.Context, id string, a *guildAttributes) error {
	if err := r.client.Get(ctx, "/guilds/"+id, a); err != nil {
		return err
	}
	if a.ID != id {
		return fmt.Errorf("expected guild %q, got %q", id, a.ID)
	}
	return nil
}

// readInto GETs the guild and fills the computed fields. The *_data_uri inputs
// are deliberately not refreshed (Discord only returns hashes), so they never
// drift.
func (r *managedServerResource) readInto(ctx context.Context, m *managedServerResourceModel) error {
	var a guildAttributes
	if err := r.getGuild(ctx, m.ServerID.ValueString(), &a); err != nil {
		return err
	}
	return m.refresh(ctx, &a)
}

func (m *managedServerResourceModel) refresh(ctx context.Context, a *guildAttributes) error {
	m.ID = m.ServerID
	m.Name = types.StringValue(a.Name)
	m.Description = keepClearedText(m.Description, a.Description)
	m.Region = types.StringPointerValue(a.Region)
	m.OwnerID = types.StringValue(a.OwnerID)
	m.AfkChannelID = keepClearedText(m.AfkChannelID, a.AfkChannelID)
	m.AfkTimeout = types.Int64Value(a.AfkTimeout)
	m.DefaultMessageNotifications = types.Int64Value(a.DefaultMessageNotifications)
	m.ExplicitContentFilter = types.Int64Value(a.ExplicitContentFilter)
	m.VerificationLevel = types.Int64Value(a.VerificationLevel)
	m.IconHash = types.StringPointerValue(a.Icon)
	m.SplashHash = types.StringPointerValue(a.Splash)
	m.BannerHash = types.StringPointerValue(a.Banner)
	m.DiscoverySplashHash = types.StringPointerValue(a.DiscoverySplash)
	m.SystemChannelID = keepClearedText(m.SystemChannelID, a.SystemChannelID)
	m.RulesChannelID = keepClearedText(m.RulesChannelID, a.RulesChannelID)
	m.PublicUpdatesChannelID = keepClearedText(m.PublicUpdatesChannelID, a.PublicUpdatesChannelID)
	m.SafetyAlertsChannelID = keepClearedText(m.SafetyAlertsChannelID, a.SafetyAlertsChannelID)
	m.SystemChannelFlags = types.Int64Value(a.SystemChannelFlags)
	m.PreferredLocale = types.StringValue(a.PreferredLocale)
	m.PremiumProgressBarEnabled = types.BoolValue(a.PremiumProgressBarEnabled)
	features, hasErr := setOfStrings(ctx, a.Features)
	if hasErr {
		return fmt.Errorf("building features state")
	}
	m.Community = types.BoolValue(slices.Contains(a.Features, "COMMUNITY"))
	m.Discoverable = types.BoolValue(slices.Contains(a.Features, "DISCOVERABLE"))
	m.InvitesDisabled = types.BoolValue(slices.Contains(a.Features, "INVITES_DISABLED"))
	m.RaidAlertsDisabled = types.BoolValue(slices.Contains(a.Features, "RAID_ALERTS_DISABLED"))
	m.ApplicationID = types.StringPointerValue(a.ApplicationID)
	m.MFALevel = types.Int64PointerValue(a.MFALevel)
	m.NSFWLevel = types.Int64PointerValue(a.NSFWLevel)
	m.PremiumTier = types.Int64PointerValue(a.PremiumTier)
	m.PremiumSubscriptionCount = types.Int64PointerValue(a.PremiumSubscriptionCount)
	m.MaxPresences = types.Int64PointerValue(a.MaxPresences)
	m.MaxMembers = types.Int64PointerValue(a.MaxMembers)
	m.MaxVideoChannelUsers = types.Int64PointerValue(a.MaxVideoChannelUsers)
	m.MaxStageVideoChannelUsers = types.Int64PointerValue(a.MaxStageVideoChannelUsers)
	m.WidgetEnabled = types.BoolPointerValue(a.WidgetEnabled)
	m.WidgetChannelID = types.StringPointerValue(a.WidgetChannelID)
	m.HomeHeaderHash = types.StringPointerValue(a.HomeHeader)
	m.PremiumProgressBarEnabledUserUpdatedAt = types.StringPointerValue(a.PremiumProgressBarEnabledUserUpdatedAt)
	m.Features = features
	m.VanityURLCode = types.StringPointerValue(a.VanityURLCode)
	return nil
}

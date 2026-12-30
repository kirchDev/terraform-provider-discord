package provider

import (
	"context"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.ResourceWithConfigure      = (*applicationResource)(nil)
	_ resource.ResourceWithImportState    = (*applicationResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*applicationResource)(nil)
	_ resource.ResourceWithValidateConfig = (*applicationResource)(nil)
)

// NewApplicationResource manages the application associated with the bot token.
func NewApplicationResource() resource.Resource { return &applicationResource{} }

type applicationResource struct{ applicationSelfResource }

type applicationResourceModel struct {
	applicationDataSourceModel
	IconDataURI       types.String `tfsdk:"icon_data_uri"`
	CoverImageDataURI types.String `tfsdk:"cover_image_data_uri"`
}

func (r *applicationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application"
}

// The data source and the resource expose the same live values. Only the
// documented Edit Current Application fields are configurable.
func applicationSettings(managed bool) map[string]schema.Attribute {
	str := func(description string) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: description, Optional: managed, Computed: true}
	}
	boolean := func(description string) schema.BoolAttribute {
		return schema.BoolAttribute{MarkdownDescription: description, Optional: managed, Computed: true}
	}
	set := func(description string) schema.SetAttribute {
		return schema.SetAttribute{MarkdownDescription: description, ElementType: types.StringType, Optional: managed, Computed: true}
	}
	status := schema.Int64Attribute{
		MarkdownDescription: "Webhook event delivery status. Discord accepts `1` (disabled) or `2` (enabled) and may report `3` (disabled by Discord).",
		Optional:            managed,
		Computed:            true,
	}
	if managed {
		status.Validators = []validator.Int64{int64OneOf(1, 2)}
	}
	return map[string]schema.Attribute{
		"description":                       str("Application description (up to 400 characters)."),
		"custom_install_url":                str("Custom installation URL used by the Add App button."),
		"role_connections_verification_url": str("Verification URL used by linked roles."),
		"interactions_endpoint_url":         str("HTTP endpoint for interactions. Discord must be able to verify the URL before accepting it."),
		"event_webhooks_url":                str("Endpoint for [webhook events](https://docs.discord.com/developers/events/webhook-events). Discord validates the endpoint."),
		"event_webhooks_status":             status,
		"event_webhooks_types":              set("Subscribed webhook event names, for example `APPLICATION_AUTHORIZED` and `APPLICATION_DEAUTHORIZED`."),
		"tags":                              set("Up to five application tags of up to 20 characters each."),
		"gateway_presence_limited":          boolean("Whether the limited presence intent (bit 13) is enabled."),
		"gateway_guild_members_limited":     boolean("Whether the limited guild members intent (bit 15) is enabled."),
		"gateway_message_content_limited":   boolean("Whether the limited message content intent (bit 19) is enabled."),
		"install_params":                    applicationInstallAttribute(managed),
		"integration_types_config":          applicationIntegrationAttribute(managed),
	}
}

func (r *applicationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := applicationSettings(true)
	for name, a := range applicationReadOnlyAttributes() {
		attrs[name] = a
	}
	attrs["id"] = schema.StringAttribute{MarkdownDescription: "Snowflake ID of the current application.", Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
	attrs["icon_data_uri"] = schema.StringAttribute{MarkdownDescription: "Application icon as a base64 data URI from `discord_local_image`. Only the hash is refreshed.", Optional: true}
	attrs["cover_image_data_uri"] = schema.StringAttribute{MarkdownDescription: "Rich presence invite cover as a base64 image data URI. Only the hash is refreshed.", Optional: true}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the existing [Discord application](https://docs.discord.com/developers/resources/application#edit-current-application) selected by the provider's bot token. Use one resource per application and import by application ID. Destroy leaves the application intact.\n\nOnly configured settings are managed. Use an empty string to clear a URL or image and an empty set to clear tags or event types. Discord allows changes to the three limited intent flags only. The full `flags_new` value is read-only.",
		Attributes:          attrs,
	}
}

func (r *applicationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data applicationResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkProfileImage(&resp.Diagnostics, "icon_data_uri", data.IconDataURI)
	checkProfileImage(&resp.Diagnostics, "cover_image_data_uri", data.CoverImageDataURI)
	for _, event := range data.EventWebhooksTypes.Elements() {
		if !event.IsUnknown() && event.(types.String).ValueString() == "" {
			resp.Diagnostics.AddAttributeError(path.Root("event_webhooks_types"), "Invalid webhook event", "Specify a non-empty Discord webhook event name.")
		}
	}
	checkStringLength(&resp.Diagnostics, path.Root("description"), data.Description, 0, 400)
	if len(data.Tags.Elements()) > 5 {
		resp.Diagnostics.AddAttributeError(path.Root("tags"), "Too many application tags", "Discord allows at most five application tags.")
	}
	for _, tag := range data.Tags.Elements() {
		if tag.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("tags"), "Invalid application tag", "A tag must be a non-empty string.")
		}
		checkStringLength(&resp.Diagnostics, path.Root("tags"), tag.(types.String), 1, 20)
	}
	for key, value := range map[string]types.String{
		"custom_install_url":                data.CustomInstallURL,
		"role_connections_verification_url": data.RoleConnectionsVerificationURL,
		"interactions_endpoint_url":         data.InteractionsEndpointURL,
		"event_webhooks_url":                data.EventWebhooksURL,
	} {
		if value.ValueString() == "" {
			continue
		}
		checkStringLength(&resp.Diagnostics, path.Root(key), value, 1, 2048)
		u, err := url.Parse(value.ValueString())
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			resp.Diagnostics.AddAttributeError(path.Root(key), "Invalid application URL", "Provide an absolute HTTP or HTTPS URL, or use an empty string to clear it.")
		}
	}
	if known(data.InstallParams) {
		applicationInstallBody(ctx, path.Root("install_params"), data.InstallParams, false, &resp.Diagnostics)
	}
	if known(data.IntegrationTypesConfig) {
		applicationIntegrationBody(ctx, data.IntegrationTypesConfig, false, &resp.Diagnostics)
	}
}

func (r *applicationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data applicationResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	r.apply(ctx, data, applicationResourceModel{}, &resp.State, &resp.Diagnostics)
}

// For MapNestedAttribute, OpenTofu can propose a null map or nested object
// even when it is Optional+Computed and the previous read returned defaults.
// The framework then marks every unconfigured computed field unknown.
// Restore the prior plan only if these defaults are the sole difference.
func (r *applicationResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.Plan.Raw.Equal(req.State.Raw) {
		return
	}
	var config, plan, state types.Object
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	configured, previous := config.Attributes(), state.Attributes()
	const key = "integration_types_config"
	requested, current := configured[key].(types.Map), previous[key].(types.Map)
	if !requested.IsNull() && !applicationIntegrationMatches(requested, current, false) {
		return
	}
	for name, next := range plan.Attributes() {
		if name == key || next.IsUnknown() && configured[name].IsNull() {
			continue
		}
		if !next.Equal(previous[name]) {
			return
		}
	}
	resp.Plan.Raw = req.State.Raw.Copy()
}

func (r *applicationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior applicationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !validSnowflake(prior.ID.ValueString()) || known(plan.ID) && !plan.ID.Equal(prior.ID) {
		resp.Diagnostics.AddError("Unexpected Discord application", "The plan and state must identify the same application.")
		return
	}
	r.apply(ctx, plan, prior, &resp.State, &resp.Diagnostics)
}

func (m applicationResourceModel) patch(ctx context.Context, prior applicationResourceModel, live applicationWire, diags *diag.Diagnostics) map[string]any {
	body := map[string]any{}
	// The final plan includes ignored paths. A saved plan can also be stale:
	// skip values already applied and reject conflicting edits before PATCH.
	current := prior
	updating := known(prior.ID)
	if updating {
		current.refresh(ctx, live, diags)
	}
	changed := func(key string, want, old, actual attr.Value) bool {
		if !known(want) || want.Equal(actual) {
			return false
		}
		if updating && !old.Equal(actual) {
			diags.AddError("Discord application changed since planning", "Refresh and review "+key+" before applying a new plan. No update was sent.")
			return false
		}
		return true
	}
	// Follow Edit Current Application and Install Params in the public API
	// reference. The preview form instead models a localized description
	// object and numeric permissions. Keep permission strings lossless.
	if changed("description", m.Description, prior.Description, current.Description) {
		body["description"] = m.Description.ValueString()
	}
	for _, field := range []struct {
		key               string
		want, old, actual types.String
	}{
		{"custom_install_url", m.CustomInstallURL, prior.CustomInstallURL, current.CustomInstallURL},
		{"role_connections_verification_url", m.RoleConnectionsVerificationURL, prior.RoleConnectionsVerificationURL, current.RoleConnectionsVerificationURL},
		{"interactions_endpoint_url", m.InteractionsEndpointURL, prior.InteractionsEndpointURL, current.InteractionsEndpointURL},
		{"event_webhooks_url", m.EventWebhooksURL, prior.EventWebhooksURL, current.EventWebhooksURL},
	} {
		if updating && field.actual.IsNull() && field.want.ValueString() == "" {
			continue // Discord reports a cleared URL as null.
		}
		if changed(field.key, field.want, field.old, field.actual) {
			body[field.key] = nullableText(field.want)
		}
	}
	applicationPatchString(body, "icon", m.IconDataURI, prior.IconDataURI)
	applicationPatchString(body, "cover_image", m.CoverImageDataURI, prior.CoverImageDataURI)
	if changed("event_webhooks_status", m.EventWebhooksStatus, prior.EventWebhooksStatus, current.EventWebhooksStatus) {
		body["event_webhooks_status"] = m.EventWebhooksStatus.ValueInt64()
	}
	for _, setting := range []struct {
		name               string
		value, old, actual types.Set
	}{
		{"tags", m.Tags, prior.Tags, current.Tags},
		{"event_webhooks_types", m.EventWebhooksTypes, prior.EventWebhooksTypes, current.EventWebhooksTypes},
	} {
		if changed(setting.name, setting.value, setting.old, setting.actual) {
			values := []string{}
			diags.Append(setting.value.ElementsAs(ctx, &values, false)...)
			body[setting.name] = values
		}
	}
	if changed("install_params", m.InstallParams, prior.InstallParams, current.InstallParams) {
		body["install_params"] = applicationInstallBody(ctx, path.Root("install_params"), m.InstallParams, true, diags)
	}
	if known(m.IntegrationTypesConfig) {
		if !updating {
			current.IntegrationTypesConfig = applicationIntegrationMap(ctx, live.IntegrationTypesConfig, diags)
		}
		if !applicationIntegrationMatches(m.IntegrationTypesConfig, current.IntegrationTypesConfig, true) &&
			changed("integration_types_config", m.IntegrationTypesConfig, prior.IntegrationTypesConfig, current.IntegrationTypesConfig) {
			body["integration_types_config"] = applicationIntegrationPatch(ctx, m.IntegrationTypesConfig, live.IntegrationTypesConfig, diags)
		}
	}
	// Only limited intent flags are writable. Preserve every unconfigured
	// limited bit from the fresh GET and never echo immutable or flags_new bits.
	const mutable = applicationPresenceLimited | applicationGuildMembersLimited | applicationMessageContentLimited
	if known(m.GatewayPresenceLimited) || known(m.GatewayGuildMembersLimited) || known(m.GatewayMessageContentLimited) {
		if live.Flags == nil {
			diags.AddError("Missing Discord application flags", "Cannot update limited intents without the application's current flags.")
			return body
		}
		flags := *live.Flags & mutable
		for _, intent := range []struct {
			bit               int64
			want, old, actual types.Bool
		}{
			{applicationPresenceLimited, m.GatewayPresenceLimited, prior.GatewayPresenceLimited, current.GatewayPresenceLimited},
			{applicationGuildMembersLimited, m.GatewayGuildMembersLimited, prior.GatewayGuildMembersLimited, current.GatewayGuildMembersLimited},
			{applicationMessageContentLimited, m.GatewayMessageContentLimited, prior.GatewayMessageContentLimited, current.GatewayMessageContentLimited},
		} {
			if !changed("limited intents", intent.want, intent.old, intent.actual) {
				continue
			}
			if intent.want.ValueBool() {
				flags |= intent.bit
			} else {
				flags &^= intent.bit
			}
		}
		if flags != *live.Flags&mutable {
			body["flags"] = flags
		}
	}
	return body
}

func (r *applicationResource) apply(ctx context.Context, data, prior applicationResourceModel, state *tfsdk.State, diags *diag.Diagnostics) {
	if diags.HasError() {
		return
	}
	var app applicationWire
	if err := r.client.Get(ctx, "/applications/@me", &app); err != nil {
		diags.AddError("Unable to read Discord application", err.Error())
		return
	}
	if err := checkApplicationIdentity("application", prior.ID, app.ID); err != nil {
		diags.AddError("Unexpected Discord application", err.Error())
		return
	}
	body := data.patch(ctx, prior, app, diags)
	if diags.HasError() {
		return
	}
	if len(body) > 0 {
		var updated applicationWire
		if err := r.client.Write(ctx, "PATCH", "/applications/@me", body, &updated); err != nil {
			diags.AddError("Unable to update Discord application", err.Error())
			return
		}
		if err := checkApplicationIdentity("application", types.StringValue(app.ID), updated.ID); err != nil {
			diags.AddError("Unexpected Discord application", err.Error())
			return
		}
		app = updated
	}
	// Discord does not specify whether a subset replaces or merges with
	// existing contexts. Verify the persisted map, even if PATCH echoed it.
	contexts, changed := body["integration_types_config"].(map[string]applicationIntegrationWire)
	verify := changed && known(prior.ID)
	if verify {
		var confirmed applicationWire
		if err := r.client.Get(ctx, "/applications/@me", &confirmed); err != nil || confirmed.ID != app.ID {
			diags.AddError("Unable to verify installation contexts", "The update may have succeeded. Refresh and verify the application and its installation settings before retrying.")
			return
		}
		app = confirmed
	}
	data.refresh(ctx, app, diags)
	if !diags.HasError() {
		diags.Append(state.Set(ctx, &data)...)
	}
	if verify && !applicationIntegrationMatches(applicationIntegrationMap(ctx, contexts, diags), data.IntegrationTypesConfig, false) {
		diags.AddError("Installation contexts not confirmed", "Discord reported different installation contexts or OAuth2 settings after the update. Refresh and review the current settings before retrying.")
	}
}

func (r *applicationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data applicationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var app applicationWire
	if err := r.client.Get(ctx, "/applications/@me", &app); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord application", err.Error())
		return
	}
	if err := checkApplicationIdentity("application", data.ID, app.ID); err != nil {
		resp.Diagnostics.AddError("Unexpected Discord application", err.Error())
		return
	}
	data.refresh(ctx, app, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// --- Application (slash) command, global or guild-scoped. Command options are
// recursive, so they are passed through as raw JSON in `options_json`
// (write-only; not refreshed). A null guild_id registers the command globally. ---

var (
	_ resource.Resource                   = (*applicationCommandResource)(nil)
	_ resource.ResourceWithConfigure      = (*applicationCommandResource)(nil)
	_ resource.ResourceWithImportState    = (*applicationCommandResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*applicationCommandResource)(nil)
	_ resource.ResourceWithValidateConfig = (*applicationCommandResource)(nil)
)

// NewApplicationCommandResource returns a new discord_application_command resource.
func NewApplicationCommandResource() resource.Resource {
	return &applicationCommandResource{}
}

type applicationCommandResource struct {
	client *client.Client
}

type applicationCommandWire struct {
	Version                  string            `json:"version"`
	Handler                  *int64            `json:"handler"`
	Options                  json.RawMessage   `json:"options"`
	NameLocalizations        map[string]string `json:"name_localizations"`
	DescriptionLocalizations map[string]string `json:"description_localizations"`
	ID                       string            `json:"id"`
	Name                     string            `json:"name"`
	Description              string            `json:"description"`
	Type                     int64             `json:"type"`
	DefaultMemberPermissions *string           `json:"default_member_permissions"`
	DMPermission             *bool             `json:"dm_permission"`
	NSFW                     bool              `json:"nsfw"`
	Contexts                 []int64           `json:"contexts"`
	IntegrationTypes         []int64           `json:"integration_types"`
}

type applicationCommandResourceModel struct {
	ApplicationID types.String `tfsdk:"application_id"`
	GuildID       types.String `tfsdk:"guild_id"`
	ID            types.String `tfsdk:"id"`
	applicationCommandFields
}

type applicationCommandFields struct {
	Version                  types.String `tfsdk:"version"`
	Handler                  types.Int64  `tfsdk:"handler"`
	Name                     types.String `tfsdk:"name"`
	Description              types.String `tfsdk:"description"`
	Type                     types.Int64  `tfsdk:"type"`
	OptionsJSON              types.String `tfsdk:"options_json"`
	DefaultMemberPermissions types.String `tfsdk:"default_member_permissions"`
	DMPermission             types.Bool   `tfsdk:"dm_permission"`
	NSFW                     types.Bool   `tfsdk:"nsfw"`
	NameLocalizations        types.Map    `tfsdk:"name_localizations"`
	DescriptionLocalizations types.Map    `tfsdk:"description_localizations"`
	Contexts                 types.Set    `tfsdk:"contexts"`
	IntegrationTypes         types.Set    `tfsdk:"integration_types"`
}

func (r *applicationCommandResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_command"
}

// Keep the spelling Terraform planned. Null and "" both address the same
// global command and changing between them must never delete that command.
func applicationCommandScopeReplacement(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = req.PlanValue.IsUnknown() || req.StateValue.ValueString() != req.PlanValue.ValueString()
}

func (r *applicationCommandResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Discord [application command](https://docs.discord.com/developers/interactions/application-commands). Omit `guild_id` for a global command. Creating a command replaces an existing command with the same name, type and scope. Import with `application_id/command_id` or `application_id/guild_id/command_id`. Renaming a command deletes its guild permission overrides.",
		Attributes: map[string]schema.Attribute{
			"application_id": schema.StringAttribute{
				Validators:          []validator.String{snowflakeValidator{}},
				MarkdownDescription: "Snowflake ID of the application (bot).",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"guild_id": schema.StringAttribute{
				Validators:          []validator.String{applicationCommandGuildValidator{}},
				MarkdownDescription: "Guild ID. Omit or set to an empty string for a global command. Changing the actual scope replaces the command.",
				Optional:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplaceIf(applicationCommandScopeReplacement, "Changing command scope replaces the command.", "Changing command scope replaces the command.")},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the command.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"version": schema.StringAttribute{MarkdownDescription: "Snowflake version assigned to the command by Discord.", Computed: true},
			"handler": schema.Int64Attribute{
				MarkdownDescription: "Handler for a global `PRIMARY_ENTRY_POINT` command on an app with Activities enabled. Use `1` for app handling or `2` for Discord to launch the Activity.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.Int64{int64OneOf(1, 2)},
			},
			"name":        schema.StringAttribute{MarkdownDescription: "Command name (1–32 chars).", Required: true},
			"description": schema.StringAttribute{MarkdownDescription: "Description (1–100 characters) for chat input and primary entry point commands. Omit for user and message commands.", Optional: true, Computed: true},
			"type": schema.Int64Attribute{
				MarkdownDescription: "Command type (`1` chat input, `2` user, `3` message, `4` primary entry point for Activities, global only). Changing it replaces the command.",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(1),
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				Validators:          []validator.Int64{int64OneOf(1, 2, 3, 4)},
			},
			"options_json": schema.StringAttribute{
				MarkdownDescription: "Up to 25 chat input options as a JSON array, including nested subcommands and `file_types` for attachment options. The resource preserves the configured JSON without refreshing it. Use the data source to inspect live options. Removing a previously configured value clears the options.",
				Optional:            true,
			},
			"default_member_permissions": schema.StringAttribute{
				MarkdownDescription: "Permission bitfield (decimal string) a member needs to use the command. See the `discord_permission` data source.",
				Optional:            true,
			},
			"dm_permission": schema.BoolAttribute{
				MarkdownDescription: "Legacy DM availability for global commands. Explicit `contexts` take precedence. On guild commands and when both fields are configured, this setting is retained in state for compatibility and omitted from requests.",
				DeprecationMessage:  "Use contexts on global commands. Include 1 for bot DMs. Guild commands cannot be used in DMs, so omit dm_permission.",
				Optional:            true,
				Computed:            true,
			},
			"nsfw": schema.BoolAttribute{
				MarkdownDescription: "Whether the command is age-restricted.",
				Optional:            true,
				Computed:            true,
			},
			"name_localizations": schema.MapAttribute{
				MarkdownDescription: "Localized command names keyed by Discord locale (for example `de` or `fr`). Omit to leave existing names unmanaged, including on import. Removing a previously configured map clears its translations.",
				ElementType:         types.StringType,
				Optional:            true,
			},
			"description_localizations": schema.MapAttribute{
				MarkdownDescription: "Localized descriptions keyed by Discord locale. Omit to leave existing descriptions unmanaged, including on import. Removing a previously configured map clears its translations.",
				ElementType:         types.StringType,
				Optional:            true,
			},
			"contexts": schema.SetAttribute{
				MarkdownDescription: "Interaction contexts for global commands (`0` guild, `1` bot DM, `2` private channel). Guild commands ignore this setting and retain it in state for compatibility.",
				ElementType:         types.Int64Type,
				Optional:            true,
				Computed:            true,
			},
			"integration_types": schema.SetAttribute{
				MarkdownDescription: "Installation contexts for global commands (`0` guild install, `1` user install). Guild commands ignore this setting and retain it in state for compatibility.",
				ElementType:         types.Int64Type,
				Optional:            true,
				Computed:            true,
			},
		},
	}
}

func (r *applicationCommandResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func applicationCommandsPath(applicationID, guildID types.String) string {
	endpoint := "/applications/" + applicationID.ValueString()
	if guildID.ValueString() != "" {
		endpoint += "/guilds/" + guildID.ValueString()
	}
	return endpoint + "/commands"
}

func (r *applicationCommandResource) commandsPath(m *applicationCommandResourceModel) string {
	return applicationCommandsPath(m.ApplicationID, m.GuildID)
}

// Discord can return both fields even when the configuration specified only
// one. Remember explicit legacy combinations separately so ordinary global
// commands still detect real DM drift, including in pre-existing state.
const commandLegacyDMKey = "dm_permission_with_contexts"

func (m applicationCommandResourceModel) ignoredDM() []byte {
	if m.GuildID.ValueString() == "" && known(m.DMPermission) && known(m.Contexts) {
		return []byte("true")
	}
	return nil
}

func (r *applicationCommandResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	ignored, d := req.Private.GetKey(ctx, commandLegacyDMKey)
	resp.Diagnostics.Append(d...)
	if ignored == nil || resp.Diagnostics.HasError() {
		return
	}
	var config applicationCommandResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Both attributes are Optional+Computed. When one is removed, explicitly
	// unpin it so the next apply can resume tracking the live Discord value.
	if config.DMPermission.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("dm_permission"), types.BoolUnknown())...)
	} else if config.Contexts.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("contexts"), types.SetUnknown(types.Int64Type))...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("version"), types.StringUnknown())...)
	}
}

func (r *applicationCommandResource) body(ctx context.Context, m *applicationCommandResourceModel) (map[string]any, error) {
	body := map[string]any{"name": m.Name.ValueString(), "type": m.Type.ValueInt64()}
	if v := m.Description; (m.Type.ValueInt64() == 1 || m.Type.ValueInt64() == 4) && known(v) {
		body["description"] = v.ValueString()
	}
	if v := m.DefaultMemberPermissions; known(v) {
		body["default_member_permissions"] = v.ValueString()
	}
	global := m.GuildID.ValueString() == ""
	if v := m.Handler; global && m.Type.ValueInt64() == 4 && known(v) {
		body["handler"] = v.ValueInt64()
	}
	if v := m.DMPermission; global && !known(m.Contexts) && known(v) {
		body["dm_permission"] = v.ValueBool()
	}
	if v := m.NSFW; known(v) {
		body["nsfw"] = v.ValueBool()
	}
	if v := m.OptionsJSON; m.Type.ValueInt64() == 1 && known(v) {
		options, err := applicationCommandOptions(v.ValueString())
		if err != nil {
			return nil, err
		}
		body["options"] = options
	}
	if v := m.NameLocalizations; known(v) {
		locs := map[string]string{}
		if d := v.ElementsAs(ctx, &locs, false); d.HasError() {
			return nil, fmt.Errorf("reading name_localizations")
		}
		body["name_localizations"] = locs
	}
	if v := m.DescriptionLocalizations; known(v) {
		locs := map[string]string{}
		if d := v.ElementsAs(ctx, &locs, false); d.HasError() {
			return nil, fmt.Errorf("reading description_localizations")
		}
		body["description_localizations"] = locs
	}
	if v := m.Contexts; global && known(v) {
		var ctxs []int64
		if d := v.ElementsAs(ctx, &ctxs, false); d.HasError() {
			return nil, fmt.Errorf("reading contexts")
		}
		body["contexts"] = ctxs
	}
	if v := m.IntegrationTypes; global && known(v) {
		var its []int64
		if d := v.ElementsAs(ctx, &its, false); d.HasError() {
			return nil, fmt.Errorf("reading integration_types")
		}
		body["integration_types"] = its
	}
	return body, nil
}

func (r *applicationCommandResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan applicationCommandResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, err := r.body(ctx, &plan)
	if err != nil {
		resp.Diagnostics.AddError("Invalid application command configuration", err.Error())
		return
	}
	var created applicationCommandWire
	if err := r.client.Write(ctx, "POST", r.commandsPath(&plan), body, &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord application command", err.Error())
		return
	}
	plan.ID = types.StringValue(created.ID)
	ignored := plan.ignoredDM()
	if ignored != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, commandLegacyDMKey, ignored)...)
	}
	if err := r.readInto(ctx, &plan, ignored != nil); err != nil {
		resp.Diagnostics.AddError("Unable to read application command after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *applicationCommandResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state applicationCommandResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	ignored, d := req.Private.GetKey(ctx, commandLegacyDMKey)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state, ignored != nil); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord application command", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *applicationCommandResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior, config applicationCommandResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	previouslyIgnored, d := req.Private.GetKey(ctx, commandLegacyDMKey)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Do not send computed defaults from the previous GET. In particular,
	// Discord can return contexts for commands managed with dm_permission.
	if config.Contexts.IsNull() {
		plan.Contexts = config.Contexts
	}
	if config.DMPermission.IsNull() {
		plan.DMPermission = config.DMPermission
	}
	if config.IntegrationTypes.IsNull() {
		plan.IntegrationTypes = config.IntegrationTypes
	}
	body, err := r.body(ctx, &plan)
	if err != nil {
		resp.Diagnostics.AddError("Invalid application command configuration", err.Error())
		return
	}
	delete(body, "type") // type is immutable
	// A spelling-only change of the global scope or a change to an ignored
	// guild setting is state-only. Do not PATCH unrelated command fields.
	for key, pair := range map[string][2]attr.Value{
		"name":                       {plan.Name, prior.Name},
		"description":                {plan.Description, prior.Description},
		"handler":                    {plan.Handler, prior.Handler},
		"default_member_permissions": {plan.DefaultMemberPermissions, prior.DefaultMemberPermissions},
		"nsfw":                       {plan.NSFW, prior.NSFW},
		"name_localizations":         {plan.NameLocalizations, prior.NameLocalizations},
		"description_localizations":  {plan.DescriptionLocalizations, prior.DescriptionLocalizations},
		"options":                    {plan.OptionsJSON, prior.OptionsJSON},
		"contexts":                   {plan.Contexts, prior.Contexts},
		"integration_types":          {plan.IntegrationTypes, prior.IntegrationTypes},
	} {
		if pair[0].Equal(pair[1]) {
			delete(body, key)
		}
	}
	if previouslyIgnored == nil && plan.DMPermission.Equal(prior.DMPermission) {
		delete(body, "dm_permission")
	}
	// Omitted PATCH fields keep their old values. Clear a previously managed value
	// explicitly, including options that cannot be reconstructed on import.
	if plan.Type.ValueInt64() == 1 && plan.OptionsJSON.IsNull() && !prior.OptionsJSON.IsNull() {
		body["options"] = []any{}
	}
	if plan.DefaultMemberPermissions.IsNull() && !prior.DefaultMemberPermissions.IsNull() {
		body["default_member_permissions"] = nil
	}
	if plan.NameLocalizations.IsNull() && !prior.NameLocalizations.IsNull() {
		body["name_localizations"] = nil
	}
	if plan.DescriptionLocalizations.IsNull() && !prior.DescriptionLocalizations.IsNull() {
		body["description_localizations"] = nil
	}
	if len(body) != 0 {
		if err := r.client.Write(ctx, "PATCH", r.commandsPath(&plan)+"/"+plan.ID.ValueString(), body, nil); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord application command", err.Error())
			return
		}
	}
	ignored := config.ignoredDM()
	if err := r.readInto(ctx, &plan, ignored != nil); err != nil {
		resp.Diagnostics.AddError("Unable to read application command after update", err.Error())
		return
	}
	if ignored != nil || previouslyIgnored != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, commandLegacyDMKey, ignored)...)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *applicationCommandResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state applicationCommandResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, r.commandsPath(&state)+"/"+state.ID.ValueString()); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord application command", err.Error())
	}
}

// ImportState accepts "application_id/command_id" (global) or
// "application_id/guild_id/command_id" (guild).
func (r *applicationCommandResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if !validSnowflakes(parts...) {
		resp.Diagnostics.AddError("Invalid import ID", "Every component must be a non-empty snowflake ID.")
		return
	}
	switch len(parts) {
	case 2:
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("application_id"), parts[0])...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
	case 3:
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("application_id"), parts[0])...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("guild_id"), parts[1])...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[2])...)
	default:
		resp.Diagnostics.AddError("Invalid import ID", "Expected \"application_id/command_id\" or \"application_id/guild_id/command_id\".")
	}
}

// Recursive options are intentionally kept as configured on the resource.
func (r *applicationCommandResource) readInto(ctx context.Context, m *applicationCommandResourceModel, ignoredDM bool) error {
	var a applicationCommandWire
	if err := r.client.Get(ctx, r.commandsPath(m)+"/"+m.ID.ValueString(), &a); err != nil {
		return err
	}
	var diags diag.Diagnostics
	// Before localization refresh was supported, only configured maps were
	// stored. Null still means unmanaged. Import and external translations must
	// not turn into a pending null PATCH on the next unrelated update.
	if m.NameLocalizations.IsNull() {
		a.NameLocalizations = nil
	}
	if m.DescriptionLocalizations.IsNull() {
		a.DescriptionLocalizations = nil
	}
	guild := m.GuildID.ValueString() != ""
	if (guild || ignoredDM) && known(m.DMPermission) {
		a.DMPermission = m.DMPermission.ValueBoolPointer()
	}
	contexts, installs := m.Contexts, m.IntegrationTypes
	m.refresh(ctx, a, &diags)
	if guild && known(contexts) {
		m.Contexts = contexts
	}
	if guild && known(installs) {
		m.IntegrationTypes = installs
	}
	if diags.HasError() {
		return fmt.Errorf("building application command state: %v", diags.Errors())
	}
	return nil
}

func (m *applicationCommandFields) refresh(ctx context.Context, a applicationCommandWire, diags *diag.Diagnostics) {
	m.Name = types.StringValue(a.Name)
	m.Description = types.StringValue(a.Description)
	m.Type = types.Int64Value(a.Type)
	m.Handler = types.Int64PointerValue(a.Handler)
	m.Version = types.StringValue(a.Version)
	m.DefaultMemberPermissions = types.StringPointerValue(a.DefaultMemberPermissions)
	m.DMPermission = types.BoolPointerValue(a.DMPermission)
	m.NSFW = types.BoolValue(a.NSFW)
	contexts, d := types.SetValueFrom(ctx, types.Int64Type, a.Contexts)
	diags.Append(d...)
	m.Contexts = contexts
	installs, d := types.SetValueFrom(ctx, types.Int64Type, a.IntegrationTypes)
	diags.Append(d...)
	m.IntegrationTypes = installs
	m.NameLocalizations = commandLocalizations(ctx, m.NameLocalizations, a.NameLocalizations, a.Name, diags)
	m.DescriptionLocalizations = commandLocalizations(ctx, m.DescriptionLocalizations, a.DescriptionLocalizations, a.Description, diags)
}

// Discord omits translations identical to the default value. Preserve those
// configured entries without concealing changed or lost translations.
func commandLocalizations(ctx context.Context, prior types.Map, current map[string]string, fallback string, diags *diag.Diagnostics) types.Map {
	for locale, element := range prior.Elements() {
		if _, ok := current[locale]; !ok && element.Equal(types.StringValue(fallback)) {
			if current == nil {
				current = map[string]string{}
			}
			current[locale] = fallback
		}
	}
	return applicationLocalizations(ctx, prior, current, diags)
}

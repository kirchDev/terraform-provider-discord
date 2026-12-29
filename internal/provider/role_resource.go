package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// --- CRUD-resource exemplar. New entities follow this shape: an *Attributes
// struct (the Discord wire object), a *ResourceModel (the tfsdk state), and
// Create/Read/Update/Delete/ImportState + a readInto helper. ---

var (
	_ resource.Resource                   = (*roleResource)(nil)
	_ resource.ResourceWithValidateConfig = (*roleResource)(nil)
	_ resource.ResourceWithConfigure      = (*roleResource)(nil)
	_ resource.ResourceWithImportState    = (*roleResource)(nil)
)

// NewRoleResource returns a new discord_role resource.
func NewRoleResource() resource.Resource {
	return &roleResource{}
}

type roleResource struct {
	client *client.Client
}

// roleAttributes mirrors a Discord role object. Permissions is a decimal string
// bitfield (a 64-bit number would lose precision as a JSON number).
type roleAttributes struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Color        int64       `json:"color"`
	Hoist        bool        `json:"hoist"`
	Position     int64       `json:"position"`
	Permissions  string      `json:"permissions"`
	Managed      bool        `json:"managed"`
	Mentionable  bool        `json:"mentionable"`
	UnicodeEmoji *string     `json:"unicode_emoji"`
	Colors       *roleColors `json:"colors"`
	Flags        int64       `json:"flags"`
	Tags         *roleTags   `json:"tags"`
	Icon         *string     `json:"icon"`
}

type roleResourceModel struct {
	ServerID     types.String `tfsdk:"server_id"`
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Color        types.Int64  `tfsdk:"color"`
	Colors       types.Object `tfsdk:"colors"`
	Flags        types.Int64  `tfsdk:"flags"`
	Tags         types.Object `tfsdk:"tags"`
	Hoist        types.Bool   `tfsdk:"hoist"`
	Position     types.Int64  `tfsdk:"position"`
	Permissions  types.String `tfsdk:"permissions"`
	Mentionable  types.Bool   `tfsdk:"mentionable"`
	Managed      types.Bool   `tfsdk:"managed"`
	UnicodeEmoji types.String `tfsdk:"unicode_emoji"`
	Description  types.String `tfsdk:"description"`
	IconDataURI  types.String `tfsdk:"icon_data_uri"`
	IconHash     types.String `tfsdk:"icon_hash"`
}

func (r *roleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_role"
}

func (r *roleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a role within a Discord guild. Requires `MANAGE_ROLES` and a higher bot role. Import with `server_id/role_id`.",
		Attributes: map[string]schema.Attribute{
			"server_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the guild the role belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the role.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Role name.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"colors": roleColorsAttribute(),
			"tags":   roleTagsAttribute(),
			"flags":  schema.Int64Attribute{Computed: true, MarkdownDescription: "Role flags as an integer bitfield."},
			"color": schema.Int64Attribute{
				DeprecationMessage:  "Use colors.primary_color instead. Configure only one of color and colors.",
				MarkdownDescription: "Role color as a decimal RGB integer (`0` leaves the color unset). An unchanged legacy value preserves gradients on other edits. Changing it sets a solid color. To manage or clear a gradient, use `colors`. See the `discord_color` data source.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.Int64{int64Between(0, 16777215)},
			},
			"hoist": schema.BoolAttribute{
				MarkdownDescription: "Whether the role is shown separately in the member list.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"position": schema.Int64Attribute{
				MarkdownDescription: "Position of the role in the hierarchy (higher is more senior). Discord assigns one on create; set this to enforce a position.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"permissions": schema.StringAttribute{
				MarkdownDescription: "Permission bitfield as a decimal string. See the `discord_permission` data source.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"mentionable": schema.BoolAttribute{
				MarkdownDescription: "Whether the role can be mentioned by anyone.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"unicode_emoji": schema.StringAttribute{
				MarkdownDescription: "Standard unicode emoji shown as the role's icon (needs the `ROLE_ICONS` guild feature).",
				Optional:            true,
				Computed:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Legacy value kept only in state. Discord has no role description field.",
				DeprecationMessage:  "Remove description. Discord does not support role descriptions.",
				Optional:            true,
			},
			"icon_data_uri": schema.StringAttribute{
				MarkdownDescription: "Role icon image as a base64 data URI (needs the `ROLE_ICONS` guild feature; mutually exclusive with `unicode_emoji`). Write-only; Discord returns a hash in `icon_hash`.",
				Optional:            true,
			},
			"icon_hash": schema.StringAttribute{MarkdownDescription: "Current role icon hash.", Computed: true},
			"managed": schema.BoolAttribute{
				MarkdownDescription: "Whether the role is managed by an integration (read-only).",
				Computed:            true,
			},
		},
	}
}

func (r *roleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *roleResource) rolesPath(m *roleResourceModel) string {
	return "/guilds/" + m.ServerID.ValueString() + "/roles"
}

// A configured colors object owns the whole gradient. Omitted components
// mean null even if the role previously had a secondary or tertiary color.
func (r *roleResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var colors types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("colors"), &colors)...)
	if resp.Diagnostics.HasError() || !known(colors) {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("colors"), colors)...)
}

func (r *roleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config roleResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(config.IconDataURI) && known(config.UnicodeEmoji) {
		resp.Diagnostics.AddAttributeError(path.Root("icon_data_uri"), "Conflicting role icons", "Set only one of icon_data_uri and unicode_emoji.")
	}
	if !known(config.Colors) {
		return
	}
	if known(config.Color) {
		resp.Diagnostics.AddAttributeError(path.Root("colors"), "Conflicting role colors", "Set only one of color and colors.")
	}
	c := config.Colors.Attributes()
	if c["primary_color"].IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("colors").AtName("primary_color"), "Missing primary role color", "Set colors.primary_color. Use 0 for no color.")
	}
	if known(c["tertiary_color"]) && !c["primary_color"].IsUnknown() && !c["secondary_color"].IsUnknown() &&
		(!c["primary_color"].Equal(types.Int64Value(11127295)) || !c["secondary_color"].Equal(types.Int64Value(16759788)) || !c["tertiary_color"].Equal(types.Int64Value(16761760))) {
		resp.Diagnostics.AddAttributeError(path.Root("colors"), "Invalid holographic role colors", roleTertiaryDescription)
	}
}

// Position has its own endpoint. Discord does not store role descriptions.
func (r *roleResource) body(m *roleResourceModel) map[string]any {
	body := map[string]any{}
	if known(m.Name) {
		body["name"] = m.Name.ValueString()
	}
	if known(m.Colors) {
		colors := m.Colors.Attributes()
		body["colors"] = roleColors{
			Primary:   colors["primary_color"].(types.Int64).ValueInt64(),
			Secondary: colors["secondary_color"].(types.Int64).ValueInt64Pointer(),
			Tertiary:  colors["tertiary_color"].(types.Int64).ValueInt64Pointer(),
		}
	} else if known(m.Color) {
		body["colors"] = roleColors{Primary: m.Color.ValueInt64()}
	}
	// Both have a static false default in the schema.
	body["hoist"] = m.Hoist.ValueBool()
	body["mentionable"] = m.Mentionable.ValueBool()
	if known(m.Permissions) {
		body["permissions"] = m.Permissions.ValueString()
	}
	if known(m.UnicodeEmoji) {
		body["unicode_emoji"] = m.UnicodeEmoji.ValueString()
	}
	if known(m.IconDataURI) {
		body["icon"] = m.IconDataURI.ValueString()
	}
	return body
}

func (r *roleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config roleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var created roleAttributes
	if err := r.client.Write(ctx, "POST", r.rolesPath(&plan), r.body(&config), &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord role", err.Error())
		return
	}
	plan.ID = types.StringValue(created.ID)

	if known(config.Position) {
		if err := r.setPosition(ctx, &plan); err != nil {
			resp.Diagnostics.AddError("Unable to set Discord role position", err.Error())
			return
		}
	}

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read role after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *roleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state roleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord role", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// The final plan includes defaults and ignore_changes. A configured value
// alone is not permission to replay it over an edit made since planning.
func (r *roleResource) updateBody(plan, prior, live *roleResourceModel) (map[string]any, error) {
	if known(plan.Permissions) && live.Permissions.ValueString() == "" {
		return nil, fmt.Errorf("response omitted role permissions")
	}
	body := r.body(plan)
	colors := plan.Colors
	if known(plan.Color) && !plan.Color.Equal(prior.Color) && !known(colors) {
		// Changing the legacy scalar sets a solid color. Check the entire
		// gradient before replacing it, even when the primary still matches.
		colors = roleColors{Primary: plan.Color.ValueInt64()}.value()
	}
	if known(plan.Color) && known(colors) && !plan.Color.Equal(colors.Attributes()["primary_color"]) {
		return nil, fmt.Errorf("conflicting planned color and colors.primary_color. Check ignore_changes and plan again")
	}
	for key, values := range map[string][3]attr.Value{
		"name":          {plan.Name, prior.Name, live.Name},
		"permissions":   {plan.Permissions, prior.Permissions, live.Permissions},
		"hoist":         {plan.Hoist, prior.Hoist, live.Hoist},
		"mentionable":   {plan.Mentionable, prior.Mentionable, live.Mentionable},
		"color":         {plan.Color, prior.Color, live.Color},
		"colors":        {colors, prior.Colors, live.Colors},
		"unicode_emoji": {plan.UnicodeEmoji, prior.UnicodeEmoji, live.UnicodeEmoji},
		"position":      {plan.Position, prior.Position, live.Position},
	} {
		want, before, now := values[0], values[1], values[2]
		if !known(want) || want.Equal(now) {
			delete(body, key)
		} else if !now.Equal(before) {
			return nil, fmt.Errorf("role %s changed since planning. Review the role and plan again", key)
		}
	}

	// Upload bytes are local state. Only the icon hash can reveal a
	// concurrent replacement. Only an earlier upload owns an icon clear.
	upload := known(plan.IconDataURI) && !plan.IconDataURI.Equal(prior.IconDataURI)
	clear := plan.IconDataURI.IsNull() && known(prior.IconDataURI)
	emoji := known(plan.UnicodeEmoji) && !plan.UnicodeEmoji.Equal(prior.UnicodeEmoji)
	if upload && known(plan.UnicodeEmoji) || emoji && known(plan.IconDataURI) {
		return nil, fmt.Errorf("conflicting planned role icons. Check ignore_changes and plan again")
	}
	if !upload {
		delete(body, "icon")
	}
	if upload && known(live.UnicodeEmoji) {
		if !live.UnicodeEmoji.Equal(prior.UnicodeEmoji) {
			return nil, fmt.Errorf("role emoji changed since planning. Review the role and plan again")
		}
		body["unicode_emoji"] = nil
	}
	if upload || (clear || emoji) && known(live.IconHash) {
		if !live.IconHash.Equal(prior.IconHash) {
			return nil, fmt.Errorf("role icon changed since planning. Review the role and plan again")
		}
		if clear {
			body["icon"] = nil
		}
	}
	return body, nil
}

func (r *roleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior roleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !known(plan.ServerID) || !plan.ServerID.Equal(prior.ServerID) || !known(plan.ID) || !plan.ID.Equal(prior.ID) {
		resp.Diagnostics.AddError("Unexpected role identity", "The planned guild or role differs from the one in state. Plan again.")
		return
	}

	// Check both endpoints before writing to either one.
	live := plan
	if err := r.readInto(ctx, &live); err != nil {
		resp.Diagnostics.AddError("Unable to read role before update", err.Error())
		return
	}
	body, err := r.updateBody(&plan, &prior, &live)
	if err != nil {
		resp.Diagnostics.AddError("Unable to update Discord role", err.Error())
		return
	}
	move := known(plan.Position) && !plan.Position.Equal(live.Position)
	if len(body) == 0 && !move {
		resp.Diagnostics.Append(resp.State.Set(ctx, &live)...)
		return
	}
	if len(body) != 0 {
		itemPath := r.rolesPath(&plan) + "/" + plan.ID.ValueString()
		if err := r.client.Write(ctx, "PATCH", itemPath, body, nil); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord role", err.Error())
			return
		}
	}
	if move {
		if err := r.setPosition(ctx, &plan); err != nil {
			resp.Diagnostics.AddError("Unable to set Discord role position", err.Error())
			return
		}
	}

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read role after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *roleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state roleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := r.rolesPath(&state) + "/" + state.ID.ValueString()
	if err := r.client.Delete(ctx, itemPath); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord role", err.Error())
	}
}

// ImportState accepts "server_id/role_id".
func (r *roleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 2 {
		resp.Diagnostics.AddError("Invalid import ID", "Expected \"server_id/role_id\".")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
}

// setPosition applies the desired role position via the modify-role-positions
// endpoint (PATCH on the guild role collection with a [{id, position}] array).
func (r *roleResource) setPosition(ctx context.Context, m *roleResourceModel) error {
	body := []map[string]any{{"id": m.ID.ValueString(), "position": m.Position.ValueInt64()}}
	return r.client.Write(ctx, "PATCH", r.rolesPath(m), body, nil)
}

func (r *roleResource) readInto(ctx context.Context, m *roleResourceModel) error {
	a, err := getRole(ctx, r.client, m.ServerID.ValueString(), m.ID.ValueString())
	if err != nil {
		return err
	}
	m.Name = types.StringValue(a.Name)
	m.Color = types.Int64Value(a.colors().Primary)
	m.Colors = a.colors().value()
	m.Flags = types.Int64Value(a.Flags)
	m.Tags = a.Tags.value()
	m.Hoist = types.BoolValue(a.Hoist)
	m.Position = types.Int64Value(a.Position)
	m.Permissions = types.StringValue(a.Permissions)
	m.Mentionable = types.BoolValue(a.Mentionable)
	m.Managed = types.BoolValue(a.Managed)
	m.UnicodeEmoji = types.StringPointerValue(a.UnicodeEmoji)
	m.IconHash = types.StringPointerValue(a.Icon)
	return nil
}

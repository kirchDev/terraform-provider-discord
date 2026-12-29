package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

var (
	_ resource.Resource                = (*guildTemplateResource)(nil)
	_ resource.ResourceWithConfigure   = (*guildTemplateResource)(nil)
	_ resource.ResourceWithImportState = (*guildTemplateResource)(nil)
)

// NewGuildTemplateResource returns a new discord_guild_template resource.
func NewGuildTemplateResource() resource.Resource {
	return &guildTemplateResource{}
}

type guildTemplateResource struct {
	client *client.Client
}

// templateWire mirrors a Discord guild template object. The template is
// addressed by its short string code, not a snowflake id.
type templateWire struct {
	CreatorID string `json:"creator_id"`
	Creator   struct {
		Username string `json:"username"`
	} `json:"creator"`
	CreatedAt             string          `json:"created_at"`
	UpdatedAt             string          `json:"updated_at"`
	SourceGuildID         string          `json:"source_guild_id"`
	SerializedSourceGuild json.RawMessage `json:"serialized_source_guild"`
	IsDirty               *bool           `json:"is_dirty"`
	Code                  string          `json:"code"`
	Name                  string          `json:"name"`
	Description           *string         `json:"description"`
	UsageCount            int64           `json:"usage_count"`
}

type guildTemplateResourceModel struct {
	SyncRevision types.String `tfsdk:"sync_revision"`
	IsDirty      types.Bool   `tfsdk:"is_dirty"`
	CreatorID    types.String `tfsdk:"creator_id"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
	ServerID     types.String `tfsdk:"server_id"`
	Name         types.String `tfsdk:"name"`
	Description  types.String `tfsdk:"description"`
	Code         types.String `tfsdk:"code"`
	UsageCount   types.Int64  `tfsdk:"usage_count"`
}

func (r *guildTemplateResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_guild_template"
}

func (r *guildTemplateResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a [guild template](https://docs.discord.com/developers/resources/guild-template) and its metadata. Requires `MANAGE_GUILD`. Import with `server_id/code`. Synchronization is explicit because it replaces the saved snapshot.",
		Attributes: map[string]schema.Attribute{
			"sync_revision": schema.StringAttribute{Optional: true, MarkdownDescription: "Change this value to sync the template to the guild's current state. Creating a template always captures the current state. Omitting or removing this value leaves the snapshot unchanged."},
			"is_dirty":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the source guild has changes that have not been synchronized, if known."},
			"creator_id":    schema.StringAttribute{Computed: true, MarkdownDescription: "Template creator ID."},
			"created_at":    schema.StringAttribute{Computed: true, MarkdownDescription: "Creation time."},
			"updated_at":    schema.StringAttribute{Computed: true, MarkdownDescription: "Last synchronization time."},
			"server_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the source guild the template is created from.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Template name.",
				Required:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Template description, up to 120 characters. Use an empty string to clear it.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"code": schema.StringAttribute{
				MarkdownDescription: "Short template code used to share the template.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"usage_count": schema.Int64Attribute{
				MarkdownDescription: "Number of times the template has been used.",
				Computed:            true,
			},
		},
	}
}

func (r *guildTemplateResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m guildTemplateResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if n := utf8.RuneCountInString(m.Name.ValueString()); known(m.Name) && (n < 1 || n > 100) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid template name", "Use 1–100 characters.")
	}
	if utf8.RuneCountInString(m.Description.ValueString()) > 120 {
		resp.Diagnostics.AddAttributeError(path.Root("description"), "Template description too long", "Use at most 120 characters.")
	}
}

func (r *guildTemplateResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *guildTemplateResource) basePath(m *guildTemplateResourceModel) string {
	return "/guilds/" + m.ServerID.ValueString() + "/templates"
}

// body collects the settable template fields from the plan.
func (r *guildTemplateResource) body(m *guildTemplateResourceModel) map[string]any {
	body := map[string]any{"name": m.Name.ValueString()}
	if v := m.Description; !v.IsNull() && !v.IsUnknown() {
		body["description"] = nullableText(v)
	}
	return body
}

func (r *guildTemplateResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan guildTemplateResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var created templateWire
	if err := r.client.Write(ctx, "POST", r.basePath(&plan), r.body(&plan), &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord guild template", err.Error())
		return
	}
	if !validTemplateCode(created.Code) || created.SourceGuildID != plan.ServerID.ValueString() {
		resp.Diagnostics.AddError("Unexpected Discord template", "Missing template code or mismatched source guild.")
		return
	}
	plan.Code = types.StringValue(created.Code)
	resp.Diagnostics.Append(resp.State.Set(ctx, &guildTemplateResourceModel{Code: plan.Code, ServerID: plan.ServerID, SyncRevision: plan.SyncRevision})...)

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read guild template after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *guildTemplateResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state guildTemplateResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord guild template", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *guildTemplateResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan guildTemplateResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var prior guildTemplateResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := r.basePath(&plan) + "/" + url.PathEscape(plan.Code.ValueString())
	body := map[string]any{}
	if !prior.Name.Equal(plan.Name) {
		body["name"] = plan.Name.ValueString()
	}
	if known(plan.Description) && !prior.Description.Equal(plan.Description) {
		body["description"] = nullableText(plan.Description)
	}
	if len(body) > 0 {
		if err := r.client.Write(ctx, "PATCH", itemPath, body, nil); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord guild template", err.Error())
			return
		}
	}
	if known(plan.SyncRevision) && !plan.SyncRevision.Equal(prior.SyncRevision) {
		if err := r.client.Write(ctx, "PUT", itemPath, nil, nil); err != nil {
			resp.Diagnostics.AddError("Unable to synchronize Discord guild template", err.Error())
			return
		}
	}

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read guild template after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *guildTemplateResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state guildTemplateResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := r.basePath(&state) + "/" + url.PathEscape(state.Code.ValueString())
	if err := r.client.Delete(ctx, itemPath); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord guild template", err.Error())
	}
}

// ImportState accepts "server_id/code".
func (r *guildTemplateResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 2 || !validSnowflake(parts[0]) || !validTemplateCode(parts[1]) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected \"server_id/code\".")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("code"), parts[1])...)
}

func validTemplateCode(code string) bool {
	return code != "" && code != "." && code != ".." && !strings.ContainsAny(code, "/?#")
}

func getTemplate(ctx context.Context, c *client.Client, code string) (templateWire, error) {
	var a templateWire
	if !validTemplateCode(code) {
		return a, fmt.Errorf("invalid template code")
	}
	if err := c.Get(ctx, "/guilds/templates/"+url.PathEscape(code), &a); err != nil {
		return a, err
	}
	if a.Code != code || !validSnowflake(a.SourceGuildID) {
		return a, fmt.Errorf("unexpected template code or source guild")
	}
	return a, nil
}

func (r *guildTemplateResource) readInto(ctx context.Context, m *guildTemplateResourceModel) error {
	a, err := getTemplate(ctx, r.client, m.Code.ValueString())
	if err != nil {
		return err
	}
	if a.SourceGuildID != m.ServerID.ValueString() {
		return fmt.Errorf("template %s belongs to a different guild", a.Code)
	}
	m.Name = types.StringValue(a.Name)
	m.Description = keepClearedText(m.Description, a.Description)
	m.UsageCount = types.Int64Value(a.UsageCount)
	m.CreatorID = nullIfEmpty(&a.CreatorID)
	m.CreatedAt = nullIfEmpty(&a.CreatedAt)
	m.UpdatedAt = nullIfEmpty(&a.UpdatedAt)
	m.IsDirty = types.BoolPointerValue(a.IsDirty)
	return nil
}

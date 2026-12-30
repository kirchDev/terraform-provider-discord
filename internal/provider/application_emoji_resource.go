package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

var (
	_ resource.Resource                   = (*applicationEmojiResource)(nil)
	_ resource.ResourceWithConfigure      = (*applicationEmojiResource)(nil)
	_ resource.ResourceWithImportState    = (*applicationEmojiResource)(nil)
	_ resource.ResourceWithValidateConfig = (*applicationEmojiResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*applicationEmojiResource)(nil)
)

// NewApplicationEmojiResource returns a new discord_application_emoji resource.
func NewApplicationEmojiResource() resource.Resource {
	return &applicationEmojiResource{}
}

type applicationEmojiResource struct {
	client *client.Client
}

type applicationEmojiResourceModel struct {
	ApplicationID types.String `tfsdk:"application_id"`
	ID            types.String `tfsdk:"id"`
	ImageDataURI  types.String `tfsdk:"image_data_uri"`
	applicationEmojiFields
}

// applicationEmojiAttributes mirrors a Discord application emoji object.
type applicationEmojiAttributes struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Animated      bool     `json:"animated"`
	Available     bool     `json:"available"`
	Managed       bool     `json:"managed"`
	Roles         []string `json:"roles"`
	RequireColons bool     `json:"require_colons"`
	User          *struct {
		ID string `json:"id"`
	} `json:"user"`
}

func (r *applicationEmojiResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_emoji"
}

func (r *applicationEmojiResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages an [application emoji](https://docs.discord.com/developers/resources/emoji#create-application-emoji). Import with `application_id/emoji_id`. Omit `image_data_uri` to manage the name of an imported emoji without replacing it.",
		Attributes: map[string]schema.Attribute{
			"application_id": schema.StringAttribute{
				Validators:          []validator.String{snowflakeValidator{}},
				MarkdownDescription: "Snowflake ID of the application the emoji belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the emoji.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Emoji name (2–32 characters).",
				Required:            true,
			},
			"image_data_uri": emojiImageUpload(),
			"roles": schema.SetAttribute{
				MarkdownDescription: "Ignored legacy configuration retained in state. These IDs do not restrict access to an application emoji.",
				DeprecationMessage:  "Remove roles. Discord ignores role restrictions on application emojis. Use discord_emoji for a role-restricted guild emoji.",
				ElementType:         types.StringType,
				Optional:            true,
				Computed:            true,
			},
			"user_id":        schema.StringAttribute{MarkdownDescription: "Snowflake ID of the user who created the emoji, when returned.", Computed: true},
			"require_colons": schema.BoolAttribute{MarkdownDescription: "Whether the emoji must be surrounded by colons.", Computed: true},
			"animated": schema.BoolAttribute{
				MarkdownDescription: "Whether the emoji is animated.",
				Computed:            true,
			},
			"available": schema.BoolAttribute{
				MarkdownDescription: "Whether the emoji is available for use.",
				Computed:            true,
			},
			"managed": schema.BoolAttribute{
				MarkdownDescription: "Whether the emoji is managed by an integration (read-only).",
				Computed:            true,
			},
		},
	}
}

func (r *applicationEmojiResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *applicationEmojiResource) emojisPath(m *applicationEmojiResourceModel) string {
	return "/applications/" + m.ApplicationID.ValueString() + "/emojis"
}

func (r *applicationEmojiResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data applicationEmojiResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkStringLength(&resp.Diagnostics, path.Root("name"), data.Name, 2, 32)
	if len(data.Roles.Elements()) > 0 {
		resp.Diagnostics.AddAttributeWarning(path.Root("roles"), "Application emoji roles are ignored", "This emoji will be available without any role restriction. The configured roles are retained in state only. Remove roles or use discord_emoji for a role-restricted guild emoji.")
	}
	checkProfileImage(&resp.Diagnostics, "image_data_uri", data.ImageDataURI)
}

func (r *applicationEmojiResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan applicationEmojiResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !req.State.Raw.IsNull() {
		var appID types.String
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("application_id"), &appID)...)
		if plan.ApplicationID.IsUnknown() || appID.Equal(plan.ApplicationID) {
			return
		}
	}
	if plan.ImageDataURI.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("image_data_uri"), "Missing application emoji image", "Set image_data_uri when creating or replacing an application emoji.")
	}
}

func (r *applicationEmojiResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan applicationEmojiResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{
		"name":  plan.Name.ValueString(),
		"image": plan.ImageDataURI.ValueString(),
	}
	if plan.ImageDataURI.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("image_data_uri"), "Missing application emoji image", "Set image_data_uri when creating an application emoji.")
		return
	}
	var created applicationEmojiAttributes
	if err := r.client.Write(ctx, "POST", r.emojisPath(&plan), body, &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord application emoji", err.Error())
		return
	}
	plan.ID = types.StringValue(created.ID)

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read application emoji after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *applicationEmojiResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state applicationEmojiResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord application emoji", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *applicationEmojiResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior applicationEmojiResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !plan.Name.Equal(prior.Name) {
		body := map[string]any{"name": plan.Name.ValueString()}
		if err := r.client.Write(ctx, "PATCH", r.emojisPath(&plan)+"/"+plan.ID.ValueString(), body, nil); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord application emoji", err.Error())
			return
		}
	}

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read application emoji after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *applicationEmojiResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state applicationEmojiResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, r.emojisPath(&state)+"/"+state.ID.ValueString()); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord application emoji", err.Error())
	}
}

// ImportState accepts "application_id/emoji_id".
func (r *applicationEmojiResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 2 || !validSnowflakes(parts...) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected \"application_id/emoji_id\".")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("application_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
}

// readInto GETs the emoji by id and refreshes its fields. image_data_uri is
// write-only and left as-is.
func (r *applicationEmojiResource) readInto(ctx context.Context, m *applicationEmojiResourceModel) error {
	var a applicationEmojiAttributes
	if err := r.client.Get(ctx, r.emojisPath(m)+"/"+m.ID.ValueString(), &a); err != nil {
		return err
	}
	fields, err := a.fields(ctx)
	if err != nil {
		return err
	}
	// Never send these legacy values to Discord or claim they came from the API.
	if known(m.Roles) {
		fields.Roles = m.Roles
	}
	m.applicationEmojiFields = fields
	return nil
}

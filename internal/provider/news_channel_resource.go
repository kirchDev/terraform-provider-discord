package provider

import (
	"context"
	"fmt"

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

var (
	_ resource.Resource                     = (*newsChannelResource)(nil)
	_ resource.ResourceWithConfigure        = (*newsChannelResource)(nil)
	_ resource.ResourceWithImportState      = (*newsChannelResource)(nil)
	_ resource.ResourceWithConfigValidators = (*newsChannelResource)(nil)
)

// NewNewsChannelResource returns a new discord_news_channel resource.
func NewNewsChannelResource() resource.Resource {
	return &newsChannelResource{}
}

type newsChannelResource struct {
	client *client.Client
}

type newsChannelResourceModel struct {
	Flags                         types.Int64  `tfsdk:"flags"`
	IsSpoilerChannel              types.Bool   `tfsdk:"is_spoiler_channel"`
	DefaultThreadRateLimitPerUser types.Int64  `tfsdk:"default_thread_rate_limit_per_user"`
	ServerID                      types.String `tfsdk:"server_id"`
	ID                            types.String `tfsdk:"id"`
	Name                          types.String `tfsdk:"name"`
	Category                      types.String `tfsdk:"category"`
	Topic                         types.String `tfsdk:"topic"`
	NSFW                          types.Bool   `tfsdk:"nsfw"`
	Position                      types.Int64  `tfsdk:"position"`
	DefaultAutoArchiveDuration    types.Int64  `tfsdk:"default_auto_archive_duration"`
	SyncPermsWithCategory         types.Bool   `tfsdk:"sync_perms_with_category"`
	Permissions                   types.Object `tfsdk:"permissions"`
}

func (r *newsChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_news_channel"
}

func (r *newsChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	threadRate := threadSlowmodeAttribute()
	threadRate.MarkdownDescription += " Discord only accepts this field at creation on announcement channels. **Changing it replaces the channel and loses its messages.**"
	threadRate.PlanModifiers = []planmodifier.Int64{int64planmodifier.RequiresReplaceIfConfigured()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a news channel in a Discord guild.",
		Attributes: map[string]schema.Attribute{
			"flags":                              channelFlagsAttribute(),
			"is_spoiler_channel":                 spoilerChannelAttribute(),
			"default_thread_rate_limit_per_user": threadRate,
			"server_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the guild.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the channel.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Channel name.",
				Required:            true,
			},
			"category": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the parent category channel.",
				Optional:            true,
			},
			"topic": schema.StringAttribute{
				MarkdownDescription: "Channel topic.",
				Optional:            true,
			},
			"nsfw": schema.BoolAttribute{
				MarkdownDescription: "Whether the channel is age-restricted.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"position": schema.Int64Attribute{
				MarkdownDescription: "Sorting position of the channel.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"default_auto_archive_duration": schema.Int64Attribute{
				MarkdownDescription: "Default minutes of inactivity before threads in this channel are archived (60, 1440, 4320 or 10080).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64OneOf(60, 1440, 4320, 10080)},
			},
			"sync_perms_with_category": schema.BoolAttribute{
				MarkdownDescription: categorySyncDescription,
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"permissions": channelPermissionsAttribute(),
		},
	}
}

func (r *newsChannelResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return append(channelPermissionsConfigValidators(), guildChannelValidator{kind: channelTypeNews})
}

func (r *newsChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *newsChannelResource) body(m *newsChannelResourceModel) map[string]any {
	body := map[string]any{"name": m.Name.ValueString(), "type": channelTypeNews}
	if v := m.Category; !v.IsNull() && !v.IsUnknown() {
		body["parent_id"] = nullableText(v)
	}
	if v := m.Topic; !v.IsNull() && !v.IsUnknown() {
		body["topic"] = nullableText(v)
	}
	if v := m.NSFW; !v.IsNull() && !v.IsUnknown() {
		body["nsfw"] = v.ValueBool()
	}
	if v := m.Position; !v.IsNull() && !v.IsUnknown() {
		body["position"] = v.ValueInt64()
	}
	// Never send 0: Discord rejects it (valid: 60/1440/4320/10080) and a channel
	// that never set this unmarshals the absent field to 0, which would 400 any
	// update (e.g. a rename) of an imported channel.
	if v := m.DefaultAutoArchiveDuration; !v.IsNull() && !v.IsUnknown() && v.ValueInt64() != 0 {
		body["default_auto_archive_duration"] = v.ValueInt64()
	}
	if known(m.DefaultThreadRateLimitPerUser) {
		body["default_thread_rate_limit_per_user"] = m.DefaultThreadRateLimitPerUser.ValueInt64()
	}
	return body
}

func (r *newsChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan newsChannelResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := r.body(&plan)
	setChannelCreateFlags(ctx, req, body, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || setPermissionOverwrites(body, plan.Permissions, &resp.Diagnostics) {
		return
	}
	created, typeReported, err := createGuildChannel(ctx, r.client, plan.ServerID.ValueString(), body)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Discord news channel", err.Error())
		return
	}
	if !rememberConfirmedChannel(ctx, r.client, resp, created, typeReported, plan.ServerID, channelTypeNews) {
		return
	}
	plan.ID = types.StringValue(created.ID)

	if plan.SyncPermsWithCategory.ValueBool() && !plan.Category.IsNull() {
		if err := syncPermsWithCategory(ctx, r.client, created.ID, plan.Category.ValueString(), plan.ServerID.ValueString()); err != nil {
			categorySyncFailed(ctx, &resp.State, &resp.Diagnostics, err)
			return
		}
	}

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read channel after create", channelReadAfterCreateError(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *newsChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state newsChannelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord news channel", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *newsChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan newsChannelResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := r.body(&plan)
	current := prepareChannelOverwrites(ctx, r.client, req, resp, body, plan.Permissions)
	prepareChannelUpdate(ctx, r.client, req, plan.ID.ValueString(), body, current, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(body) != 0 {
		if err := r.client.Write(ctx, "PATCH", channelPath(plan.ID.ValueString()), body, nil); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord news channel", err.Error())
			channelEditFailed(ctx, err, plan.SyncPermsWithCategory, plan.Category, &resp.State, &resp.Diagnostics)
			return
		}
	}
	if plan.SyncPermsWithCategory.ValueBool() && !plan.Category.IsNull() {
		if err := syncPermsWithCategory(ctx, r.client, plan.ID.ValueString(), plan.Category.ValueString(), plan.ServerID.ValueString()); err != nil {
			categorySyncFailed(ctx, &resp.State, &resp.Diagnostics, err)
			return
		}
	}

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read channel after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	keepPlannedPosition(ctx, req, resp)
}

func (r *newsChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state newsChannelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, channelPath(state.ID.ValueString())); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord news channel", err.Error())
	}
}

// ImportState accepts the channel id; server_id is recovered from the channel.
func (r *newsChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importGuildChannel(ctx, req, resp)
}

func (r *newsChannelResource) readInto(ctx context.Context, m *newsChannelResourceModel) error {
	a, err := readChannel(ctx, r.client, m.ID.ValueString())
	if err != nil {
		return err
	}
	if err := verifyGuildChannel(a, m.ID.ValueString(), m.ServerID.ValueString(), channelTypeNews); err != nil {
		return err
	}
	m.ServerID = types.StringValue(*a.GuildID)
	m.Flags = types.Int64Value(a.Flags)
	m.IsSpoilerChannel = types.BoolValue(a.Flags&channelFlagSpoiler != 0)
	m.DefaultThreadRateLimitPerUser = types.Int64Value(a.DefaultThreadRateLimitPerUser)
	m.Name = types.StringPointerValue(a.Name)
	m.Category = keepClearedText(m.Category, a.ParentID)
	m.Topic = keepClearedText(m.Topic, a.Topic)
	m.NSFW = types.BoolValue(a.NSFW)
	m.Position = types.Int64Value(a.Position)
	m.DefaultAutoArchiveDuration = types.Int64Value(a.DefaultAutoArchiveDuration)
	return applyLivePermissions(&m.Permissions, a.PermissionOverwrites)
}

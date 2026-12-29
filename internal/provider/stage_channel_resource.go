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
	_ resource.Resource                     = (*stageChannelResource)(nil)
	_ resource.ResourceWithConfigure        = (*stageChannelResource)(nil)
	_ resource.ResourceWithImportState      = (*stageChannelResource)(nil)
	_ resource.ResourceWithConfigValidators = (*stageChannelResource)(nil)
)

// NewStageChannelResource returns a new discord_stage_channel resource.
func NewStageChannelResource() resource.Resource {
	return &stageChannelResource{}
}

type stageChannelResource struct {
	client *client.Client
}

type stageChannelResourceModel struct {
	Flags                 types.Int64  `tfsdk:"flags"`
	RateLimitPerUser      types.Int64  `tfsdk:"rate_limit_per_user"`
	NSFW                  types.Bool   `tfsdk:"nsfw"`
	ServerID              types.String `tfsdk:"server_id"`
	ID                    types.String `tfsdk:"id"`
	Name                  types.String `tfsdk:"name"`
	Category              types.String `tfsdk:"category"`
	Position              types.Int64  `tfsdk:"position"`
	Bitrate               types.Int64  `tfsdk:"bitrate"`
	VideoQualityMode      types.Int64  `tfsdk:"video_quality_mode"`
	UserLimit             types.Int64  `tfsdk:"user_limit"`
	RTCRegion             types.String `tfsdk:"rtc_region"`
	SyncPermsWithCategory types.Bool   `tfsdk:"sync_perms_with_category"`
	Permissions           types.Object `tfsdk:"permissions"`
}

func (r *stageChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_stage_channel"
}

func (r *stageChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a stage channel in a Discord guild.",
		Attributes: map[string]schema.Attribute{
			"flags":               channelFlagsAttribute(),
			"rate_limit_per_user": slowmodeAttribute(),
			"nsfw":                schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Whether the stage channel is age-restricted. Omit to keep the current setting."},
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
			"position": schema.Int64Attribute{
				MarkdownDescription: "Sorting position of the channel.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"bitrate": schema.Int64Attribute{
				MarkdownDescription: "Bitrate in bits per second (8000–64000).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64Between(8000, 64000)},
			},
			"video_quality_mode": schema.Int64Attribute{
				MarkdownDescription: "Camera video quality mode (`1` auto, `2` full 720p).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64OneOf(1, 2)},
			},
			"user_limit": schema.Int64Attribute{
				MarkdownDescription: "Maximum number of users (0–10000). Use 0 for no limit.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64Between(0, 10000)},
			},
			"rtc_region": schema.StringAttribute{
				MarkdownDescription: "Voice region ID. Remove the setting or set it to an empty string to return to automatic selection.",
				Optional:            true,
			},
			"sync_perms_with_category": schema.BoolAttribute{
				MarkdownDescription: "When true, the channel's permission overwrites are synced to its parent category on create/update. Conflicts with explicit `discord_channel_permission` overwrites on the same channel.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"permissions": channelPermissionsAttribute(),
		},
	}
}

func (r *stageChannelResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return append(channelPermissionsConfigValidators(), guildChannelValidator{kind: channelTypeStage})
}

func (r *stageChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *stageChannelResource) body(m *stageChannelResourceModel) map[string]any {
	body := map[string]any{"name": m.Name.ValueString(), "type": channelTypeStage}
	if v := m.Category; !v.IsNull() && !v.IsUnknown() {
		body["parent_id"] = nullableText(v)
	}
	if v := m.Position; !v.IsNull() && !v.IsUnknown() {
		body["position"] = v.ValueInt64()
	}
	if v := m.Bitrate; known(v) && v.ValueInt64() != 0 {
		body["bitrate"] = v.ValueInt64()
	}
	// Never send 0: Discord rejects it (valid: 1 auto, 2 full) and a channel that
	// never set this unmarshals the absent field to 0, which would 400 any update
	// (e.g. a rename) of an imported channel.
	if v := m.VideoQualityMode; !v.IsNull() && !v.IsUnknown() && v.ValueInt64() != 0 {
		body["video_quality_mode"] = v.ValueInt64()
	}
	if v := m.UserLimit; !v.IsNull() && !v.IsUnknown() {
		body["user_limit"] = v.ValueInt64()
	}
	if v := m.RTCRegion; !v.IsNull() && !v.IsUnknown() {
		body["rtc_region"] = nullableText(v)
	}
	if known(m.RateLimitPerUser) {
		body["rate_limit_per_user"] = m.RateLimitPerUser.ValueInt64()
	}
	if known(m.NSFW) {
		body["nsfw"] = m.NSFW.ValueBool()
	}
	return body
}

func (r *stageChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan stageChannelResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := r.body(&plan)
	setChannelFlags(ctx, r.client, "", req.Config, body, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || setPermissionOverwrites(body, plan.Permissions, &resp.Diagnostics) {
		return
	}
	var created channelAttributes
	if err := r.client.Write(ctx, "POST", guildChannelsPath(plan.ServerID.ValueString()), body, &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord stage channel", err.Error())
		return
	}
	if !rememberChannel(ctx, resp, created, plan.ServerID, channelTypeStage) {
		return
	}
	plan.ID = types.StringValue(created.ID)

	if plan.SyncPermsWithCategory.ValueBool() && !plan.Category.IsNull() {
		if err := syncPermsWithCategory(ctx, r.client, created.ID, plan.Category.ValueString()); err != nil {
			resp.Diagnostics.AddError("Unable to sync channel permissions with category", err.Error())
			return
		}
	}

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read channel after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *stageChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state stageChannelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord stage channel", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *stageChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan stageChannelResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := r.body(&plan)
	prepareChannelUpdate(ctx, r.client, req, plan.ID.ValueString(), body, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || setPermissionOverwrites(body, plan.Permissions, &resp.Diagnostics) {
		return
	}
	if err := r.client.Write(ctx, "PATCH", channelPath(plan.ID.ValueString()), body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to update Discord stage channel", err.Error())
		return
	}
	if plan.SyncPermsWithCategory.ValueBool() && !plan.Category.IsNull() {
		if err := syncPermsWithCategory(ctx, r.client, plan.ID.ValueString(), plan.Category.ValueString()); err != nil {
			resp.Diagnostics.AddError("Unable to sync channel permissions with category", err.Error())
			return
		}
	}

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read channel after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *stageChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state stageChannelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, channelPath(state.ID.ValueString())); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord stage channel", err.Error())
	}
}

// ImportState accepts the channel id; server_id is recovered from the channel.
func (r *stageChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importGuildChannel(ctx, req, resp)
}

func (r *stageChannelResource) readInto(ctx context.Context, m *stageChannelResourceModel) error {
	a, err := readChannel(ctx, r.client, m.ID.ValueString())
	if err != nil {
		return err
	}
	if err := verifyGuildChannel(a, m.ID.ValueString(), m.ServerID.ValueString(), channelTypeStage); err != nil {
		return err
	}
	m.ServerID = types.StringValue(*a.GuildID)
	m.Flags = types.Int64Value(a.Flags)
	m.RateLimitPerUser = types.Int64Value(a.RateLimitPerUser)
	m.NSFW = types.BoolValue(a.NSFW)
	m.Name = types.StringPointerValue(a.Name)
	m.Category = keepClearedText(m.Category, a.ParentID)
	m.Position = types.Int64Value(a.Position)
	m.Bitrate = types.Int64Value(a.Bitrate)
	m.VideoQualityMode = types.Int64Value(a.VideoQualityMode)
	m.UserLimit = types.Int64Value(a.UserLimit)
	m.RTCRegion = keepClearedText(m.RTCRegion, a.RTCRegion)
	return applyLivePermissions(&m.Permissions, a.PermissionOverwrites)
}

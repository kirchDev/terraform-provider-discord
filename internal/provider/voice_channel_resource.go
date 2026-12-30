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
	_ resource.Resource                     = (*voiceChannelResource)(nil)
	_ resource.ResourceWithConfigure        = (*voiceChannelResource)(nil)
	_ resource.ResourceWithImportState      = (*voiceChannelResource)(nil)
	_ resource.ResourceWithConfigValidators = (*voiceChannelResource)(nil)
)

// NewVoiceChannelResource returns a new discord_voice_channel resource.
func NewVoiceChannelResource() resource.Resource {
	return &voiceChannelResource{}
}

type voiceChannelResource struct {
	client *client.Client
}

type voiceChannelResourceModel struct {
	Status                types.String `tfsdk:"status"`
	Flags                 types.Int64  `tfsdk:"flags"`
	IsSpoilerChannel      types.Bool   `tfsdk:"is_spoiler_channel"`
	RateLimitPerUser      types.Int64  `tfsdk:"rate_limit_per_user"`
	ServerID              types.String `tfsdk:"server_id"`
	ID                    types.String `tfsdk:"id"`
	Name                  types.String `tfsdk:"name"`
	Category              types.String `tfsdk:"category"`
	Position              types.Int64  `tfsdk:"position"`
	Bitrate               types.Int64  `tfsdk:"bitrate"`
	VideoQualityMode      types.Int64  `tfsdk:"video_quality_mode"`
	UserLimit             types.Int64  `tfsdk:"user_limit"`
	RTCRegion             types.String `tfsdk:"rtc_region"`
	NSFW                  types.Bool   `tfsdk:"nsfw"`
	SyncPermsWithCategory types.Bool   `tfsdk:"sync_perms_with_category"`
	Permissions           types.Object `tfsdk:"permissions"`
}

func (r *voiceChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_voice_channel"
}

func (r *voiceChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a voice channel in a Discord guild.",
		Attributes: map[string]schema.Attribute{
			"flags":               channelFlagsAttribute(),
			"status":              schema.StringAttribute{Optional: true, MarkdownDescription: "[Voice channel status](https://docs.discord.com/developers/resources/channel#set-voice-channel-status), up to 500 characters. Requires SET_VOICE_CHANNEL_STATUS and MANAGE_CHANNELS when disconnected. Discord does not return the status in REST reads. Changes are sent on create or when the value changes. An empty string clears the status. Omit to stop managing it."},
			"is_spoiler_channel":  spoilerChannelAttribute(),
			"rate_limit_per_user": slowmodeAttribute(),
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
				MarkdownDescription: "Bitrate in bits per second (8000–384000). The guild boost level can impose a lower maximum.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64Between(8000, 384000)},
			},
			"video_quality_mode": schema.Int64Attribute{
				MarkdownDescription: "Camera video quality mode (`1` auto, `2` full 720p).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64OneOf(1, 2)},
			},
			"user_limit": schema.Int64Attribute{
				MarkdownDescription: "Maximum number of users (0–99). Use 0 for no limit.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64Between(0, 99)},
			},
			"rtc_region": schema.StringAttribute{
				MarkdownDescription: "Voice region ID. Remove the setting or set it to an empty string to return to automatic selection.",
				Optional:            true,
			},
			"nsfw": schema.BoolAttribute{
				MarkdownDescription: "Whether the channel is age-restricted.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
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

func (r *voiceChannelResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return append(channelPermissionsConfigValidators(), guildChannelValidator{kind: channelTypeVoice})
}

func (r *voiceChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *voiceChannelResource) body(m *voiceChannelResourceModel) map[string]any {
	body := map[string]any{"name": m.Name.ValueString(), "type": channelTypeVoice}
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
	if v := m.NSFW; !v.IsNull() && !v.IsUnknown() {
		body["nsfw"] = v.ValueBool()
	}
	if known(m.RateLimitPerUser) {
		body["rate_limit_per_user"] = m.RateLimitPerUser.ValueInt64()
	}
	return body
}

func (r *voiceChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan voiceChannelResourceModel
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
		resp.Diagnostics.AddError("Unable to create Discord voice channel", err.Error())
		return
	}
	if !rememberConfirmedChannel(ctx, r.client, resp, created, typeReported, plan.ServerID, channelTypeVoice) {
		return
	}
	plan.ID = types.StringValue(created.ID)

	if plan.SyncPermsWithCategory.ValueBool() && !plan.Category.IsNull() {
		if err := syncPermsWithCategory(ctx, r.client, created.ID, plan.Category.ValueString(), plan.ServerID.ValueString()); err != nil {
			categorySyncFailed(ctx, &resp.State, &resp.Diagnostics, err)
			return
		}
	}

	if err := r.setStatus(ctx, plan, types.StringNull()); err != nil {
		resp.Diagnostics.AddError("Unable to set voice channel status", voiceStatusCreateError(err))
		return
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read channel after create", channelReadAfterCreateError(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *voiceChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state voiceChannelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord voice channel", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *voiceChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan voiceChannelResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var prior voiceChannelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := r.body(&plan)
	if onlyVoiceStatusChanged(prior, plan) {
		// The separate status PUT must also wait for any flag checks.
		setChannelUpdateFlags(ctx, r.client, req, plan.ID.ValueString(), body, nil, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	} else {
		current := prepareChannelOverwrites(ctx, r.client, req, resp, body, plan.Permissions)
		prepareChannelUpdate(ctx, r.client, req, plan.ID.ValueString(), body, current, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		if len(body) != 0 {
			if err := r.client.Write(ctx, "PATCH", channelPath(plan.ID.ValueString()), body, nil); err != nil {
				resp.Diagnostics.AddError("Unable to update Discord voice channel", err.Error())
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
	}
	if err := r.setStatus(ctx, plan, prior.Status); err != nil {
		resp.Diagnostics.AddError("Unable to update voice channel status", err.Error())
		return
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read channel after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	keepPlannedPosition(ctx, req, resp)
}

func (r *voiceChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state voiceChannelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, channelPath(state.ID.ValueString())); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord voice channel", err.Error())
	}
}

// ImportState accepts the channel id; server_id is recovered from the channel.
func (r *voiceChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importGuildChannel(ctx, req, resp)
}

func (r *voiceChannelResource) readInto(ctx context.Context, m *voiceChannelResourceModel) error {
	a, err := readChannel(ctx, r.client, m.ID.ValueString())
	if err != nil {
		return err
	}
	if err := verifyGuildChannel(a, m.ID.ValueString(), m.ServerID.ValueString(), channelTypeVoice); err != nil {
		return err
	}
	m.ServerID = types.StringValue(*a.GuildID)
	m.Flags = types.Int64Value(a.Flags)
	m.IsSpoilerChannel = types.BoolValue(a.Flags&channelFlagSpoiler != 0)
	m.RateLimitPerUser = types.Int64Value(a.RateLimitPerUser)
	m.Name = types.StringPointerValue(a.Name)
	m.Category = keepClearedText(m.Category, a.ParentID)
	m.Position = types.Int64Value(a.Position)
	m.Bitrate = types.Int64Value(a.Bitrate)
	m.VideoQualityMode = types.Int64Value(a.VideoQualityMode)
	m.UserLimit = types.Int64Value(a.UserLimit)
	m.RTCRegion = keepClearedText(m.RTCRegion, a.RTCRegion)
	m.NSFW = types.BoolValue(a.NSFW)
	return applyLivePermissions(&m.Permissions, a.PermissionOverwrites)
}

// A connected bot can set status without MANAGE_CHANNELS. Do not send a
// second channel edit or replay permission synchronization for that change.
func onlyVoiceStatusChanged(old, plan voiceChannelResourceModel) bool {
	if plan.Status.Equal(old.Status) {
		return false
	}
	return plan.Name.Equal(old.Name) && plan.Category.Equal(old.Category) && plan.RTCRegion.Equal(old.RTCRegion) &&
		plan.NSFW.Equal(old.NSFW) && plan.SyncPermsWithCategory.Equal(old.SyncPermsWithCategory) && plan.Permissions.Equal(old.Permissions) &&
		(!known(plan.IsSpoilerChannel) || plan.IsSpoilerChannel.Equal(old.IsSpoilerChannel)) &&
		(!known(plan.Position) || plan.Position.Equal(old.Position)) && (!known(plan.Bitrate) || plan.Bitrate.Equal(old.Bitrate)) &&
		(!known(plan.VideoQualityMode) || plan.VideoQualityMode.Equal(old.VideoQualityMode)) &&
		(!known(plan.UserLimit) || plan.UserLimit.Equal(old.UserLimit)) && (!known(plan.RateLimitPerUser) || plan.RateLimitPerUser.Equal(old.RateLimitPerUser))
}

func (r *voiceChannelResource) setStatus(ctx context.Context, m voiceChannelResourceModel, prior types.String) error {
	if !known(m.Status) || m.Status.Equal(prior) {
		return nil
	}
	return r.client.Write(ctx, "PUT", channelPath(m.ID.ValueString())+"/voice-status", map[string]any{"status": nullableText(m.Status)}, nil)
}

func voiceStatusCreateError(err error) string {
	detail := "Could not confirm the voice channel status."
	if status := channelCreateHTTPStatus(err); status != "" {
		detail = "Discord returned " + status + " when setting the voice channel status."
	}
	return detail + " The channel ID was saved. Check the current voice status and bot permissions in Discord."
}

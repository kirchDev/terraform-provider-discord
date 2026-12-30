package provider

import (
	"context"
	"fmt"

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

var (
	_ resource.Resource                   = (*stageInstanceResource)(nil)
	_ resource.ResourceWithConfigure      = (*stageInstanceResource)(nil)
	_ resource.ResourceWithImportState    = (*stageInstanceResource)(nil)
	_ resource.ResourceWithValidateConfig = (*stageInstanceResource)(nil)
)

// NewStageInstanceResource returns a new discord_stage_instance resource.
func NewStageInstanceResource() resource.Resource {
	return &stageInstanceResource{}
}

type stageInstanceResource struct {
	client *client.Client
}

// stageInstanceAttributes mirrors a Discord stage instance object. A stage
// instance is a live stage tied to a stage channel and is addressed by the
// stage channel's id (not its own id).
type stageInstanceAttributes struct {
	ID                    string  `json:"id"`
	GuildID               string  `json:"guild_id"`
	ChannelID             string  `json:"channel_id"`
	Topic                 string  `json:"topic"`
	PrivacyLevel          int64   `json:"privacy_level"`
	GuildScheduledEventID *string `json:"guild_scheduled_event_id"`
	DiscoverableDisabled  *bool   `json:"discoverable_disabled"`
}

type stageInstanceResourceModel struct {
	ChannelID             types.String `tfsdk:"channel_id"`
	ID                    types.String `tfsdk:"id"`
	ServerID              types.String `tfsdk:"server_id"`
	Topic                 types.String `tfsdk:"topic"`
	PrivacyLevel          types.Int64  `tfsdk:"privacy_level"`
	GuildScheduledEventID types.String `tfsdk:"guild_scheduled_event_id"`
	SendStartNotification types.Bool   `tfsdk:"send_start_notification"`
	DiscoverableDisabled  types.Bool   `tfsdk:"discoverable_disabled"`
}

func (r *stageInstanceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_stage_instance"
}

func (r *stageInstanceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a live stage on a Discord stage channel. The bot needs `MANAGE_CHANNELS`, `MUTE_MEMBERS` and `MOVE_MEMBERS` in the channel. " +
			"Discord closes stages without speakers after a few minutes. A subsequent apply can start the stage again and notify `@everyone` again when `send_start_notification = true`. Import by stage channel ID.",
		Attributes: map[string]schema.Attribute{
			"channel_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the stage channel the stage instance lives on.",
				Required:            true,
				Validators:          []validator.String{snowflakeValidator{}},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the stage instance.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"server_id": schema.StringAttribute{MarkdownDescription: "Snowflake ID of the guild.", Computed: true},
			"topic": schema.StringAttribute{
				MarkdownDescription: "Headline shown to listeners (1–120 characters).",
				Required:            true,
			},
			"privacy_level": schema.Int64Attribute{
				MarkdownDescription: "Guild-only visibility (`2`) is the default. Discord deprecated public stages (`1`).",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(2),
				Validators:          []validator.Int64{int64OneOf(1, 2)},
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"guild_scheduled_event_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the scheduled event to associate at creation. Setting a different ID replaces the live stage. Omit to keep an existing association.",
				Optional:            true, Computed: true,
				Validators:    []validator.String{snowflakeValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured()},
			},
			"send_start_notification": schema.BoolAttribute{
				MarkdownDescription: "When true, request an `@everyone` notification on every creation, including recreation after Discord automatically closes an empty stage. Requires `MENTION_EVERYONE`. Changes take effect on the next creation and do not restart a live stage. Discord does not return this setting on import.",
				Optional:            true,
			},
			"discoverable_disabled": schema.BoolAttribute{
				MarkdownDescription: "Whether Stage Discovery is disabled. Discord has deprecated this field and may omit it.",
				Computed:            true,
			},
		},
	}
}

func (r *stageInstanceResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config stageInstanceResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateEventText(&resp.Diagnostics, "topic", config.Topic, 120)
	if config.SendStartNotification.ValueBool() {
		resp.Diagnostics.AddAttributeWarning(path.Root("send_start_notification"), "Repeated @everyone notifications",
			"With MENTION_EVERYONE, each stage creation can notify @everyone. Discord automatically closes stages without speakers. A later apply can recreate the stage and notify everyone again. Set send_start_notification to false to avoid repeated notifications.")
	}
	if config.PrivacyLevel.ValueInt64() == 1 {
		resp.Diagnostics.AddAttributeWarning(path.Root("privacy_level"), "Public stages are deprecated", "Discord deprecated privacy_level = 1. Use 2 for a guild-only stage or omit privacy_level.")
	}
}

func (r *stageInstanceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *stageInstanceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan stageInstanceResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{
		"channel_id":    plan.ChannelID.ValueString(),
		"topic":         plan.Topic.ValueString(),
		"privacy_level": plan.PrivacyLevel.ValueInt64(),
	}
	if id := plan.GuildScheduledEventID; known(id) {
		body["guild_scheduled_event_id"] = id.ValueString()
	}
	if notify := plan.SendStartNotification; known(notify) {
		body["send_start_notification"] = notify.ValueBool()
	}
	var created stageInstanceAttributes
	if err := r.client.Write(ctx, "POST", "/stage-instances", body, &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord stage instance", err.Error())
		return
	}
	if !validSnowflake(created.ID) {
		resp.Diagnostics.AddError("Unable to identify Discord stage instance", "Discord returned no valid stage instance ID.")
		return
	}
	plan.refresh(created)

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		resp.Diagnostics.AddError("Unable to read stage instance after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *stageInstanceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state stageInstanceResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord stage instance", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *stageInstanceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state stageInstanceResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state); err != nil {
		resp.Diagnostics.AddError("Unable to confirm the live stage before update", err.Error())
		return
	}
	body := map[string]any{}
	if !plan.Topic.Equal(state.Topic) {
		body["topic"] = plan.Topic.ValueString()
	}
	if !plan.PrivacyLevel.Equal(state.PrivacyLevel) {
		body["privacy_level"] = plan.PrivacyLevel.ValueInt64()
	}
	if len(body) == 0 {
		state.SendStartNotification = plan.SendStartNotification
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}
	if err := r.client.Write(ctx, "PATCH", "/stage-instances/"+plan.ChannelID.ValueString(), body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to update Discord stage instance", err.Error())
		return
	}

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read stage instance after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *stageInstanceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state stageInstanceResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A stage can auto-close between refresh and destroy. Never end a
	// different instance that has since started on this channel.
	if err := r.readInto(ctx, &state); err != nil {
		if !notFound(err) {
			resp.Diagnostics.AddError("Unable to confirm the live stage before deletion", err.Error())
		}
		return
	}
	if err := r.client.Delete(ctx, "/stage-instances/"+state.ChannelID.ValueString()); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord stage instance", err.Error())
	}
}

// ImportState accepts the stage channel id.
func (r *stageInstanceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected the stage channel's snowflake ID.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("channel_id"), req.ID)...)
}

func getStageInstance(ctx context.Context, c *client.Client, channelID string) (stageInstanceAttributes, error) {
	var a stageInstanceAttributes
	if err := c.Get(ctx, "/stage-instances/"+channelID, &a); err != nil {
		return a, err
	}
	if !validSnowflake(a.ID) || (a.ChannelID != "" && a.ChannelID != channelID) {
		return a, fmt.Errorf("received invalid stage data for channel %s", channelID)
	}
	return a, nil
}

// Reads by channel must still match the stage instance ID we manage.
func (r *stageInstanceResource) readInto(ctx context.Context, m *stageInstanceResourceModel) error {
	a, err := getStageInstance(ctx, r.client, m.ChannelID.ValueString())
	if err != nil {
		return err
	}
	if known(m.ID) && m.ID.ValueString() != a.ID {
		return fmt.Errorf("stage instance %s was replaced by %s on this channel: %w", m.ID.ValueString(), a.ID, errNotInCollection)
	}
	m.refresh(a)
	return nil
}

func (m *stageInstanceResourceModel) refresh(a stageInstanceAttributes) {
	m.ID = types.StringValue(a.ID)
	m.ServerID = types.StringValue(a.GuildID)
	m.Topic = types.StringValue(a.Topic)
	m.PrivacyLevel = types.Int64Value(a.PrivacyLevel)
	m.GuildScheduledEventID = types.StringPointerValue(a.GuildScheduledEventID)
	m.DiscoverableDisabled = types.BoolPointerValue(a.DiscoverableDisabled)
}

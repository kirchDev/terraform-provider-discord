package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// --- Manages a guild scheduled event. Events live under
// /guilds/{server_id}/scheduled-events. For external events the venue is carried
// in the nested entity_metadata.location; stage/voice events use channel_id. ---

var (
	_ resource.Resource                   = (*scheduledEventResource)(nil)
	_ resource.ResourceWithConfigure      = (*scheduledEventResource)(nil)
	_ resource.ResourceWithImportState    = (*scheduledEventResource)(nil)
	_ resource.ResourceWithValidateConfig = (*scheduledEventResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*scheduledEventResource)(nil)
)

// NewScheduledEventResource returns a new discord_scheduled_event resource.
func NewScheduledEventResource() resource.Resource {
	return &scheduledEventResource{}
}

type scheduledEventResource struct {
	client *client.Client
}

type scheduledEventResourceModel struct {
	ServerID            types.String `tfsdk:"server_id"`
	ImageDataURI        types.String `tfsdk:"image_data_uri"`
	ClearRecurrenceRule types.Bool   `tfsdk:"clear_recurrence_rule"`
	CurrentStartTime    types.String `tfsdk:"current_start_time"`
	CurrentEndTime      types.String `tfsdk:"current_end_time"`
	scheduledEventFields
}

func (r *scheduledEventResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scheduled_event"
}

func (r *scheduledEventResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a scheduled event within a Discord guild. Creation requires `CREATE_EVENTS`. " +
			"Voice events also need `VIEW_CHANNEL` and `CONNECT`. Stage events require `MANAGE_CHANNELS`, `MUTE_MEMBERS` and `MOVE_MEMBERS`. " +
			"To edit or delete another user's event, the bot needs `MANAGE_EVENTS`. Import with `server_id/event_id`. " +
			"If Discord stops returning a completed or canceled event, or a one-time event whose end (start if no end was set) has passed, the provider warns and keeps its last state to avoid automatic recreation. Remove it from configuration or explicitly replace it to schedule a new event.",
		Attributes: map[string]schema.Attribute{
			"server_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the guild.",
				Validators:          []validator.String{snowflakeValidator{}},
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the scheduled event.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the event (1–100 characters).",
				Required:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description of the event (1–1000 characters).",
				Optional:            true,
			},
			"scheduled_start_time": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 start time. Include a time zone. Legacy local timestamps are sent unchanged and may be rejected or interpreted differently by Discord. " +
					"For a series, keep the configured occurrence as a reference. The provider compares dates in the fixed offset of the rule's `start`. A later matching occurrence under the same rule does not reset the schedule. A manual move to an identical occurrence is indistinguishable from normal progression.",
				Required: true,
			},
			"scheduled_end_time": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 end time. Required for external events. For a series, specify the end of the same reference occurrence as `scheduled_start_time`.",
				Optional:            true,
			},
			"current_start_time": schema.StringAttribute{MarkdownDescription: "Latest start timestamp reported by Discord, including when a series advances.", Computed: true},
			"current_end_time":   schema.StringAttribute{MarkdownDescription: "Latest end timestamp reported by Discord, if set.", Computed: true},
			"privacy_level": schema.Int64Attribute{
				MarkdownDescription: "Privacy level of the event (2 = guild only).",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(2),
				Validators:          []validator.Int64{int64OneOf(2)},
			},
			"entity_type": schema.Int64Attribute{
				MarkdownDescription: "Host type. Use `1` for a stage, `2` for a voice channel or `3` for an external location.",
				Required:            true,
				Validators:          []validator.Int64{int64OneOf(1, 2, 3)},
			},
			"channel_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the hosting channel. Required for voice and stage events. Omit for external events.",
				Validators:          []validator.String{snowflakeValidator{}},
				Optional:            true,
			},
			"location": schema.StringAttribute{
				MarkdownDescription: "Location (1–100 characters). External events require `entity_metadata.location`. For voice and stage events this legacy argument is ignored and retained in state.",
				Optional:            true,
			},
			"recurrence_rule_json": schema.StringAttribute{
				MarkdownDescription: "Discord [recurrence rule](https://docs.discord.com/developers/resources/guild-scheduled-event#guild-scheduled-event-recurrence-rule-object) as a JSON object. " +
					"Include `start` and `frequency` (`0` yearly, `1` monthly, `2` weekly, `3` daily). The default `interval` is 1. Weekly events also allow 2. " +
					"Discord reserves `end`, `count` and `by_year_day`. Omit to keep the current recurrence, including after import. Set `clear_recurrence_rule = true` to remove it.",
				Optional: true, Computed: true,
			},
			"clear_recurrence_rule": schema.BoolAttribute{
				MarkdownDescription: "Explicitly remove the series rule, leaving a single event. Omit `recurrence_rule_json` when true. If the series has advanced, set the start and end to the desired single occurrence, such as the dates in `current_start_time` and `current_end_time`. This setting is local to the configuration.",
				Optional:            true,
			},
			"image_data_uri": schema.StringAttribute{
				MarkdownDescription: "Base64 cover image data URI, for example from `discord_local_image`. Discord only returns the image hash. Removing a configured image clears it.",
				Optional:            true,
			},
			"image_hash": schema.StringAttribute{MarkdownDescription: "Current cover image hash.", Computed: true},
			"creator_id": schema.StringAttribute{MarkdownDescription: "Snowflake ID of the user who created the event, if available.", Computed: true},
			"entity_id":  schema.StringAttribute{MarkdownDescription: "Snowflake ID of the associated hosting entity, if available.", Computed: true},
			"user_count": schema.Int64Attribute{MarkdownDescription: "Subscriber count returned by Discord, if available.", Computed: true},
			"status": schema.Int64Attribute{
				MarkdownDescription: "Omit to follow automatic status changes. Discord starts new events as scheduled (`1`). " +
					"A scheduled event can become active (`2`) or canceled (`4`). Only active events can become completed (`3`). " +
					"Completed and canceled events cannot change status. An explicit `2` or `4` on creation triggers an immediate update.",
				Optional: true, Computed: true,
				Validators: []validator.Int64{int64OneOf(1, 2, 3, 4)},
			},
		},
	}
}

func (r *scheduledEventResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *scheduledEventResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config scheduledEventResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	config.validate(&resp.Diagnostics)
	config.validateRule(&resp.Diagnostics)
	if config.ClearRecurrenceRule.ValueBool() && known(config.RecurrenceRuleJSON) {
		resp.Diagnostics.AddAttributeError(path.Root("clear_recurrence_rule"), "Conflicting recurrence settings", "To clear recurrence, remove recurrence_rule_json and set clear_recurrence_rule to true.")
	}
}

func (m scheduledEventResourceModel) validate(diags *diag.Diagnostics) {
	validateEventText(diags, "name", m.Name, 100)
	validateEventText(diags, "description", m.Description, 1000)
	validateScheduledEventTimes(diags, m.ScheduledStartTime, m.ScheduledEndTime)
	switch m.EntityType.ValueInt64() {
	case 1, 2:
		if m.ChannelID.IsNull() {
			diags.AddAttributeError(path.Root("channel_id"), "Missing event channel", "Stage and voice events require channel_id.")
		}
		if known(m.Location) {
			diags.AddAttributeWarning(path.Root("location"), "Ignored event location", "Discord uses the channel as the location of stage and voice events. This legacy value stays in state and is not sent to Discord. Remove location for these event types.")
		}
	case 3:
		validateEventText(diags, "location", m.Location, 100)
		if known(m.ChannelID) {
			diags.AddAttributeError(path.Root("channel_id"), "Unexpected event channel", "Omit channel_id for external events.")
		}
		if m.Location.IsNull() {
			diags.AddAttributeError(path.Root("location"), "Missing external event location", "External events require location.")
		}
		if m.ScheduledEndTime.IsNull() {
			diags.AddAttributeError(path.Root("scheduled_end_time"), "Missing external event end time", "External events require scheduled_end_time.")
		}
	}
}

func (m scheduledEventResourceModel) validateRule(diags *diag.Diagnostics) {
	if known(m.RecurrenceRuleJSON) {
		if _, err := parseScheduledEventRule([]byte(m.RecurrenceRuleJSON.ValueString())); err != nil {
			diags.AddAttributeError(path.Root("recurrence_rule_json"), "Invalid scheduled event recurrence rule", err.Error())
		}
	}
}

func validateEventTransition(diags *diag.Diagnostics, from int64, to types.Int64) {
	if !known(to) || from == to.ValueInt64() {
		return
	}
	switch {
	case from == 1 && (to.ValueInt64() == 2 || to.ValueInt64() == 4):
		return
	case from == 2 && to.ValueInt64() == 3:
		return
	}
	diags.AddAttributeError(path.Root("status"), "Invalid scheduled event status transition",
		fmt.Sprintf("Discord cannot change status from %d to %d. Valid transitions are 1 to 2, 1 to 4, and 2 to 3. Omit status to follow Discord automatically.", from, to.ValueInt64()))
}

// Status changes belong to PATCH. An omitted status always follows Discord,
// including automatic starts, cancellations and completions.
func (r *scheduledEventResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var config scheduledEventResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	clearRule := config.ClearRecurrenceRule.ValueBool() && config.RecurrenceRuleJSON.IsNull()
	if clearRule {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("recurrence_rule_json"), types.StringNull())...)
	}
	if !known(config.Status) && !clearRule {
		return
	}
	from := int64(1)
	if !req.State.Raw.IsNull() {
		var state scheduledEventResourceModel
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() || !known(config.ServerID) {
			return
		}
		if state.ServerID.Equal(config.ServerID) {
			if clearRule && eventTimesEqual(config.ScheduledStartTime, state.ScheduledStartTime) && state.occurrenceShift(config.ScheduledStartTime) > 0 {
				resp.Diagnostics.AddAttributeError(path.Root("scheduled_start_time"), "Choose a date for the single event",
					"The series has advanced beyond its reference date. When clearing the rule, set scheduled_start_time and any scheduled_end_time to the desired single occurrence, for example the dates shown in current_start_time and current_end_time.")
			}
			if known(state.Status) {
				from = state.Status.ValueInt64()
			}
		}
	}
	validateEventTransition(&resp.Diagnostics, from, config.Status)
}

func (m scheduledEventResourceModel) endpoint() string {
	return scheduledEventPath(m.ServerID.ValueString(), m.ID.ValueString())
}

// An empty prior model builds a POST. PATCH only includes changed fields,
// since replaying the original start time or status can undo Discord's own
// lifecycle changes. Explicit null clears a previously managed value.
func (m scheduledEventResourceModel) body(prior *scheduledEventResourceModel) map[string]any {
	create := prior == nil
	if create {
		prior = &scheduledEventResourceModel{}
	}
	body := map[string]any{}
	if !m.Name.Equal(prior.Name) {
		body["name"] = m.Name.ValueString()
	}
	if !m.PrivacyLevel.Equal(prior.PrivacyLevel) {
		body["privacy_level"] = m.PrivacyLevel.ValueInt64()
	}
	days := prior.occurrenceShift(m.ScheduledStartTime)
	if m.ClearRecurrenceRule.ValueBool() {
		days = 0
	}
	start := shiftEventTime(m.ScheduledStartTime, days)
	if !eventTimesEqual(m.ScheduledStartTime, prior.ScheduledStartTime) && !eventTimesEqual(start, prior.CurrentStartTime) {
		body["scheduled_start_time"] = start.ValueString()
	}
	if !m.Description.Equal(prior.Description) {
		body["description"] = strPtrOrNil(m.Description)
	}
	if !m.ImageDataURI.Equal(prior.ImageDataURI) {
		body["image"] = strPtrOrNil(m.ImageDataURI)
	}
	changedType := !m.EntityType.Equal(prior.EntityType)
	external := m.EntityType.ValueInt64() == 3
	if changedType {
		body["entity_type"] = m.EntityType.ValueInt64()
	}
	// Changing to EXTERNAL requires all three fields together, even
	// when the end time has not changed.
	if !m.ChannelID.Equal(prior.ChannelID) || (!create && changedType) {
		body["channel_id"] = strPtrOrNil(m.ChannelID)
	}
	end := shiftEventTime(m.ScheduledEndTime, days)
	endChanged := !eventTimesEqual(m.ScheduledEndTime, prior.ScheduledEndTime) && (!known(prior.CurrentStartTime) || !eventTimesEqual(end, prior.CurrentEndTime))
	if endChanged || changedType && external {
		body["scheduled_end_time"] = strPtrOrNil(end)
	}
	if external && (!m.Location.Equal(prior.Location) || changedType) {
		body["entity_metadata"] = map[string]string{"location": m.Location.ValueString()}
	} else if changedType && prior.EntityType.ValueInt64() == 3 {
		body["entity_metadata"] = nil
	}
	// A missing rule means unmanaged. Import and a later title edit must
	// never turn a series into a single event.
	if !create && m.ClearRecurrenceRule.ValueBool() && known(prior.RecurrenceRuleJSON) {
		body["recurrence_rule"] = nil
	} else if known(m.RecurrenceRuleJSON) && !m.RecurrenceRuleJSON.Equal(prior.RecurrenceRuleJSON) {
		if !scheduledEventRuleValue(m.RecurrenceRuleJSON, json.RawMessage(prior.RecurrenceRuleJSON.ValueString())).Equal(m.RecurrenceRuleJSON) {
			body["recurrence_rule"] = json.RawMessage(m.RecurrenceRuleJSON.ValueString())
		}
	}
	if !create && known(m.Status) && !m.Status.Equal(prior.Status) {
		body["status"] = m.Status.ValueInt64()
	}
	return body
}

func (r *scheduledEventResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan scheduledEventResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.validate(&resp.Diagnostics)
	plan.validateRule(&resp.Diagnostics)
	validateEventTransition(&resp.Diagnostics, 1, plan.Status)
	if resp.Diagnostics.HasError() {
		return
	}

	var created scheduledEventAttributes
	if err := r.client.Write(ctx, "POST", scheduledEventsPath(plan.ServerID.ValueString()), plan.body(nil), &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord scheduled event", err.Error())
		return
	}
	if !validSnowflake(created.ID) {
		resp.Diagnostics.AddError("Unable to identify Discord scheduled event", "Discord returned no valid event ID.")
		return
	}
	// Save the server-assigned identity even if a subsequent operation fails.
	desired := plan.Status
	plan.ID = types.StringValue(created.ID)
	initial := plan
	initial.refresh(created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &initial)...)
	if resp.Diagnostics.HasError() {
		return
	}
	confirmation := created
	if known(desired) && !desired.Equal(initial.Status) {
		validateEventTransition(&resp.Diagnostics, created.Status, desired)
		if resp.Diagnostics.HasError() {
			return
		}
		confirmation = scheduledEventAttributes{}
		if err := r.client.Write(ctx, "PATCH", plan.endpoint(), map[string]int64{"status": desired.ValueInt64()}, &confirmation); err != nil {
			resp.Diagnostics.AddError("Unable to set the new Discord scheduled event status", err.Error())
			return
		}
	}
	if err := r.readAfterWrite(ctx, &plan, initial, confirmation, &resp.Diagnostics); err != nil {
		resp.Diagnostics.AddError("Unable to read scheduled event after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *scheduledEventResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state scheduledEventResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			if state.keepMissingEvent() {
				warnMissingScheduledEvent(&resp.Diagnostics)
				resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
				return
			}
			if known(state.ScheduledStartTime) {
				resp.Diagnostics.AddWarning("Scheduled event no longer available", "Discord returned 404 for this event. An apply will create a new event if it is still configured.")
			}
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord scheduled event", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *scheduledEventResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state scheduledEventResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.validate(&resp.Diagnostics)
	if !plan.RecurrenceRuleJSON.Equal(state.RecurrenceRuleJSON) {
		plan.validateRule(&resp.Diagnostics)
	}
	if plan.RecurrenceRuleJSON.IsUnknown() {
		plan.RecurrenceRuleJSON = state.RecurrenceRuleJSON
	}
	validateEventTransition(&resp.Diagnostics, state.Status.ValueInt64(), plan.Status)
	if resp.Diagnostics.HasError() {
		return
	}
	var confirmation scheduledEventAttributes
	if body := plan.body(&state); len(body) > 0 {
		if err := r.client.Write(ctx, "PATCH", state.endpoint(), body, &confirmation); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord scheduled event", err.Error())
			return
		}
	}
	if err := r.readAfterWrite(ctx, &plan, state, confirmation, &resp.Diagnostics); err != nil {
		resp.Diagnostics.AddError("Unable to read scheduled event after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func terminalEventStatus(status int64) bool {
	return status == 3 || status == 4
}

func (m scheduledEventResourceModel) keepMissingEvent() bool {
	if terminalEventStatus(m.Status.ValueInt64()) {
		return true
	}
	if !m.RecurrenceRuleJSON.IsNull() {
		return false
	}
	// Prefer the API's explicit offset over a legacy local timestamp.
	if known(m.CurrentStartTime) {
		return eventSchedulePassed(m.CurrentStartTime, m.CurrentEndTime)
	}
	return eventSchedulePassed(m.ScheduledStartTime, m.ScheduledEndTime)
}

func warnMissingScheduledEvent(diags *diag.Diagnostics) {
	diags.AddWarning("Scheduled event no longer available",
		"Discord returned 404 for a completed, canceled or past event. Keeping the last known state to avoid creating it again. Remove the resource from configuration or explicitly replace it to schedule a new event.")
}

// A terminal transition may be the last readable representation of an
// event. Only trust a matching write response and a subsequent 404. Other
// failures and unconfirmed transitions must still surface as errors.
func (r *scheduledEventResource) readAfterWrite(ctx context.Context, plan *scheduledEventResourceModel, prior scheduledEventResourceModel, confirmation scheduledEventAttributes, diags *diag.Diagnostics) error {
	err := r.readInto(ctx, plan)
	if !notFound(err) || !terminalEventStatus(confirmation.Status) || confirmation.ID != plan.ID.ValueString() ||
		confirmation.GuildID != "" && confirmation.GuildID != plan.ServerID.ValueString() ||
		known(plan.Status) && confirmation.Status != plan.Status.ValueInt64() {
		return err
	}
	if confirmation.ScheduledStartTime != "" && confirmation.Name != "" {
		plan.refresh(confirmation)
	} else {
		// A status-only response confirms the transition but does not
		// replace previously observed fields with empty values.
		plan.Status = types.Int64Value(confirmation.Status)
		plan.CurrentStartTime, plan.CurrentEndTime = prior.CurrentStartTime, prior.CurrentEndTime
		plan.UserCount, plan.CreatorID, plan.EntityID, plan.ImageHash = prior.UserCount, prior.CreatorID, prior.EntityID, prior.ImageHash
		if plan.RecurrenceRuleJSON.IsUnknown() {
			plan.RecurrenceRuleJSON = prior.RecurrenceRuleJSON
		}
	}
	warnMissingScheduledEvent(diags)
	return nil
}

func (r *scheduledEventResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state scheduledEventResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, state.endpoint()); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord scheduled event", err.Error())
	}
}

// ImportState accepts "server_id/event_id".
func (r *scheduledEventResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 2 || !validSnowflake(parts[0]) || !validSnowflake(parts[1]) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected \"server_id/event_id\".")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
}

// readInto GETs the scheduled event by id and refreshes its fields.
func (r *scheduledEventResource) readInto(ctx context.Context, m *scheduledEventResourceModel) error {
	event, err := getScheduledEvent(ctx, r.client, m.ServerID.ValueString(), m.ID.ValueString())
	if err != nil {
		return err
	}
	m.refresh(event)
	return nil
}

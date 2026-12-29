package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = (*scheduledEventExceptionResource)(nil)
	_ resource.ResourceWithImportState    = (*scheduledEventExceptionResource)(nil)
	_ resource.ResourceWithValidateConfig = (*scheduledEventExceptionResource)(nil)
)

// NewScheduledEventExceptionResource returns the discord_scheduled_event_exception resource.
func NewScheduledEventExceptionResource() resource.Resource {
	return &scheduledEventExceptionResource{}
}

type scheduledEventExceptionResource struct {
	client *client.Client
}

// Discord returns the overridden times and exception ID. The original start
// time only appears in the create request, so import needs it separately.
type scheduledEventExceptionAttributes struct {
	EventID            string  `json:"event_id"`
	ID                 string  `json:"event_exception_id"`
	ScheduledStartTime *string `json:"scheduled_start_time"`
	ScheduledEndTime   *string `json:"scheduled_end_time"`
	IsCanceled         bool    `json:"is_canceled"`
}

type scheduledEventExceptionModel struct {
	ID                 types.String `tfsdk:"id"`
	ScheduledStartTime types.String `tfsdk:"scheduled_start_time"`
	ScheduledEndTime   types.String `tfsdk:"scheduled_end_time"`
	IsCanceled         types.Bool   `tfsdk:"is_canceled"`
}

type scheduledEventExceptionResourceModel struct {
	ServerID                   types.String `tfsdk:"server_id"`
	EventID                    types.String `tfsdk:"event_id"`
	OriginalScheduledStartTime types.String `tfsdk:"original_scheduled_start_time"`
	scheduledEventExceptionModel
}

func (r *scheduledEventExceptionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scheduled_event_exception"
}

func (r *scheduledEventExceptionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reschedules or cancels one occurrence of a recurring Discord scheduled event. Deleting the exception removes the override. " +
			"Discord lists exception endpoints in the [v10 OpenAPI specification](https://github.com/discord/discord-api-spec/blob/main/specs/openapi.json) only. " +
			"Import with `server_id/event_id/exception_id/original_scheduled_start_time`. Discord does not return the original start time. Supply the same instant as in your configuration using any equivalent RFC 3339 offset. " +
			"If an exception disappears after its overridden end time, or its effective start when no end override exists, the provider warns and keeps its last state to avoid recreating it. Remove it from configuration when no longer needed.",
		Attributes: map[string]schema.Attribute{
			"server_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the guild.", Required: true,
				Validators:    []validator.String{snowflakeValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"event_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the recurring scheduled event.", Required: true,
				Validators:    []validator.String{snowflakeValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID assigned to the exception (`event_exception_id`).", Computed: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"original_scheduled_start_time": schema.StringAttribute{
				MarkdownDescription: "Original RFC 3339 start time of the occurrence. Only a different instant replaces the exception.", Required: true,
				PlanModifiers: []planmodifier.String{exceptionTimeModifier{replace: true}},
			},
			"scheduled_start_time": schema.StringAttribute{
				MarkdownDescription: "New RFC 3339 start time of this occurrence. Omit to use the series schedule.", Optional: true,
				PlanModifiers: []planmodifier.String{exceptionTimeModifier{}},
			},
			"scheduled_end_time": schema.StringAttribute{
				MarkdownDescription: "New RFC 3339 end time of this occurrence. Omit to use the series schedule.", Optional: true,
				PlanModifiers: []planmodifier.String{exceptionTimeModifier{}},
			},
			"is_canceled": schema.BoolAttribute{
				MarkdownDescription: "Cancel this occurrence only. Defaults to `false`.", Optional: true, Computed: true, Default: booldefault.StaticBool(false),
			},
		},
	}
}

// On import, neither the ID's timestamp nor Discord's spelling of the
// overrides has to match the configuration byte for byte.
type exceptionTimeModifier struct{ replace bool }

func (exceptionTimeModifier) Description(context.Context) string {
	return "Keep the prior value for equivalent RFC 3339 instants."
}

func (m exceptionTimeModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m exceptionTimeModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	if eventTimesEqual(req.StateValue, req.PlanValue) {
		resp.PlanValue = req.StateValue
		return
	}
	resp.RequiresReplace = m.replace
}

func (r *scheduledEventExceptionResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	r.client = c
}

func (r *scheduledEventExceptionResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config scheduledEventExceptionResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	original := validateEventTime(&resp.Diagnostics, "original_scheduled_start_time", config.OriginalScheduledStartTime)
	if config.ScheduledStartTime.IsNull() {
		end := validateEventTime(&resp.Diagnostics, "scheduled_end_time", config.ScheduledEndTime)
		if !end.IsZero() && !original.IsZero() && !original.Before(end) {
			resp.Diagnostics.AddAttributeError(path.Root("scheduled_end_time"), "Invalid occurrence duration", "Without a start override, scheduled_end_time must be after original_scheduled_start_time.")
		}
		return
	}
	validateEventTimes(&resp.Diagnostics, config.ScheduledStartTime, config.ScheduledEndTime)
}

func (m scheduledEventExceptionResourceModel) basePath() string {
	return scheduledEventPath(m.ServerID.ValueString(), m.EventID.ValueString()) + "/exceptions"
}

func (m *scheduledEventExceptionModel) refresh(a scheduledEventExceptionAttributes) {
	m.ID = types.StringValue(a.ID)
	m.ScheduledStartTime = eventTimeValue(m.ScheduledStartTime, a.ScheduledStartTime)
	m.ScheduledEndTime = eventTimeValue(m.ScheduledEndTime, a.ScheduledEndTime)
	m.IsCanceled = types.BoolValue(a.IsCanceled)
}

// Both writes return the complete exception. A PATCH must send null for a
// removed override and must never include original_scheduled_start_time.
func (r *scheduledEventExceptionResource) write(ctx context.Context, plan *scheduledEventExceptionResourceModel, prior *scheduledEventExceptionResourceModel) error {
	endpoint := plan.basePath()
	method := "PATCH"
	body := map[string]any{}
	if prior == nil {
		prior = &scheduledEventExceptionResourceModel{}
		method = "POST"
		body["original_scheduled_start_time"] = plan.OriginalScheduledStartTime.ValueString()
	} else {
		endpoint += "/" + plan.ID.ValueString()
	}
	if !prior.IsCanceled.Equal(plan.IsCanceled) {
		body["is_canceled"] = plan.IsCanceled.ValueBool()
	}
	if !eventTimesEqual(prior.ScheduledStartTime, plan.ScheduledStartTime) {
		body["scheduled_start_time"] = strPtrOrNil(plan.ScheduledStartTime)
	}
	if !eventTimesEqual(prior.ScheduledEndTime, plan.ScheduledEndTime) {
		body["scheduled_end_time"] = strPtrOrNil(plan.ScheduledEndTime)
	}
	if len(body) == 0 {
		return nil
	}
	var a scheduledEventExceptionAttributes
	if err := r.client.Write(ctx, method, endpoint, body, &a); err != nil {
		return err
	}
	if !validSnowflake(a.ID) || a.EventID != plan.EventID.ValueString() || (method == "PATCH" && a.ID != plan.ID.ValueString()) {
		return fmt.Errorf("received an unexpected event or exception ID for %s", endpoint)
	}
	plan.refresh(a)
	return nil
}

func (r *scheduledEventExceptionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan scheduledEventExceptionResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan, nil); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord scheduled event exception", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// There is no GET for one exception. The event's required array is the
// authoritative collection. Missing data must not evict an existing resource.
func (r *scheduledEventExceptionResource) readInto(ctx context.Context, state *scheduledEventExceptionResourceModel) error {
	var event scheduledEventAttributes
	if err := r.client.Get(ctx, scheduledEventPath(state.ServerID.ValueString(), state.EventID.ValueString()), &event); err != nil {
		return err
	}
	if event.ID != "" && event.ID != state.EventID.ValueString() || event.GuildID != "" && event.GuildID != state.ServerID.ValueString() {
		return fmt.Errorf("received an unexpected parent event for exception %s", state.ID.ValueString())
	}
	if event.Exceptions == nil {
		return fmt.Errorf("response omitted guild_scheduled_event_exceptions from the scheduled event response")
	}
	for _, exception := range event.Exceptions {
		if exception.EventID != state.EventID.ValueString() || !validSnowflake(exception.ID) {
			return fmt.Errorf("received an invalid exception for scheduled event %s", state.EventID.ValueString())
		}
		if exception.ID == state.ID.ValueString() {
			state.refresh(exception)
			return nil
		}
	}
	return errNotInCollection
}

func (r *scheduledEventExceptionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state scheduledEventExceptionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			// Import has no prior confirmation of this exception.
			if known(state.IsCanceled) {
				start := state.ScheduledStartTime
				if !known(start) {
					start = state.OriginalScheduledStartTime
				}
				if eventSchedulePassed(start, state.ScheduledEndTime) {
					resp.Diagnostics.AddWarning("Past scheduled event exception no longer available", "Discord no longer lists this past occurrence. Keeping the last known state to avoid resubmitting its exception. Remove it from configuration when no longer needed.")
					resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
					return
				}
				resp.Diagnostics.AddWarning("Scheduled event exception no longer available", "Discord no longer lists this exception. An apply will create a new exception if it is still configured.")
			}
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord scheduled event exception", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *scheduledEventExceptionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state scheduledEventExceptionResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan, &state); err != nil {
		resp.Diagnostics.AddError("Unable to update Discord scheduled event exception", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *scheduledEventExceptionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state scheduledEventExceptionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, state.basePath()+"/"+state.ID.ValueString()); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord scheduled event exception", err.Error())
	}
}

func (r *scheduledEventExceptionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 4 || !validSnowflake(parts[0]) || !validSnowflake(parts[1]) || !validSnowflake(parts[2]) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected server_id/event_id/exception_id/original_scheduled_start_time with three Discord snowflake IDs and an RFC 3339 timestamp.")
		return
	}
	if _, err := time.Parse(time.RFC3339, parts[3]); err != nil {
		resp.Diagnostics.AddError("Invalid original start time", "The last component of the import ID must be the occurrence's original RFC 3339 start time.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("event_id"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[2])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("original_scheduled_start_time"), parts[3])...)
}

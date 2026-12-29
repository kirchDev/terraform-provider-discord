package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSourceWithConfigure = (*scheduledEventDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*scheduledEventsDataSource)(nil)
)

// NewScheduledEventDataSource returns the discord_scheduled_event data source.
func NewScheduledEventDataSource() datasource.DataSource {
	return &scheduledEventDataSource{}
}

// NewScheduledEventsDataSource returns the discord_scheduled_events data source.
func NewScheduledEventsDataSource() datasource.DataSource {
	return &scheduledEventsDataSource{}
}

type scheduledEventDataSource struct{ scheduledEventReader }
type scheduledEventsDataSource struct{ scheduledEventReader }

type scheduledEventView struct {
	scheduledEventFields
	UserRSVP   types.Int64 `tfsdk:"user_rsvp"`
	Exceptions types.List  `tfsdk:"exceptions"`
}

type scheduledEventDataSourceModel struct {
	ServerID types.String `tfsdk:"server_id"`
	EventID  types.String `tfsdk:"event_id"`
	scheduledEventView
}

type scheduledEventsDataSourceModel struct {
	ServerID types.String `tfsdk:"server_id"`
	Events   types.List   `tfsdk:"events"`
}

func (d *scheduledEventDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scheduled_event"
}

func (d *scheduledEventsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scheduled_events"
}

func scheduledEventExceptionObject() schema.NestedAttributeObject {
	return schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
		"id":                   schema.StringAttribute{MarkdownDescription: "Snowflake ID of the exception.", Computed: true},
		"scheduled_start_time": schema.StringAttribute{MarkdownDescription: "Overridden start time, if any.", Computed: true},
		"scheduled_end_time":   schema.StringAttribute{MarkdownDescription: "Overridden end time, if any.", Computed: true},
		"is_canceled":          schema.BoolAttribute{MarkdownDescription: "Whether this occurrence is canceled.", Computed: true},
	}}
}

func scheduledEventObject() schema.NestedAttributeObject {
	return schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
		"id":                   schema.StringAttribute{MarkdownDescription: "Snowflake ID of the scheduled event.", Computed: true},
		"name":                 schema.StringAttribute{MarkdownDescription: "Name of the scheduled event.", Computed: true},
		"description":          schema.StringAttribute{MarkdownDescription: "Event description, if set.", Computed: true},
		"scheduled_start_time": schema.StringAttribute{MarkdownDescription: "Scheduled start time in ISO 8601 format.", Computed: true},
		"scheduled_end_time":   schema.StringAttribute{MarkdownDescription: "Scheduled end time in ISO 8601 format, if set.", Computed: true},
		"privacy_level":        schema.Int64Attribute{MarkdownDescription: "Visibility of the event. `2` means guild only.", Computed: true},
		"entity_type":          schema.Int64Attribute{MarkdownDescription: "Host type. `1` is a stage, `2` a voice channel and `3` an external location.", Computed: true},
		"entity_id":            schema.StringAttribute{MarkdownDescription: "Snowflake ID of the hosting entity, if present.", Computed: true},
		"channel_id":           schema.StringAttribute{MarkdownDescription: "Snowflake ID of the hosting channel, if present.", Computed: true},
		"creator_id":           schema.StringAttribute{MarkdownDescription: "Snowflake ID of the creator, if available.", Computed: true},
		"location":             schema.StringAttribute{MarkdownDescription: "Location of an external event.", Computed: true},
		"recurrence_rule_json": schema.StringAttribute{MarkdownDescription: "Recurrence rule as JSON, or null for a one-time event.", Computed: true},
		"image_hash":           schema.StringAttribute{MarkdownDescription: "Cover image hash, if set.", Computed: true},
		"status":               schema.Int64Attribute{MarkdownDescription: "Event status. `1` is scheduled, `2` active, `3` completed and `4` canceled.", Computed: true},
		"user_count":           schema.Int64Attribute{MarkdownDescription: "Number of subscribers, when returned by Discord.", Computed: true},
		"user_rsvp":            schema.Int64Attribute{MarkdownDescription: "Current user's RSVP, if returned. `0` means uninterested and `1` means interested.", Computed: true},
		"exceptions":           schema.ListNestedAttribute{MarkdownDescription: "Overrides for individual occurrences, or null if Discord omitted the collection.", Computed: true, NestedObject: scheduledEventExceptionObject()},
	}}
}

func (d *scheduledEventDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := scheduledEventObject().Attributes
	attrs["server_id"] = lookupID("guild")
	attrs["event_id"] = lookupID("scheduled event to fetch")
	resp.Schema = schema.Schema{MarkdownDescription: "Fetches one Discord scheduled event, including its subscriber count and recurrence exceptions.", Attributes: attrs}
}

func (d *scheduledEventsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists scheduled events visible to the bot in a Discord guild, including subscriber counts and recurrence exceptions.",
		Attributes: map[string]schema.Attribute{
			"server_id": lookupID("guild"),
			"events":    schema.ListNestedAttribute{MarkdownDescription: "Scheduled events returned by Discord.", Computed: true, NestedObject: scheduledEventObject()},
		},
	}
}

func (m *scheduledEventView) read(ctx context.Context, event scheduledEventAttributes) diag.Diagnostics {
	m.refresh(event)
	if event.UserRSVP != nil {
		m.UserRSVP = types.Int64PointerValue(event.UserRSVP.Response)
	}
	if event.Exceptions == nil {
		m.Exceptions = types.ListNull(scheduledEventExceptionObject().Type())
		return nil
	}
	exceptions := make([]scheduledEventExceptionModel, len(event.Exceptions))
	for i, exception := range event.Exceptions {
		exceptions[i].refresh(exception)
	}
	list, diags := types.ListValueFrom(ctx, scheduledEventExceptionObject().Type(), exceptions)
	m.Exceptions = list
	return diags
}

func (d *scheduledEventDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data scheduledEventDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	event, err := getScheduledEvent(ctx, d.client, data.ServerID.ValueString(), data.EventID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Discord scheduled event", err.Error())
		return
	}
	resp.Diagnostics.Append(data.read(ctx, event)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

func (d *scheduledEventsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data scheduledEventsDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var events []scheduledEventAttributes
	if err := d.client.Get(ctx, scheduledEventsPath(data.ServerID.ValueString())+"?with_user_count=true", &events); err != nil {
		resp.Diagnostics.AddError("Unable to read Discord scheduled events", err.Error())
		return
	}
	models := make([]scheduledEventView, len(events))
	for i, event := range events {
		if !validSnowflake(event.ID) || event.GuildID != "" && event.GuildID != data.ServerID.ValueString() {
			resp.Diagnostics.AddError("Unexpected Discord scheduled event", "The response contained a missing event ID or an event from another guild.")
			return
		}
		resp.Diagnostics.Append(models[i].read(ctx, event)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	list, diags := types.ListValueFrom(ctx, scheduledEventObject().Type(), models)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.Events = list
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

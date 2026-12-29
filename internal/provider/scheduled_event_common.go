package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func scheduledEventsPath(serverID string) string {
	return "/guilds/" + serverID + "/scheduled-events"
}

func scheduledEventPath(serverID, eventID string) string {
	return scheduledEventsPath(serverID) + "/" + eventID
}

type scheduledEventAttributes struct {
	ID                 string  `json:"id"`
	GuildID            string  `json:"guild_id"`
	Name               string  `json:"name"`
	Description        *string `json:"description"`
	ScheduledStartTime string  `json:"scheduled_start_time"`
	ScheduledEndTime   *string `json:"scheduled_end_time"`
	PrivacyLevel       int64   `json:"privacy_level"`
	EntityType         int64   `json:"entity_type"`
	EntityID           *string `json:"entity_id"`
	ChannelID          *string `json:"channel_id"`
	CreatorID          *string `json:"creator_id"`
	Status             int64   `json:"status"`
	Image              *string `json:"image"`
	EntityMetadata     *struct {
		Location *string `json:"location"`
	} `json:"entity_metadata"`
	RecurrenceRule json.RawMessage                     `json:"recurrence_rule"`
	UserCount      *int64                              `json:"user_count"`
	UserRSVP       *scheduledEventUser                 `json:"user_rsvp"`
	Exceptions     []scheduledEventExceptionAttributes `json:"guild_scheduled_event_exceptions"`
}

// scheduledEventFields are shared by the resource and both read-only views.
type scheduledEventFields struct {
	ID                 types.String `tfsdk:"id"`
	Name               types.String `tfsdk:"name"`
	Description        types.String `tfsdk:"description"`
	ScheduledStartTime types.String `tfsdk:"scheduled_start_time"`
	ScheduledEndTime   types.String `tfsdk:"scheduled_end_time"`
	PrivacyLevel       types.Int64  `tfsdk:"privacy_level"`
	EntityType         types.Int64  `tfsdk:"entity_type"`
	EntityID           types.String `tfsdk:"entity_id"`
	ChannelID          types.String `tfsdk:"channel_id"`
	CreatorID          types.String `tfsdk:"creator_id"`
	Location           types.String `tfsdk:"location"`
	RecurrenceRuleJSON types.String `tfsdk:"recurrence_rule_json"`
	ImageHash          types.String `tfsdk:"image_hash"`
	Status             types.Int64  `tfsdk:"status"`
	UserCount          types.Int64  `tfsdk:"user_count"`
}

func (m *scheduledEventFields) refresh(event scheduledEventAttributes) {
	m.ID = types.StringValue(event.ID)
	m.Name = types.StringValue(event.Name)
	m.Description = types.StringPointerValue(event.Description)
	m.ScheduledStartTime = eventTimeValue(m.ScheduledStartTime, &event.ScheduledStartTime)
	m.ScheduledEndTime = eventTimeValue(m.ScheduledEndTime, event.ScheduledEndTime)
	m.PrivacyLevel = types.Int64Value(event.PrivacyLevel)
	m.EntityType = types.Int64Value(event.EntityType)
	m.EntityID = types.StringPointerValue(event.EntityID)
	m.ChannelID = types.StringPointerValue(event.ChannelID)
	m.CreatorID = types.StringPointerValue(event.CreatorID)
	m.Location = types.StringNull()
	if event.EntityMetadata != nil {
		m.Location = types.StringPointerValue(event.EntityMetadata.Location)
	}
	m.RecurrenceRuleJSON = scheduledEventRuleValue(m.RecurrenceRuleJSON, event.RecurrenceRule)
	m.ImageHash = types.StringPointerValue(event.Image)
	m.Status = types.Int64Value(event.Status)
	m.UserCount = types.Int64PointerValue(event.UserCount)
}

// Read the same fields, including the optional count, for refresh and lookup.
func getScheduledEvent(ctx context.Context, c *client.Client, serverID, eventID string) (scheduledEventAttributes, error) {
	var event scheduledEventAttributes
	if err := c.Get(ctx, scheduledEventPath(serverID, eventID)+"?with_user_count=true", &event); err != nil {
		return event, err
	}
	if event.ID != eventID || event.GuildID != "" && event.GuildID != serverID {
		return event, fmt.Errorf("received an unexpected guild or event ID for scheduled event %s", eventID)
	}
	return event, nil
}

// The event and stage data sources share the provider's configured REST client.
type scheduledEventReader struct {
	client *client.Client
}

func (d *scheduledEventReader) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	d.client = c
}

func validateEventText(diags *diag.Diagnostics, name string, value types.String, maxLen int) {
	if !known(value) {
		return
	}
	if n := utf8.RuneCountInString(value.ValueString()); n < 1 || n > maxLen {
		diags.AddAttributeError(path.Root(name), "Invalid length", fmt.Sprintf("%s must contain 1 to %d characters.", name, maxLen))
	}
}

func validateEventTime(diags *diag.Diagnostics, name string, value types.String) time.Time {
	if !known(value) {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, value.ValueString())
	if err != nil {
		diags.AddAttributeError(path.Root(name), "Invalid scheduled event time", "Use an RFC 3339 timestamp with a time zone, such as 2030-07-01T18:00:00Z.")
	}
	return t
}

func validateEventTimes(diags *diag.Diagnostics, start, end types.String) {
	s := validateEventTime(diags, "scheduled_start_time", start)
	e := validateEventTime(diags, "scheduled_end_time", end)
	validateEventDuration(diags, s, e)
}

// Old event configurations could contain ISO 8601 local dates and times.
// Keep them verbatim, without inferring an offset or comparing a local
// time to an instant. Exceptions, introduced later, require RFC 3339.
func validateScheduledEventTimes(diags *diag.Diagnostics, start, end types.String) {
	parse := func(name string, value types.String) (time.Time, bool) {
		if t, ok := localEventTime(value.ValueString()); ok {
			diags.AddAttributeWarning(path.Root(name), "Scheduled event time has no time zone", "This legacy value is sent unchanged. Discord may reject it or interpret it differently. Use an RFC 3339 timestamp with an explicit offset or Z.")
			return t, true
		}
		return validateEventTime(diags, name, value), false
	}
	s, localStart := parse("scheduled_start_time", start)
	e, localEnd := parse("scheduled_end_time", end)
	if localStart == localEnd {
		validateEventDuration(diags, s, e)
	}
}

func validateEventDuration(diags *diag.Diagnostics, s, e time.Time) {
	if !s.IsZero() && !e.IsZero() && !s.Before(e) {
		diags.AddAttributeError(path.Root("scheduled_end_time"), "Invalid scheduled event duration", "scheduled_end_time must be after scheduled_start_time.")
	}
}

func localEventTime(s string) (time.Time, bool) {
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func eventTimesEqual(a, b types.String) bool {
	return a.Equal(b) || known(a) && known(b) && keepTimestamp(a, b.ValueString()).Equal(a)
}

// A 404 alone cannot tell us whether Discord expired or deleted an object.
// Avoid replaying an elapsed schedule. No grace period or expiry is inferred.
func eventSchedulePassed(start, end types.String) bool {
	if known(end) {
		start = end
	}
	t, err := time.Parse(time.RFC3339, start.ValueString())
	return err == nil && !t.After(time.Now())
}

func eventTimeValue(current types.String, incoming *string) types.String {
	if incoming == nil {
		return types.StringNull()
	}
	if local, ok := localEventTime(current.ValueString()); ok {
		// Compare only the wall clock components that were configured.
		const wallTime = "2006-01-02T15:04:05.999999999"
		if t, err := time.Parse(time.RFC3339, *incoming); err == nil && local.Format(wallTime) == t.Format(wallTime) {
			return current
		}
	}
	return keepTimestamp(current, *incoming)
}

package provider

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestScheduledEventRecurrenceRules(t *testing.T) {
	const prefix = `{"start":"2030-07-01T18:00:00Z",`
	valid := []string{
		`"frequency":0,"by_month":[7],"by_month_day":[1]`,
		`"frequency":1,"by_n_weekday":[{"day":0,"n":1}]`,
		`"frequency":1,"by_n_weekday":[{"day":6,"n":5}]`,
		`"frequency":2,"by_weekday":[0]`,
		`"frequency":2,"interval":2,"by_weekday":[6]`,
		`"frequency":3,"interval":1`,
		`"frequency":3,"by_weekday":null,"by_n_weekday":null,"by_month":null,"by_month_day":null,"end":null,"by_year_day":null,"count":null`,
	}
	for _, days := range []string{"0,1,2,3,4", "1,2,3,4,5", "6,0,1,2,3", "4,5", "5,6", "6,0"} {
		valid = append(valid, `"frequency":3,"by_weekday":[`+days+"]")
	}
	for _, fields := range valid {
		if _, err := parseScheduledEventRule([]byte(prefix + fields + "}")); err != nil {
			t.Errorf("rejected %s: %v", fields, err)
		}
	}
	for _, raw := range []string{
		"null", "[]", "42", "", `{"frequency":2}`, `{"start":"invalid","frequency":1}`, `{"start":"2030-07-01T18:00:00Z"}`, prefix + `"frequency":2}{}`,
	} {
		if _, err := parseScheduledEventRule([]byte(raw)); err == nil {
			t.Errorf("accepted invalid JSON rule %s", raw)
		}
	}
	for _, fields := range []string{
		`"frequency":4`, `"frequency":-1`, `"frequency":"2"`, `"frequency":null`, `"frequency":0,"interval":2`,
		`"frequency":2,"interval":0`, `"frequency":2,"interval":3`, `"frequency":3,"interval":2`,
		`"frequency":2,"by_weekday":[1,2]`, `"frequency":2,"by_weekday":[7]`, `"frequency":2,"by_weekday":[null]`,
		`"frequency":3,"by_weekday":[3,4]`, `"frequency":3,"by_weekday":[4,4]`, `"frequency":1,"by_weekday":[1]`,
		`"frequency":1,"by_n_weekday":[{"n":0,"day":1}]`, `"frequency":1,"by_n_weekday":[{"n":6,"day":1}]`,
		`"frequency":1,"by_n_weekday":[{"n":1,"day":-1}]`, `"frequency":1,"by_n_weekday":[{"n":1}]`,
		`"frequency":2,"by_weekday":[0],"by_n_weekday":[{"n":2,"day":0}]`,
		`"frequency":0,"by_month_day":[1]`, `"frequency":0,"by_month":[1]`, `"frequency":0,"by_month":[13],"by_month_day":[1]`,
		`"frequency":0,"by_month":[1,2],"by_month_day":[1]`, `"frequency":1,"by_month":[1],"by_month_day":[2]`,
		`"frequency":3,"count":1`, `"frequency":2,"end":"2031-07-01T18:00:00Z"`, `"frequency":0,"by_year_day":[4]`,
		`"frequency":2,"by_weekdays":[0]`,
	} {
		if _, err := parseScheduledEventRule([]byte(prefix + fields + "}")); err == nil {
			t.Errorf("accepted unsupported recurrence %s", fields)
		}
	}
}

func TestScheduledEventRecurrenceReadback(t *testing.T) {
	original := types.StringValue(`{ "start": "2030-07-01T20:00:00+02:00", "frequency":3, "by_weekday":[6,0] }`)
	remote := json.RawMessage(`{"by_n_weekday":null,"by_weekday":[0,6],"start":"2030-07-01T18:00:00.000000+00:00","frequency":3,"interval":1,"count":null,"end":null,"by_year_day":null}`)
	if got := scheduledEventRuleValue(original, remote); !got.Equal(original) {
		t.Errorf("equivalent rule changed: %s", got)
	}
	extended := json.RawMessage(`{"by_weekday":[0,6],"start":"2030-07-01T18:00:00+00:00","frequency":3,"interval":1,"count":5,"end":"2030-08-01T18:00:00Z","by_year_day":[184],"timezone":"UTC"}`)
	if got := scheduledEventRuleValue(original, extended); !got.Equal(original) {
		t.Errorf("response-only fields changed the configured rule: %s", got)
	}
	if got := scheduledEventRuleValue(types.StringNull(), extended); !strings.Contains(got.ValueString(), `"timezone":"UTC"`) {
		t.Errorf("read-only view lost API fields: %s", got)
	}
	if _, err := parseScheduledEventRule(extended); err == nil {
		t.Error("accepted response-only fields in a write")
	}
	drift := json.RawMessage(`{"frequency":2,"by_weekday":[0],"interval":2,"start":"2030-07-01T18:00:00Z"}`)
	want := types.StringValue(`{"by_weekday":[0],"frequency":2,"interval":2,"start":"2030-07-01T18:00:00Z"}`)
	for _, prior := range []types.String{original, types.StringNull(), types.StringUnknown()} {
		if got := scheduledEventRuleValue(prior, drift); !got.Equal(want) {
			t.Errorf("drift/import did not return the remote rule: %s", got)
		}
		if got := scheduledEventRuleValue(prior, json.RawMessage("null")); !got.IsNull() {
			t.Errorf("server removed rule, got %s", got)
		}
	}
}

func TestScheduledEventSchemaValidation(t *testing.T) {
	for _, tc := range []struct{ name, attrs, want string }{
		{"voice", `"entity_type":2,"channel_id":"321"`, ""},
		{"stage", `"entity_type":1,"channel_id":"321"`, ""},
		{"external", `"entity_type":3,"location":"Vienna","scheduled_end_time":"2030-07-01T19:00:00Z"`, ""},
		{"missing channel", `"entity_type":1`, "Missing event channel"},
		{"invalid channel", `"entity_type":2,"channel_id":"123/bad"`, "Invalid Discord ID"},
		{"legacy location", `"entity_type":2,"channel_id":"321","location":"Vienna"`, ""},
		{"external channel", `"entity_type":3,"channel_id":"321","location":"Vienna","scheduled_end_time":"2030-07-01T19:00:00Z"`, "Unexpected event channel"},
		{"missing end", `"entity_type":3,"location":"Vienna"`, "Missing external event end time"},
		{"missing venue", `"entity_type":3,"scheduled_end_time":"2030-07-01T19:00:00Z"`, "Missing external event location"},
		{"too long", `"entity_type":3,"location":"` + strings.Repeat("ü", 101) + `","scheduled_end_time":"2030-07-01T19:00:00Z"`, "Invalid length"},
		{"invalid status", `"entity_type":2,"channel_id":"321","status":5`, "must be one of"},
		{"end before start", `"entity_type":2,"channel_id":"321","scheduled_end_time":"2030-07-01T19:00:00+02:00"`, "Invalid scheduled event duration"},
		{"bad JSON", `"entity_type":2,"channel_id":"321","recurrence_rule_json":"[]"`, "Invalid scheduled event recurrence rule"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := fmt.Sprintf(`{"server_id":"123","name":"Meetup","scheduled_start_time":"2030-07-01T18:00:00Z",%s}`, tc.attrs)
			assertResourceValidation(t, "scheduled_event", config, tc.want)
		})
	}
	assertResourceValidation(t, "scheduled_event_exception", `{"server_id":"123","event_id":"456","original_scheduled_start_time":"Monday"}`, "Invalid scheduled event time")
	assertResourceValidation(t, "scheduled_event_exception", `{"server_id":"123","event_id":"456","original_scheduled_start_time":"2030-07-08T18:00:00"}`, "Invalid scheduled event time")
	assertResourceValidation(t, "scheduled_event", `{"server_id":"123","name":"Meetup","entity_type":2,"channel_id":"321","location":"x","scheduled_start_time":"2030-07-01T18:00:00"}`, "", "Ignored event location", "Scheduled event time has no time zone")
	assertResourceValidation(t, "scheduled_event_exception", `{"server_id":"123","event_id":"456","original_scheduled_start_time":"2030-07-08T18:00:00Z","scheduled_end_time":"2030-07-08T17:00:00Z"}`, "Invalid occurrence duration")
}

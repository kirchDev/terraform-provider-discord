package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestScheduledEventRolloverCalendar(t *testing.T) {
	for _, tc := range []struct {
		name, fields, reference, reported string
		matches                           bool
	}{
		{"weekly", `"frequency":2,"by_weekday":[0]`, "2030-07-01", "2030-07-08", true},
		{"wrong weekday", `"frequency":2,"by_weekday":[0]`, "2030-07-01", "2030-07-09", false},
		{"moved backwards", `"frequency":2`, "2030-07-01", "2030-06-24", false},
		{"alternating weeks", `"frequency":2,"interval":2`, "2030-07-01", "2030-07-15", true},
		{"between alternating weeks", `"frequency":2,"interval":2`, "2030-07-01", "2030-07-08", false},
		{"daily", `"frequency":3`, "2030-07-01", "2030-07-02", true},
		{"workday", `"frequency":3,"by_weekday":[0,1,2,3,4]`, "2030-07-05", "2030-07-08", true},
		{"weekend", `"frequency":3,"by_weekday":[0,1,2,3,4]`, "2030-07-05", "2030-07-07", false},
		{"second Monday", `"frequency":1,"by_n_weekday":[{"day":0,"n":2}]`, "2030-07-08", "2030-08-12", true},
		{"other Monday", `"frequency":1,"by_n_weekday":[{"day":0,"n":2}]`, "2030-07-08", "2030-08-05", false},
		{"last Monday", `"frequency":1,"by_n_weekday":[{"day":0,"n":5}]`, "2030-07-29", "2030-08-26", true},
		{"monthly date", `"frequency":1`, "2030-07-31", "2030-10-31", true},
		{"leap year", `"frequency":0,"by_month":[2],"by_month_day":[29]`, "2032-02-29", "2036-02-29", true},
		{"non-leap year", `"frequency":0,"by_month":[2],"by_month_day":[29]`, "2032-02-29", "2033-02-28", false},
		{"last day", `"frequency":0,"by_month":[2],"by_month_day":[-1]`, "2032-02-29", "2033-02-28", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := tc.reference + "T00:30:00+02:00"
			reported := tc.reported + "T00:30:00+02:00"
			rule := fmt.Sprintf(`{"start":%q,%s}`, ref, tc.fields)
			m := scheduledEventResourceModel{scheduledEventFields: scheduledEventFields{
				ScheduledStartTime: types.StringValue(ref), RecurrenceRuleJSON: types.StringValue(rule),
			}}
			m.refresh(scheduledEventAttributes{ScheduledStartTime: reported, RecurrenceRule: json.RawMessage(rule)})
			if (m.ScheduledStartTime.ValueString() == ref) != tc.matches || m.CurrentStartTime.ValueString() != reported || !m.ScheduledEndTime.IsNull() {
				t.Errorf("reference %s, observed %s, matches %v", m.ScheduledStartTime, m.CurrentStartTime, tc.matches)
			}
		})
	}
}

func TestAccScheduledEventRollover(t *testing.T) {
	const rn = "discord_scheduled_event.series"
	var mu sync.Mutex
	var event map[string]any
	var patches []string
	newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST /guilds/123/scheduled-events":
			if event != nil {
				t.Error("created the series twice")
			}
			event = decodeObject(r)
			event["id"], event["guild_id"], event["status"] = "456", "123", 1
		case "GET " + eventTestPath:
		case "PATCH " + eventTestPath:
			body := decodeObject(r)
			raw, _ := json.Marshal(body)
			patches = append(patches, string(raw))
			for k, v := range body {
				event[k] = v
			}
		case "DELETE " + eventTestPath:
			event = nil
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		if event == nil {
			http.NotFound(w, r)
			return
		}
		// Discord can return fields the client cannot manage.
		rule := event["recurrence_rule"].(map[string]any)
		rule["end"], rule["timezone"] = "2031-07-01T18:00:00Z", "UTC"
		writeJSON(w, http.StatusOK, event)
	})
	config := func(name, start, end string) string {
		return fmt.Sprintf(`resource "discord_scheduled_event" "series" {
  server_id            = "123"
  name                 = %q
  entity_type          = 3
  location             = "Town hall"
  scheduled_start_time = %q
  scheduled_end_time   = %q
  recurrence_rule_json = jsonencode({ start = %q, frequency = 2, interval = 1, by_weekday = [0] })
}`, name, start, end, start)
	}
	move := func(start, end string) func() {
		return func() {
			mu.Lock()
			defer mu.Unlock()
			event["scheduled_start_time"], event["scheduled_end_time"] = start, end
		}
	}
	const start, end = "2030-07-01T18:00:00Z", "2030-07-01T20:00:00Z"
	original, renamed := config("Meetup", start, end), config("Town hall", start, end)
	moved := config("Town hall", "2030-07-15T19:00:00Z", "2030-07-15T21:00:00Z")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: original},
			{Config: original, PreConfig: move("2030-07-08T18:00:00+00:00", "2030-07-08T20:00:00+00:00"), PlanOnly: true},
			{Config: renamed, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "scheduled_start_time", start),
				resource.TestCheckResourceAttr(rn, "scheduled_end_time", end),
				resource.TestCheckResourceAttr(rn, "current_start_time", "2030-07-08T18:00:00+00:00"),
				resource.TestCheckResourceAttr(rn, "current_end_time", "2030-07-08T20:00:00+00:00"),
			)},
			{Config: renamed, PreConfig: move("2030-07-08T18:00:00Z", "2030-07-08T22:00:00Z")},
			{Config: renamed, PreConfig: move("2030-07-08T19:00:00Z", "2030-07-08T20:00:00Z")},
			{Config: config("Town hall", start, "2030-07-01T21:00:00Z")},
			{Config: moved},
			{Config: moved, PlanOnly: true},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		`{"name":"Town hall"}`,
		`{"scheduled_end_time":"2030-07-08T20:00:00Z"}`,
		`{"scheduled_start_time":"2030-07-08T18:00:00Z"}`,
		`{"scheduled_end_time":"2030-07-08T21:00:00Z"}`,
		`{"recurrence_rule":{"by_weekday":[0],"frequency":2,"interval":1,"start":"2030-07-15T19:00:00Z"},"scheduled_end_time":"2030-07-15T21:00:00Z","scheduled_start_time":"2030-07-15T19:00:00Z"}`,
	}
	if !slices.Equal(patches, want) {
		t.Errorf("event PATCHes %v, want %v", patches, want)
	}
}

func TestAccScheduledEventImportedRollover(t *testing.T) {
	const rn = "discord_scheduled_event.series"
	var mu sync.Mutex
	var patches int
	event := map[string]any{
		"id": "456", "guild_id": "123", "name": "Meetup", "status": 1, "entity_type": 2, "privacy_level": 2, "channel_id": "333",
		"scheduled_start_time": "2030-07-08T18:00:00+00:00", "scheduled_end_time": "2030-07-08T20:00:00+00:00",
		"recurrence_rule": map[string]any{"start": "2030-07-01T18:00:00+00:00", "frequency": 2, "by_weekday": []int{0}, "interval": 1},
	}
	newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET " + eventTestPath:
		case "PATCH " + eventTestPath:
			body := decodeObject(r)
			if v, ok := body["recurrence_rule"]; !ok || v != nil || len(body) != 1 {
				t.Errorf("unexpected mutation of an imported series: %v", body)
			}
			patches++
			event["recurrence_rule"] = nil
		case "DELETE " + eventTestPath:
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, event)
	})
	config := func(date, extra string) string {
		return fmt.Sprintf(`resource "discord_scheduled_event" "series" {
  server_id = "123"
  name = "Meetup"
  entity_type = 2
  channel_id = "333"
  scheduled_start_time = "%[1]sT18:00:00Z"
  scheduled_end_time = "%[1]sT20:00:00Z"
  %[2]s
}`, date, extra)
	}
	first, current := config("2030-07-01", ""), config("2030-07-08", "")
	const clear = "clear_recurrence_rule = true"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: first, ResourceName: rn, ImportState: true, ImportStatePersist: true, ImportStateId: "123/456"},
			{Config: first, PlanOnly: true},
			{Config: config("2030-07-01", clear), PlanOnly: true, ExpectError: regexp.MustCompile("Choose a date for the single event")},
			{Config: current, Check: resource.TestCheckResourceAttr(rn, "scheduled_start_time", "2030-07-08T18:00:00Z")},
			{Config: config("2030-07-08", clear), Check: resource.TestCheckNoResourceAttr(rn, "recurrence_rule_json")},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if patches != 1 {
		t.Errorf("expected only an explicit rule removal, got %d patches", patches)
	}
}

func TestScheduledEventLegacySeriesRefresh(t *testing.T) {
	// The old provider did not populate recurrence_rule_json on import.
	// Subsequent changes to API-only fields should not reset its dates.
	var reads atomic.Int32
	c := newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != eventTestPath {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		n := int(reads.Add(1))
		interval := 1
		if n == 3 {
			interval = 2
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id": "456", "guild_id": "123", "entity_type": 2, "privacy_level": 2, "channel_id": "333", "name": "Town hall", "status": 1,
			"scheduled_start_time": fmt.Sprintf("2030-07-%02dT18:00:00+00:00", 1+7*n),
			"scheduled_end_time":   fmt.Sprintf("2030-07-%02dT20:00:00+00:00", 1+7*n),
			"recurrence_rule":      map[string]any{"start": "2030-07-01T18:00:00Z", "frequency": 2, "interval": interval, "by_weekday": []int{0}, "end": fmt.Sprintf("2031-07-%02dT18:00:00Z", n)},
		})
	})
	m := scheduledEventResourceModel{ServerID: types.StringValue("123"), scheduledEventFields: scheduledEventFields{
		ID: types.StringValue("456"), ScheduledStartTime: types.StringValue("2030-07-01T18:00:00Z"), ScheduledEndTime: types.StringValue("2030-07-01T20:00:00Z"),
	}}
	r := scheduledEventResource{client: c}
	for n := 1; n <= 3; n++ {
		if err := r.readInto(t.Context(), &m); err != nil {
			t.Fatal(err)
		}
		if m.CurrentStartTime.ValueString() != fmt.Sprintf("2030-07-%02dT18:00:00+00:00", 1+7*n) {
			t.Errorf("read %d lost the reported occurrence: %s", n, m.CurrentStartTime)
		}
		if n < 3 {
			if m.ScheduledStartTime.ValueString() != "2030-07-01T18:00:00Z" || m.ScheduledEndTime.ValueString() != "2030-07-01T20:00:00Z" {
				t.Errorf("read %d lost the reference occurrence: %s / %s", n, m.ScheduledStartTime, m.ScheduledEndTime)
			}
			if !strings.Contains(m.RecurrenceRuleJSON.ValueString(), fmt.Sprintf("2031-07-%02d", n)) {
				t.Errorf("read %d lost an API-only field: %s", n, m.RecurrenceRuleJSON)
			}
		} else if !strings.Contains(m.RecurrenceRuleJSON.ValueString(), `"interval":2`) || !m.ScheduledStartTime.Equal(m.CurrentStartTime) {
			t.Errorf("drift in a writable field disappeared: %s / %s", m.RecurrenceRuleJSON, m.ScheduledStartTime)
		}
	}
}

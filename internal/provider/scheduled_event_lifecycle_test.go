package provider

import (
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccScheduledEventLegacyInputs(t *testing.T) {
	var mu sync.Mutex
	var event map[string]any
	newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST /guilds/123/scheduled-events":
			event = decodeObject(r)
			if _, sent := event["entity_metadata"]; sent || event["scheduled_start_time"] != "2030-07-01T18:00:00" || event["scheduled_end_time"] != "2030-07-01T20:00:00" {
				t.Errorf("legacy values sent incorrectly: %v", event)
			}
			event["id"], event["guild_id"], event["status"] = "456", "123", 1
			event["scheduled_start_time"] = "2030-07-01T18:00:00+02:00"
			event["scheduled_end_time"] = "2030-07-01T20:00:00+02:00"
		case "GET " + eventTestPath:
		case "DELETE " + eventTestPath:
			event = nil
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, event)
	})
	const rn = "discord_scheduled_event.voice"
	const base = `resource "discord_scheduled_event" "voice" {
  server_id = "123"
  name = "Town hall"
  entity_type = 2
  channel_id = "333"
  scheduled_start_time = "2030-07-01T18:00:00"
  scheduled_end_time = "2030-07-01T20:00:00"
`
	const legacy = base + "  location = \"x\"\n}"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: legacy, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "location", "x"),
				resource.TestCheckResourceAttr(rn, "scheduled_start_time", "2030-07-01T18:00:00"),
				resource.TestCheckResourceAttr(rn, "scheduled_end_time", "2030-07-01T20:00:00"),
				resource.TestCheckResourceAttr(rn, "current_start_time", "2030-07-01T18:00:00+02:00"),
			)},
			{Config: legacy, PlanOnly: true},
			{Config: base + "}", Check: resource.TestCheckNoResourceAttr(rn, "location")},
		},
	})
}

func TestAccScheduledEventTerminalDisappears(t *testing.T) {
	for _, terminal := range []int{3, 4} {
		t.Run(fmt.Sprint(terminal), func(t *testing.T) {
			var mu sync.Mutex
			var event map[string]any
			var posts, transitions int
			newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch r.Method + " " + r.URL.Path {
				case "POST /guilds/123/scheduled-events":
					posts++
					event = decodeObject(r)
					event["id"], event["guild_id"], event["status"] = "456", "123", 1
				case "PATCH " + eventTestPath:
					next := int(decodeObject(r)["status"].(float64))
					event["status"] = next
					if next == terminal {
						transitions++
						if terminal == 4 {
							writeJSON(w, http.StatusOK, map[string]any{"id": "456", "guild_id": "123", "status": 4})
						} else {
							writeJSON(w, http.StatusOK, event)
						}
						event = nil
						return
					}
				case "GET " + eventTestPath, "DELETE " + eventTestPath:
					if event == nil {
						writeJSON(w, http.StatusNotFound, map[string]any{"code": 10070, "message": "Unknown Guild Scheduled Event"})
						return
					}
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL)
					http.NotFound(w, r)
					return
				}
				writeJSON(w, http.StatusOK, event)
			})
			const cfg = `resource "discord_scheduled_event" "meeting" {
  server_id = "123"
  name = "Town hall"
  entity_type = 2
  channel_id = "333"
  scheduled_start_time = "2030-07-01T18:00:00Z"
  status = %d
}`
			var steps []resource.TestStep
			if terminal == 3 {
				steps = append(steps, resource.TestStep{Config: fmt.Sprintf(cfg, 2)})
			}
			last := fmt.Sprintf(cfg, terminal)
			steps = append(steps, resource.TestStep{Config: last, Check: resource.TestCheckResourceAttr("discord_scheduled_event.meeting", "status", fmt.Sprint(terminal))},
				resource.TestStep{Config: last, PlanOnly: true},
				resource.TestStep{Config: last, Check: resource.TestCheckResourceAttr("discord_scheduled_event.meeting", "id", "456")})
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: steps})
			mu.Lock()
			defer mu.Unlock()
			if posts != 1 || transitions != 1 {
				t.Errorf("replayed terminal event with %d POSTs and %d transitions", posts, transitions)
			}
		})
	}
}

func TestScheduledEventMissingLifecycle(t *testing.T) {
	const past, future = "2001-01-01T18:00:00Z", "2999-01-01T18:00:00Z"
	ctx := t.Context()
	c := newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != eventTestPath {
			t.Errorf("unexpected call %s %s", r.Method, r.URL)
		}
		http.NotFound(w, r)
	})
	r := &scheduledEventResource{client: c}
	var schema frameworkresource.SchemaResponse
	r.Schema(ctx, frameworkresource.SchemaRequest{}, &schema)
	for _, tc := range []struct {
		name, start, end string
		recurring, keep  bool
	}{
		{"past without end", past, "", false, true},
		{"legacy without offset", "2001-01-01T18:00:00", "", false, true},
		{"elapsed", past, past, false, true},
		{"ongoing", past, future, false, false},
		{"future", future, "", false, false},
		{"old first occurrence", past, past, true, false},
		{"import", "", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := scheduledEventResourceModel{ServerID: types.StringValue("123"), scheduledEventFields: scheduledEventFields{ID: types.StringValue("456")}}
			if tc.start != "" {
				m.Status = types.Int64Value(1)
				m.ScheduledStartTime = types.StringValue(tc.start)
				if tc.start == "2001-01-01T18:00:00" {
					m.CurrentStartTime = types.StringValue("2001-01-01T18:00:00+02:00")
				}
			}
			if tc.end != "" {
				m.ScheduledEndTime = types.StringValue(tc.end)
			}
			if tc.recurring {
				m.RecurrenceRuleJSON = types.StringValue(`{"start":"2001-01-01T18:00:00Z","frequency":3}`)
			}
			st := tfsdk.State{Schema: schema.Schema}
			if diags := st.Set(ctx, &m); diags.HasError() {
				t.Fatal(diags)
			}
			resp := frameworkresource.ReadResponse{State: st}
			r.Read(ctx, frameworkresource.ReadRequest{State: st}, &resp)
			if resp.Diagnostics.HasError() || resp.State.Raw.IsNull() == tc.keep || tc.start != "" && resp.Diagnostics.WarningsCount() != 1 {
				t.Errorf("missing event state null=%v, diagnostics %v", resp.State.Raw.IsNull(), resp.Diagnostics)
			}
		})
	}
}

func TestScheduledEventExceptionMissingLifecycle(t *testing.T) {
	const past, future = "2001-01-01T18:00:00Z", "2999-01-01T18:00:00Z"
	ctx := t.Context()
	c := newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != eventTestPath {
			t.Errorf("unexpected call %s %s", r.Method, r.URL)
		}
		fmt.Fprint(w, `{"id":"456","guild_scheduled_event_exceptions":[]}`)
	})
	r := &scheduledEventExceptionResource{client: c}
	var schema frameworkresource.SchemaResponse
	r.Schema(ctx, frameworkresource.SchemaRequest{}, &schema)
	for _, tc := range []struct {
		name, original, start, end string
		importing, keep            bool
	}{
		{"past cancellation", past, "", "", false, true},
		{"override ended", past, past, past, false, true},
		{"override still scheduled", past, future, "", false, false},
		{"end still scheduled", past, past, future, false, false},
		{"future cancellation", future, "", "", false, false},
		{"missing import", past, "", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := scheduledEventExceptionResourceModel{
				ServerID: types.StringValue("123"), EventID: types.StringValue("456"),
				OriginalScheduledStartTime:   types.StringValue(tc.original),
				scheduledEventExceptionModel: scheduledEventExceptionModel{ID: types.StringValue("789")},
			}
			if !tc.importing {
				m.IsCanceled = types.BoolValue(tc.start == "")
			}
			if tc.start != "" {
				m.ScheduledStartTime = types.StringValue(tc.start)
			}
			if tc.end != "" {
				m.ScheduledEndTime = types.StringValue(tc.end)
			}
			st := tfsdk.State{Schema: schema.Schema}
			if diags := st.Set(ctx, &m); diags.HasError() {
				t.Fatal(diags)
			}
			resp := frameworkresource.ReadResponse{State: st}
			r.Read(ctx, frameworkresource.ReadRequest{State: st}, &resp)
			if resp.Diagnostics.HasError() || resp.State.Raw.IsNull() == tc.keep || !tc.importing && resp.Diagnostics.WarningsCount() != 1 {
				t.Errorf("missing exception state null=%v, diagnostics %v", resp.State.Raw.IsNull(), resp.Diagnostics)
			}
		})
	}
}

func TestScheduledEventTerminalReadbackRequiresConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name, id, guild string
		status          int64
		httpStatus      int
	}{
		{"wrong event", "111", "123", 4, http.StatusNotFound},
		{"wrong guild", "456", "111", 4, http.StatusNotFound},
		{"still scheduled", "456", "123", 1, http.StatusNotFound},
		{"different transition", "456", "123", 3, http.StatusNotFound},
		{"lost access", "456", "123", 4, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != eventTestPath {
					t.Errorf("unexpected call %s %s", r.Method, r.URL)
				}
				w.WriteHeader(tc.httpStatus)
			})
			r := scheduledEventResource{client: c}
			m := scheduledEventResourceModel{ServerID: types.StringValue("123"), scheduledEventFields: scheduledEventFields{ID: types.StringValue("456"), Status: types.Int64Value(4)}}
			var diags diag.Diagnostics
			confirmation := scheduledEventAttributes{ID: tc.id, GuildID: tc.guild, Status: tc.status}
			if err := r.readAfterWrite(t.Context(), &m, m, confirmation, &diags); err == nil || diags.WarningsCount() != 0 {
				t.Errorf("accepted an unconfirmed transition, got %v / %v", err, diags)
			}
		})
	}
}

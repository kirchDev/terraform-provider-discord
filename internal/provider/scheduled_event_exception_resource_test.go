package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccScheduledEventExceptionResource(t *testing.T) {
	const (
		rn            = "discord_scheduled_event_exception.next"
		original      = "2030-07-08T18:00:00Z"
		exceptionPath = eventTestPath + "/exceptions"
	)
	var mu sync.Mutex
	var exception map[string]any
	var posts, patches, deletes int
	newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && r.URL.Path == eventTestPath {
			// The first exception belongs to the same event, but has a different ID.
			exceptions := []map[string]any{{"event_id": "456", "event_exception_id": "555", "is_canceled": true}}
			if exception != nil {
				exceptions = append(exceptions, exception)
			}
			json.NewEncoder(w).Encode(map[string]any{"id": "456", "guild_scheduled_event_exceptions": exceptions})
			return
		}
		if r.Method == "DELETE" && r.URL.Path == exceptionPath+"/777" {
			deletes++
			exception = nil
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("unexpected request %s %s, %v", r.Method, r.URL, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch {
		case r.Method == "POST" && r.URL.Path == exceptionPath:
			posts++
			if body["original_scheduled_start_time"] != original || body["scheduled_start_time"] != "2030-07-08T19:00:00Z" || body["is_canceled"] != false {
				t.Errorf("unexpected create body %v", body)
			}
			delete(body, "original_scheduled_start_time")
		case r.Method == "PATCH" && r.URL.Path == exceptionPath+"/777":
			patches++
			if _, exists := body["original_scheduled_start_time"]; exists {
				t.Error("original start time sent on update")
			}
			for _, key := range []string{"scheduled_start_time", "scheduled_end_time"} {
				if value, ok := body[key]; !ok || value != nil {
					t.Errorf("expected explicit null for %s in %v", key, body)
				}
			}
			if body["is_canceled"] != true {
				t.Errorf("cancellation missing in %v", body)
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		body["event_id"] = "456"
		body["event_exception_id"] = "777"
		exception = body
		json.NewEncoder(w).Encode(exception)
	})
	cfg := func(attrs string) string {
		return fmt.Sprintf(`
resource "discord_scheduled_event_exception" "next" {
  server_id                     = "123"
  event_id                      = "456"
  original_scheduled_start_time = %q
  %s
}
`, original, attrs)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: cfg(`scheduled_start_time = "2030-07-08T19:00:00Z"
  scheduled_end_time = "2030-07-08T20:00:00Z"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "id", "777"),
					resource.TestCheckResourceAttr(rn, "original_scheduled_start_time", original),
					resource.TestCheckResourceAttr(rn, "scheduled_start_time", "2030-07-08T19:00:00Z"),
					resource.TestCheckResourceAttr(rn, "is_canceled", "false"),
				),
			},
			{
				ResourceName: rn, ImportState: true, ImportStateVerify: true,
				ImportStateId: "123/456/777/" + original,
			},
			{
				Config: cfg("is_canceled = true"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "id", "777"),
					resource.TestCheckNoResourceAttr(rn, "scheduled_start_time"),
					resource.TestCheckNoResourceAttr(rn, "scheduled_end_time"),
					resource.TestCheckResourceAttr(rn, "is_canceled", "true"),
				),
			},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 || patches != 1 || deletes != 1 {
		t.Errorf("expected one create, update and delete, got %d/%d/%d", posts, patches, deletes)
	}
}

func TestScheduledEventExceptionRead(t *testing.T) {
	cases := []struct {
		name, body    string
		gone, invalid bool
	}{
		{"empty", `{"guild_scheduled_event_exceptions":[]}`, true, false},
		{"different ID", `{"guild_scheduled_event_exceptions":[{"event_id":"456","event_exception_id":"777"}]}`, true, false},
		{"missing collection", `{"id":"456"}`, false, true},
		{"null collection", `{"guild_scheduled_event_exceptions":null}`, false, true},
		{"mismatched parent", `{"guild_scheduled_event_exceptions":[{"event_id":"987","event_exception_id":"555"}]}`, false, true},
		{"missing parent", "", true, false},
		{"time normalization", `{"guild_scheduled_event_exceptions":[{"event_id":"456","event_exception_id":"555","scheduled_start_time":"2030-07-08T19:00:00+00:00","scheduled_end_time":null,"is_canceled":false}]}`, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != eventTestPath {
					t.Errorf("unexpected exception read %s %s", r.Method, r.URL)
				}
				if tc.body == "" {
					http.NotFound(w, r)
					return
				}
				fmt.Fprint(w, tc.body)
			})
			m := scheduledEventExceptionResourceModel{
				ServerID: types.StringValue("123"), EventID: types.StringValue("456"),
				OriginalScheduledStartTime:   types.StringValue("2030-07-08T18:00:00Z"),
				scheduledEventExceptionModel: scheduledEventExceptionModel{ID: types.StringValue("555"), ScheduledStartTime: types.StringValue("2030-07-08T19:00:00Z")},
			}
			err := (&scheduledEventExceptionResource{client: c}).readInto(t.Context(), &m)
			if notFound(err) != tc.gone || (err != nil && !notFound(err)) != tc.invalid {
				t.Fatalf("unexpected read result %v", err)
			}
			if err == nil && (m.ScheduledStartTime.ValueString() != "2030-07-08T19:00:00Z" || m.OriginalScheduledStartTime.ValueString() != "2030-07-08T18:00:00Z" || !m.ScheduledEndTime.IsNull()) {
				t.Errorf("bad time refresh %#v", m)
			}
		})
	}
}

func TestAccScheduledEventExceptionEquivalentImport(t *testing.T) {
	const rn = "discord_scheduled_event_exception.late"
	var mu sync.Mutex
	exception := map[string]any{
		"event_id": "456", "event_exception_id": "789", "is_canceled": false,
		"scheduled_start_time": "2030-07-08T19:00:00+00:00", "scheduled_end_time": "2030-07-08T22:00:00+02:00",
	}
	var posts, deletes int
	newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET " + eventTestPath:
			exceptions := []map[string]any{}
			if exception != nil {
				exceptions = append(exceptions, exception)
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": "456", "guild_scheduled_event_exceptions": exceptions})
		case "POST " + eventTestPath + "/exceptions":
			posts++
			exception = decodeObject(r)
			if exception["original_scheduled_start_time"] != "2030-07-15T18:00:00Z" {
				t.Errorf("replacement without a new occurrence: %v", exception)
			}
			delete(exception, "original_scheduled_start_time")
			exception["event_id"], exception["event_exception_id"] = "456", "790"
			writeJSON(w, http.StatusOK, exception)
		case "DELETE " + eventTestPath + "/exceptions/789", "DELETE " + eventTestPath + "/exceptions/790":
			deletes++
			exception = nil
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected exception mutation %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	})
	config := func(date string) string {
		return fmt.Sprintf(`resource "discord_scheduled_event_exception" "late" {
  server_id = "123"
  event_id = "456"
  original_scheduled_start_time = "%[1]sT18:00:00Z"
  scheduled_start_time = "%[1]sT19:00:00Z"
  scheduled_end_time = "%[1]sT20:00:00Z"
}`, date)
	}
	cfg := config("2030-07-08")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg, ResourceName: rn, ImportState: true, ImportStatePersist: true, ImportStateId: "123/456/789/2030-07-08T18:00:00+00:00"},
			{Config: cfg, PlanOnly: true},
			{Config: cfg, Check: resource.TestCheckResourceAttr(rn, "id", "789")},
			{Config: config("2030-07-15"), Check: resource.TestCheckResourceAttr(rn, "id", "790")},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 || deletes != 2 {
		t.Errorf("expected only a real change to replace the exception, got %d POSTs and %d DELETEs including cleanup", posts, deletes)
	}
}

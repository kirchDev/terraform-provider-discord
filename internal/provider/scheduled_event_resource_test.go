package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestScheduledEventStatusTransitions(t *testing.T) {
	for from := int64(1); from <= 4; from++ {
		for to := int64(1); to <= 4; to++ {
			var diags diag.Diagnostics
			validateEventTransition(&diags, from, types.Int64Value(to))
			allowed := from == to || (from == 1 && (to == 2 || to == 4)) || (from == 2 && to == 3)
			if allowed == diags.HasError() {
				t.Errorf("wrong status decision for %d -> %d: %v", from, to, diags)
			}
		}
		var diags diag.Diagnostics
		validateEventTransition(&diags, from, types.Int64Null())
		validateEventTransition(&diags, from, types.Int64Unknown())
		if diags.HasError() {
			t.Errorf("status %d should be left to Discord: %v", from, diags)
		}
	}
}

func TestScheduledEventPatch(t *testing.T) {
	previous := scheduledEventResourceModel{
		ServerID: types.StringValue("123"),
		scheduledEventFields: scheduledEventFields{
			ID:         types.StringValue("456"),
			EntityType: types.Int64Value(3), Location: types.StringValue("London"),
			ScheduledEndTime: types.StringValue("2030-07-01T20:00:00Z"),
			Status:           types.Int64Value(1),
		},
	}
	plan := previous
	plan.Status = types.Int64Unknown()
	if body := plan.body(&previous); len(body) != 0 {
		t.Errorf("unchanged event generated PATCH %v", body)
	}
	plan.Status = types.Int64Value(2)
	if body := plan.body(&previous); len(body) != 1 || body["status"] != int64(2) {
		t.Errorf("unexpected status-only PATCH %v", body)
	}
	plan.Status = types.Int64Unknown()
	plan.EntityType = types.Int64Value(2)
	plan.ChannelID = types.StringValue("789")
	plan.Location = types.StringNull()
	plan.ScheduledEndTime = types.StringNull()
	body, err := json.Marshal(plan.body(&previous))
	if err != nil || string(body) != `{"channel_id":"789","entity_metadata":null,"entity_type":2,"scheduled_end_time":null}` {
		t.Errorf("unexpected external to voice PATCH %s, error %v", body, err)
	}
}

func TestAccScheduledEventResource(t *testing.T) {
	const (
		rn   = "discord_scheduled_event.meeting"
		base = `resource "discord_scheduled_event" "meeting" {
  server_id            = "123"
  name                 = "Town hall"
  scheduled_start_time = "2030-07-01T18:00:00Z"
  scheduled_end_time   = "2030-07-01T19:00:00Z"
`
		voice = base + `  entity_type = 2
  channel_id  = "333"
  description = "Weekly call"
  image_data_uri = "data:image/png;base64,QQ=="
  recurrence_rule_json = jsonencode({
    start      = "2030-07-01T20:00:00+02:00"
    frequency  = 2
    by_weekday = [0]
  })
}
`
		external = base + `  entity_type = 3
  location    = "Town square"
`
	)
	var mu sync.Mutex
	var event map[string]any
	var posts, patches, deletes int
	newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /guilds/123/scheduled-events":
			posts++
			if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
				t.Errorf("event POST failed to decode: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if _, sent := event["status"]; sent {
				t.Error("status sent to create endpoint")
			}
			if event["channel_id"] != "333" || event["entity_type"] != float64(2) || event["privacy_level"] != float64(2) || event["image"] != "data:image/png;base64,QQ==" {
				t.Errorf("unexpected POST %v", event)
			}
			rule, ok := event["recurrence_rule"].(map[string]any)
			if !ok || rule["frequency"] != float64(2) {
				t.Errorf("expected a recurrence object in %v", event)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			rule["interval"] = float64(1)
			rule["start"] = "2030-07-01T18:00:00.000000+00:00"
			rule["by_month"] = nil
			rule["count"] = nil
			event["id"] = "456"
			event["guild_id"] = "123"
			event["creator_id"] = "888"
			event["user_count"] = float64(0)
			event["image"] = "hash"
			event["status"] = float64(1)
		case "GET " + eventTestPath:
			if event == nil {
				http.NotFound(w, r)
				return
			}
			if r.URL.Query().Get("with_user_count") != "true" {
				t.Errorf("subscriber count was not requested")
			}
		case "PATCH " + eventTestPath:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("event PATCH failed to decode: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			patches++
			switch patches {
			case 1:
				if _, ok := body["recurrence_rule"].(map[string]any); len(body) != 1 || !ok {
					t.Errorf("expected only recurrence drift repair, got %v", body)
				}
			case 2:
				for _, key := range []string{"recurrence_rule", "description", "channel_id", "image"} {
					if v, present := body[key]; !present || v != nil {
						t.Errorf("expected %s to be cleared in %v", key, body)
					}
				}
				metadata, _ := body["entity_metadata"].(map[string]any)
				if metadata["location"] != "Town square" || body["entity_type"] != float64(3) || body["scheduled_end_time"] != "2030-07-01T19:00:00Z" {
					t.Errorf("missing required external fields: %v", body)
				}
			case 3, 4:
				if len(body) != 1 || body["status"] != float64(patches-1) {
					t.Errorf("expected a status-only PATCH, got %v", body)
				}
			default:
				t.Errorf("unexpected PATCH %v", body)
			}
			for k, v := range body {
				event[k] = v
			}
		case "DELETE " + eventTestPath:
			deletes++
			event = nil
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected event request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(event)
	})
	drift := func() {
		mu.Lock()
		defer mu.Unlock()
		event["recurrence_rule"].(map[string]any)["interval"] = float64(2)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: voice,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "id", "456"),
					resource.TestCheckResourceAttr(rn, "status", "1"),
					resource.TestCheckResourceAttr(rn, "user_count", "0"),
					resource.TestCheckResourceAttr(rn, "creator_id", "888"),
					resource.TestCheckResourceAttr(rn, "image_hash", "hash"),
					resource.TestCheckResourceAttr(rn, "recurrence_rule_json", `{"by_weekday":[0],"frequency":2,"start":"2030-07-01T20:00:00+02:00"}`),
				),
			},
			{PreConfig: drift, Config: voice, PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: voice},
			{
				Config: external + "  clear_recurrence_rule = true\n}",
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "id", "456"),
					resource.TestCheckResourceAttr(rn, "location", "Town square"),
					resource.TestCheckNoResourceAttr(rn, "channel_id"),
					resource.TestCheckNoResourceAttr(rn, "description"),
					resource.TestCheckNoResourceAttr(rn, "image_hash"),
					resource.TestCheckNoResourceAttr(rn, "recurrence_rule_json"),
				),
			},
			{Config: external + "}"},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "123/456"},
			{Config: external + "  status = 2\n}", Check: resource.TestCheckResourceAttr(rn, "status", "2")},
			{Config: external + "  status = 3\n}", Check: resource.TestCheckResourceAttr(rn, "status", "3")},
			{Config: external + "  status = 1\n}", PlanOnly: true, ExpectError: regexp.MustCompile("Invalid scheduled event status transition")},
			{Config: external + "}", Check: resource.TestCheckResourceAttr(rn, "status", "3")},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 || patches != 4 || deletes != 1 {
		t.Errorf("unexpected event POST/PATCH/DELETE counts %d/%d/%d", posts, patches, deletes)
	}
}

func TestAccScheduledEventCreateStatus(t *testing.T) {
	var mu sync.Mutex
	status := 1
	newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST /guilds/123/scheduled-events":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if _, sent := body["status"]; sent {
				t.Error("POST must omit status")
			}
		case "PATCH " + eventTestPath:
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if status != 1 || len(body) != 1 || body["status"] != float64(4) {
				t.Errorf("unexpected create-time status change %v", body)
			}
			status = 4
		case "GET " + eventTestPath:
		case "DELETE " + eventTestPath:
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected event request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"id":"456","name":"Town hall","status":%d,"entity_type":1,"channel_id":"333","privacy_level":2,"scheduled_start_time":"2030-07-01T18:00:00Z","recurrence_rule":null}`, status)
	})
	const cfg = `resource "discord_scheduled_event" "test" {
  server_id            = "123"
  name                 = "Town hall"
  entity_type          = 1
  channel_id           = "333"
  scheduled_start_time = "2030-07-01T18:00:00Z"
  status               = %d
}`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: fmt.Sprintf(cfg, 3), PlanOnly: true, ExpectError: regexp.MustCompile("Invalid scheduled event status transition")},
			{Config: fmt.Sprintf(cfg, 4), Check: resource.TestCheckResourceAttr("discord_scheduled_event.test", "status", "4")},
		},
	})
}

func TestScheduledEventCreateRetainsIdentityOnStatusError(t *testing.T) {
	ctx := t.Context()
	c := newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /guilds/123/scheduled-events":
			fmt.Fprint(w, `{"id":"456","guild_id":"123","entity_type":2,"privacy_level":2,"channel_id":"333","name":"Town hall","scheduled_start_time":"2030-07-01T18:00:00+00:00","status":1}`)
		case "PATCH " + eventTestPath:
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"code":50013,"message":"Missing permissions"}`)
		default:
			t.Errorf("unexpected call %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	})
	r := &scheduledEventResource{client: c}
	var schema frameworkresource.SchemaResponse
	r.Schema(ctx, frameworkresource.SchemaRequest{}, &schema)
	plan := tfsdk.Plan{Schema: schema.Schema}
	model := scheduledEventResourceModel{
		ServerID: types.StringValue("123"),
		scheduledEventFields: scheduledEventFields{
			ID:                 types.StringUnknown(),
			Name:               types.StringValue("Town hall"),
			ScheduledStartTime: types.StringValue("2030-07-01T18:00:00Z"),
			EntityType:         types.Int64Value(2),
			ChannelID:          types.StringValue("333"),
			PrivacyLevel:       types.Int64Value(2),
			Status:             types.Int64Value(2),
		},
	}
	if diags := plan.Set(ctx, &model); diags.HasError() {
		t.Fatal(diags)
	}
	resp := frameworkresource.CreateResponse{State: tfsdk.State{Schema: schema.Schema}}
	r.Create(ctx, frameworkresource.CreateRequest{Plan: plan}, &resp)
	if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != "Unable to set the new Discord scheduled event status" {
		t.Fatalf("expected a status error after creating the event, got %v", resp.Diagnostics)
	}
	var state scheduledEventResourceModel
	if diags := resp.State.Get(ctx, &state); diags.HasError() {
		t.Fatal(diags)
	}
	if state.ID.ValueString() != "456" || state.Status.ValueInt64() != 1 || !state.ScheduledStartTime.Equal(model.ScheduledStartTime) {
		t.Fatalf("lost created event on status error: %#v", state)
	}
}

func TestScheduledEventAndStageImportValidation(t *testing.T) {
	for _, tc := range []struct {
		resource frameworkresource.ResourceWithImportState
		id       string
	}{
		{&scheduledEventResource{}, "123/"},
		{&scheduledEventResource{}, "456"},
		{&scheduledEventResource{}, "../456"},
		{&scheduledEventExceptionResource{}, "123/456/789"},
		{&scheduledEventExceptionResource{}, "123/456//2030-07-01T18:00:00Z"},
		{&scheduledEventExceptionResource{}, "123/456/789/not-a-date"},
		{&stageInstanceResource{}, "123/456"},
		{&stageInstanceResource{}, ""},
	} {
		var resp frameworkresource.ImportStateResponse
		tc.resource.ImportState(t.Context(), frameworkresource.ImportStateRequest{ID: tc.id}, &resp)
		if !resp.Diagnostics.HasError() {
			t.Errorf("accepted invalid import ID %q for %T", tc.id, tc.resource)
		}
	}
}

func TestAccScheduledEventImportedSeries(t *testing.T) {
	const rn = "discord_scheduled_event.series"
	var mu sync.Mutex
	var patches int
	event := map[string]any{
		"id": "456", "guild_id": "123", "entity_type": 2, "privacy_level": 2, "channel_id": "333", "status": 1,
		"name": "Imported", "scheduled_start_time": "2030-07-01T18:00:00Z",
		"recurrence_rule": map[string]any{"start": "2030-07-01T18:00:00Z", "frequency": 2, "interval": 1, "by_weekday": []int{0}, "end": "2031-07-01T18:00:00Z", "timezone": "UTC"},
	}
	newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path != eventTestPath {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(400)
			return
		}
		switch r.Method {
		case http.MethodGet:
		case http.MethodPatch:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			patches++
			switch patches {
			case 1:
				if len(body) != 1 || body["name"] != "Renamed" {
					t.Errorf("title-only update changed series: %v", body)
				}
			case 2:
				if value, ok := body["recurrence_rule"]; !ok || value != nil || len(body) != 1 {
					t.Errorf("expected explicit recurrence removal: %v", body)
				}
			default:
				t.Errorf("unexpected PATCH %v", body)
			}
			for k, v := range body {
				event[k] = v
			}
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected method %s", r.Method)
			w.WriteHeader(400)
			return
		}
		writeJSON(w, http.StatusOK, event)
	})
	cfg := func(name, extra string) string {
		return fmt.Sprintf(`
resource "discord_scheduled_event" "series" {
    server_id = "123"
    name = %q
    entity_type = 2
    channel_id = "333"
    scheduled_start_time = "2030-07-01T18:00:00Z"
    %s
}
`, name, extra)
	}
	const clearRule = "clear_recurrence_rule = true"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg("Imported", ""), ImportState: true, ImportStateId: "123/456", ImportStatePersist: true, ResourceName: rn},
			{Config: cfg("Imported", ""), PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: cfg("Renamed", ""), Check: resource.TestCheckResourceAttrSet(rn, "recurrence_rule_json")},
			{Config: cfg("Renamed", clearRule), Check: resource.TestCheckNoResourceAttr(rn, "recurrence_rule_json")},
			{Config: cfg("Renamed", clearRule), PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if patches != 2 {
		t.Fatalf("expected rename and clear, got %d patches", patches)
	}
}

func TestScheduledEventRecurrenceConflict(t *testing.T) {
	assertResourceValidation(t, "scheduled_event", `{
        "server_id":"123","entity_type":2,"channel_id":"333","name":"Test","scheduled_start_time":"2030-07-01T18:00:00Z",
        "recurrence_rule_json":"{\"frequency\":3,\"start\":\"2030-07-01T18:00:00Z\"}","clear_recurrence_rule":true
    }`, "Conflicting recurrence settings")
}

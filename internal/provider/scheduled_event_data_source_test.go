package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

const eventTestPath = "/guilds/123/scheduled-events/456"

func newEventTestServer(t *testing.T, handler http.HandlerFunc) *client.Client {
	t.Helper()
	srv := mockProviderAPI(t, handler)
	return client.New(srv.URL, "test", "")
}

func TestAccScheduledEventDataSources(t *testing.T) {
	const event = `{"id":"456","guild_id":"123","name":"Town Hall","channel_id":null,"entity_type":3,"entity_id":null,"entity_metadata":{"location":"Community center"},"creator_id":"789","status":1,"privacy_level":2,"scheduled_start_time":"2030-07-01T18:00:00Z","scheduled_end_time":"2030-07-01T19:00:00Z","recurrence_rule":{"frequency":2,"interval":1,"start":"2030-07-01T18:00:00Z","by_weekday":[0]},"user_count":3,"user_rsvp":{"response":1},"guild_scheduled_event_exceptions":[{"event_id":"456","event_exception_id":"555","scheduled_start_time":null,"scheduled_end_time":null,"is_canceled":true}]}`
	newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("unexpected mutation %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case eventTestPath, "/guilds/123/scheduled-events":
			if r.URL.Query().Get("with_user_count") != "true" {
				t.Error("missing with_user_count")
			}
			if r.URL.Path == eventTestPath {
				fmt.Fprint(w, event)
			} else {
				fmt.Fprint(w, "["+event+"]")
			}
		case eventTestPath + "/users/counts":
			if ids := r.URL.Query()["guild_scheduled_event_exception_ids"]; !slices.Equal(ids, []string{"555", "556"}) {
				t.Errorf("unexpected exception IDs %v", ids)
			}
			fmt.Fprint(w, `{"guild_scheduled_event_count":3,"guild_scheduled_event_exception_counts":{"555":0,"556":2}}`)
		case eventTestPath + "/555/users":
			q := r.URL.Query()
			if q.Get("limit") != "5" || q.Get("before") != "888" || q.Get("with_member") != "true" {
				t.Errorf("unexpected parameters %v", q)
			}
			fmt.Fprint(w, `[{"guild_scheduled_event_id":"456","guild_scheduled_event_exception_id":"555","user_id":"777","response":0,"member":{"nick":"John","roles":["987"]}}]`)
		case eventTestPath + "/users":
			fmt.Fprint(w, `[{"guild_scheduled_event_id":"456","user":{"id":"888","username":"tim","global_name":"Tim"}}]`)
		case "/stage-instances/333":
			fmt.Fprint(w, `{"guild_id":"123","channel_id":"333","id":"444","topic":"Live","privacy_level":2,"guild_scheduled_event_id":"456","discoverable_disabled":true}`)
		default:
			t.Errorf("unexpected path %s", r.URL)
			http.NotFound(w, r)
		}
	})
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{{
			Config: `
data "discord_scheduled_event" "meeting" {
  server_id = "123"
  event_id  = "456"
}
data "discord_scheduled_events" "all" {
  server_id = "123"
}
data "discord_scheduled_event_user_counts" "meeting" {
  server_id     = "123"
  event_id      = "456"
  exception_ids = ["556", "555"]
}
data "discord_scheduled_event_users" "meeting" {
  server_id = "123"
  event_id  = "456"
}
data "discord_scheduled_event_users" "occurrence" {
  server_id    = "123"
  event_id     = "456"
  exception_id = "555"
  with_member  = true
  before       = "888"
  limit        = 5
}
data "discord_stage_instance" "live" {
  channel_id = "333"
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.discord_scheduled_event.meeting", "creator_id", "789"),
				resource.TestCheckResourceAttr("data.discord_scheduled_event.meeting", "location", "Community center"),
				resource.TestCheckResourceAttr("data.discord_scheduled_event.meeting", "user_count", "3"),
				resource.TestCheckResourceAttr("data.discord_scheduled_event.meeting", "user_rsvp", "1"),
				resource.TestCheckResourceAttr("data.discord_scheduled_event.meeting", "exceptions.0.is_canceled", "true"),
				resource.TestCheckResourceAttrSet("data.discord_scheduled_event.meeting", "recurrence_rule_json"),
				resource.TestCheckResourceAttr("data.discord_scheduled_events.all", "events.0.id", "456"),
				resource.TestCheckResourceAttr("data.discord_scheduled_events.all", "events.0.exceptions.0.id", "555"),
				resource.TestCheckResourceAttr("data.discord_scheduled_event_user_counts.meeting", "user_count", "3"),
				resource.TestCheckResourceAttr("data.discord_scheduled_event_user_counts.meeting", "exception_counts.555", "0"),
				resource.TestCheckResourceAttr("data.discord_scheduled_event_users.meeting", "users.0.user_id", "888"),
				resource.TestCheckResourceAttr("data.discord_scheduled_event_users.meeting", "users.0.username", "tim"),
				resource.TestCheckResourceAttr("data.discord_scheduled_event_users.occurrence", "users.0.response", "0"),
				resource.TestCheckResourceAttr("data.discord_scheduled_event_users.occurrence", "users.0.nick", "John"),
				resource.TestCheckResourceAttr("data.discord_scheduled_event_users.occurrence", "users.0.exception_id", "555"),
				resource.TestCheckTypeSetElemAttr("data.discord_scheduled_event_users.occurrence", "users.0.roles.*", "987"),
				resource.TestCheckResourceAttr("data.discord_stage_instance.live", "id", "444"),
				resource.TestCheckResourceAttr("data.discord_stage_instance.live", "guild_scheduled_event_id", "456"),
				resource.TestCheckResourceAttr("data.discord_stage_instance.live", "discoverable_disabled", "true"),
			),
		}},
	})
}

func TestScheduledEventUsersPagination(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(fmt.Sprintf("stale=%v", stale), func(t *testing.T) {
			const base = uint64(10000000000000000000)
			cursor := strconv.FormatUint(base+100, 10)
			c := newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != eventTestPath+"/users" || r.URL.Query().Get("limit") != "100" {
					t.Errorf("unexpected page request %s", r.URL)
				}
				after := r.URL.Query().Get("after")
				switch after {
				case cursor:
					if !stale {
						fmt.Fprintf(w, `[{"user_id":"%d","response":1}]`, base+101)
						return
					}
				case "":
				default:
					t.Errorf("unexpected cursor %q", after)
					http.NotFound(w, r)
					return
				}
				users := make([]map[string]any, 100)
				for i := range users {
					users[i] = map[string]any{"user": map[string]string{"id": strconv.FormatUint(base+uint64(i)+1, 10)}}
				}
				json.NewEncoder(w).Encode(users)
			})
			d := scheduledEventUsersDataSource{scheduledEventReader{client: c}}
			users, err := d.list(t.Context(), scheduledEventUsersModel{ServerID: types.StringValue("123"), EventID: types.StringValue("456")})
			if stale {
				if err == nil || !strings.Contains(err.Error(), "did not advance") {
					t.Fatalf("expected a stale cursor diagnostic, got %v", err)
				}
			} else if err != nil || len(users) != 101 || users[100].UserID != "10000000000000000101" {
				t.Fatalf("got %d users, error %v", len(users), err)
			}
		})
	}
}

func TestScheduledEventDataSourceValidation(t *testing.T) {
	server, err := testAccProtoV6ProviderFactories()["discord"]()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, extra, want string }{
		{"users", `"after":"123","before":"456"`, "Conflicting pagination cursors"},
		{"users", `"limit":101`, "Invalid value"},
		{"users", `"exception_id":"12/34"`, "Invalid Discord ID"},
		{"user_counts", `"exception_ids":["1","bad"]`, "Invalid exception ID"},
		{"user_counts", `"exception_ids":["1","2","3","4","5","6","7","8","9","10","11"]`, "Too many scheduled event exceptions"},
	} {
		config := fmt.Sprintf(`{"server_id":"123","event_id":"456",%s}`, tc.extra)
		resp, err := server.ValidateDataResourceConfig(t.Context(), &tfprotov6.ValidateDataResourceConfigRequest{
			TypeName: "discord_scheduled_event_" + tc.name,
			Config:   &tfprotov6.DynamicValue{JSON: []byte(config)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(resp.Diagnostics, func(d *tfprotov6.Diagnostic) bool {
			return d.Severity == tfprotov6.DiagnosticSeverityError && d.Summary == tc.want
		}) {
			t.Errorf("expected diagnostic %q for %s, got %v", tc.want, config, resp.Diagnostics)
		}
	}
}

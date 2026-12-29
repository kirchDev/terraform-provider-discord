package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	testingresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccStageInstanceResource(t *testing.T) {
	const rn = "discord_stage_instance.live"
	var mu sync.Mutex
	var live map[string]any
	var posts, patches, deletes int
	newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /stage-instances":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("stage POST failed to decode: %v", err)
			}
			posts++
			eventID := "456"
			if posts == 4 {
				eventID = "457"
			}
			if live != nil || body["channel_id"] != "333" || body["privacy_level"] != float64(2) || body["guild_scheduled_event_id"] != eventID || body["send_start_notification"] != (posts <= 2) {
				t.Errorf("unexpected create request %d: %v", posts, body)
			}
			delete(body, "send_start_notification")
			body["guild_id"] = "123"
			body["id"] = fmt.Sprint(700 + posts)
			body["discoverable_disabled"] = true
			live = body
		case "GET /stage-instances/333":
			if live == nil {
				http.NotFound(w, r)
				return
			}
		case "PATCH /stage-instances/333":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("stage PATCH failed to decode: %v", err)
			}
			patches++
			if len(body) != 1 || body["topic"] != "Updated" {
				t.Errorf("unexpected update request %v", body)
			}
			live["topic"] = body["topic"]
		case "DELETE /stage-instances/333":
			live = nil
			deletes++
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected stage request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(live)
	})
	autoClose := func() {
		mu.Lock()
		defer mu.Unlock()
		live = nil
	}
	cfg := func(topic, eventID string, notify bool) string {
		return fmt.Sprintf(`
resource "discord_stage_instance" "live" {
  channel_id               = "333"
  topic                    = %q
  guild_scheduled_event_id = %q
  send_start_notification  = %t
}
`, topic, eventID, notify)
	}
	testingresource.Test(t, testingresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []testingresource.TestStep{
			{
				Config: cfg("Town hall", "456", true),
				Check: testingresource.ComposeAggregateTestCheckFunc(
					testingresource.TestCheckResourceAttr(rn, "id", "701"),
					testingresource.TestCheckResourceAttr(rn, "server_id", "123"),
					testingresource.TestCheckResourceAttr(rn, "privacy_level", "2"),
					testingresource.TestCheckResourceAttr(rn, "guild_scheduled_event_id", "456"),
					testingresource.TestCheckResourceAttr(rn, "send_start_notification", "true"),
				),
			},
			{
				ResourceName: rn, ImportState: true, ImportStateVerify: true,
				ImportStateId: "333", ImportStateVerifyIgnore: []string{"send_start_notification"},
			},
			{
				PreConfig: autoClose,
				Config:    cfg("Town hall", "456", true),
				Check:     testingresource.TestCheckResourceAttr(rn, "id", "702"),
			},
			{
				Config: cfg("Town hall", "456", false),
				Check:  testingresource.TestCheckResourceAttr(rn, "id", "702"),
			},
			{
				PreConfig: autoClose,
				Config:    cfg("Town hall", "456", false),
				Check:     testingresource.TestCheckResourceAttr(rn, "id", "703"),
			},
			{
				Config: cfg("Updated", "456", false),
				Check:  testingresource.TestCheckResourceAttr(rn, "topic", "Updated"),
			},
			{
				Config: cfg("Updated", "457", false),
				Check:  testingresource.TestCheckResourceAttr(rn, "id", "704"),
			},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if posts != 4 || patches != 1 || deletes != 2 {
		t.Errorf("unexpected create/update/delete counts %d/%d/%d", posts, patches, deletes)
	}
}

func TestStageInstancePrivacyAndTopic(t *testing.T) {
	assertResourceValidation(t, "stage_instance", `{"channel_id":"333","topic":"Town Hall","send_start_notification":true}`, "", "Repeated @everyone notifications", "MENTION_EVERYONE")
	ctx := t.Context()
	r := &stageInstanceResource{}
	var out resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &out)
	if diags := out.Schema.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	for _, tc := range []struct {
		topic            string
		level            int64
		warnings, errors int
	}{
		{"Town Hall", 1, 1, 0},
		{"Town Hall", 2, 0, 0},
		{"", 2, 0, 1},
		{fmt.Sprintf("%0121d", 0), 2, 0, 1},
	} {
		st := tfsdk.State{Schema: out.Schema}
		if diags := st.Set(ctx, &stageInstanceResourceModel{ChannelID: types.StringValue("333"), Topic: types.StringValue(tc.topic), PrivacyLevel: types.Int64Value(tc.level)}); diags.HasError() {
			t.Fatal(diags)
		}
		var resp resource.ValidateConfigResponse
		r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config(st)}, &resp)
		if resp.Diagnostics.WarningsCount() != tc.warnings || resp.Diagnostics.ErrorsCount() != tc.errors {
			t.Errorf("stage validation for privacy %d, topic %q: %v", tc.level, tc.topic, resp.Diagnostics)
		}
	}
}

func TestAccStageInstanceRejectsInvalidPrivacy(t *testing.T) {
	newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("bad stage privacy reached Discord")
		w.WriteHeader(http.StatusBadRequest)
	})
	testingresource.Test(t, testingresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []testingresource.TestStep{{
			Config: `resource "discord_stage_instance" "bad" {
  channel_id    = "333"
  topic         = "Town hall"
  privacy_level = 3
}`,
			ExpectError: regexp.MustCompile(`must be one of`),
		}},
	})
}

func TestStageInstanceDoesNotDeleteNewStage(t *testing.T) {
	ctx := t.Context()
	c := newEventTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/stage-instances/333" {
			t.Errorf("unexpected request to replacement stage %s %s", r.Method, r.URL)
		}
		fmt.Fprint(w, `{"id":"702","guild_id":"123","channel_id":"333","topic":"Another stage","privacy_level":2}`)
	})
	stage := &stageInstanceResource{client: c}
	var schemaResp resource.SchemaResponse
	stage.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	st := tfsdk.State{Schema: schemaResp.Schema}
	if diags := st.Set(ctx, &stageInstanceResourceModel{ChannelID: types.StringValue("333"), ID: types.StringValue("701")}); diags.HasError() {
		t.Fatal(diags)
	}
	resp := resource.ReadResponse{State: st}
	stage.Read(ctx, resource.ReadRequest{State: st}, &resp)
	if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
		t.Errorf("expected removal of the closed stage: %v", resp.Diagnostics)
	}
	var deleted resource.DeleteResponse
	stage.Delete(ctx, resource.DeleteRequest{State: st}, &deleted)
	if deleted.Diagnostics.HasError() {
		t.Error(deleted.Diagnostics)
	}
}

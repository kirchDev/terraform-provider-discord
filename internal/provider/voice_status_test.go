package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestVoiceStatusValidationAndPartialCreate(t *testing.T) {
	for _, n := range []int{500, 501} {
		want := ""
		if n == 501 {
			want = "Invalid string length"
		}
		assertResourceValidation(t, "voice_channel", fmt.Sprintf(`{"server_id":"3","name":"hall","status":%q}`, strings.Repeat("🎙", n)), want)
	}
	server := providerProtocol(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "POST /guilds/3/channels":
			fmt.Fprint(w, `{"id":"7","guild_id":"3","type":2}`)
		case "PUT /channels/7/voice-status":
			http.Error(w, `{"code":50013}`, http.StatusForbidden)
		default:
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	config := protocolValue(`{"server_id":"3","name":"hall","status":"Meeting"}`)
	result, err := server.ApplyResourceChange(t.Context(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: "discord_voice_channel", PriorState: protocolValue("null"), Config: config, PlannedState: config,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertProtocolErrors(t, result.Diagnostics, "Unable to set voice channel status")
	state := resourceState(t, NewVoiceChannelResource(), "{}")
	state.Raw, err = result.NewState.Unmarshal(state.Schema.Type().TerraformType(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	var id types.String
	if d := state.GetAttribute(t.Context(), path.Root("id"), &id); d.HasError() || id.ValueString() != "7" {
		t.Fatalf("lost channel ID (%v): %v", id, d)
	}
}

func TestAccVoiceChannelStatus(t *testing.T) {
	var puts, patches atomic.Int32
	name := "hall"
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "POST /guilds/3/channels", "PATCH /channels/7":
			var body map[string]any
			if err := json.NewDecoder(q.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if _, ok := body["status"]; ok {
				t.Error("status sent to channel endpoint")
			}
			if q.Method == "PATCH" {
				if patches.Add(1) != 1 || body["name"] != "stage-door" {
					t.Errorf("unexpected channel patch %v", body)
				}
				name = "stage-door"
			}
		case "GET /channels/7":
		case "PUT /channels/7/voice-status":
			var body map[string]any
			if err := json.NewDecoder(q.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			value, ok := body["status"]
			n := puts.Add(1)
			if len(body) != 1 || !ok || n == 1 && value != "Meeting" || n == 2 && value != "Questions" || n == 3 && value != nil || n > 3 {
				t.Errorf("unexpected status PUT %d %v", n, body)
			}
			w.WriteHeader(204)
			return
		case "DELETE /channels/7":
			w.WriteHeader(204)
			return
		default:
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(400)
			return
		}
		fmt.Fprintf(w, `{"id":"7","guild_id":"3","type":2,"name":%q,"bitrate":64000,"video_quality_mode":1}`, name)
	})
	cfg := func(name, status string) string {
		return fmt.Sprintf(`
resource "discord_voice_channel" "example" {
 server_id = "3"
 name = %q
 %s
}`, name, status)
	}
	const rn = "discord_voice_channel.example"
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: cfg("hall", `status = "Meeting"`), Check: resource.TestCheckResourceAttr(rn, "status", "Meeting")},
		{Config: cfg("hall", `status = "Meeting"`), PlanOnly: true},
		{ResourceName: rn, ImportState: true, ImportStateId: "7", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"status", "sync_perms_with_category"}},
		{Config: cfg("hall", `status = "Questions"`)},
		{Config: cfg("stage-door", `status = "Questions"`)},
		{Config: cfg("stage-door", `status = ""`)},
		{Config: cfg("stage-door", ""), Check: resource.TestCheckNoResourceAttr(rn, "status")},
	}})
	if puts.Load() != 3 || patches.Load() != 1 {
		t.Errorf("status changes %d, channel patches %d", puts.Load(), patches.Load())
	}
}

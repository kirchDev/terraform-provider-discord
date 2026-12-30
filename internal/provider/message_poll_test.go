package provider

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestMessagePollValidation(t *testing.T) {
	for _, tc := range []struct {
		value, want string
	}{
		{`{"question":"Q","answers":[{"text":"A"},{"text":"B","emoji_name":"✅"}],"duration_hours":768}`, ""},
		{`{"question":"Q","answers":[{"text":"A","emoji_id":"123","emoji_name":"✅"}]}`, "Invalid poll emoji"},
		{`{"question":"Q","answers":[{"text":"A","emoji_name":""}]}`, "Invalid poll emoji"},
		{`{"question":"Q","answers":[{"text":"A"}],"duration_hours":769}`, "must be between"},
		{`{"question":"Q","answers":[]}`, "Invalid poll answers"},
		{`{"question":"Q","answers":[null]}`, "Invalid poll answer"},
		{`{"question":"Q","answers":[{"text":""}]}`, "Invalid string length"},
		{`{"question":"Q","answers":[{"text":"` + strings.Repeat("x", 56) + `"}]}`, "Invalid string length"},
		{`{"question":"` + strings.Repeat("x", 301) + `","answers":[{"text":"A"}]}`, "Invalid string length"},
		{`{"question":"Q","answers":[{"text":"A"}]},"is_components_v2":true`, "Incompatible message poll"},
		{`{"question":"Q","answers":[{"text":"A"}]},"forward_channel_id":"3","forward_message_id":"7"`, "Incompatible forward content"},
	} {
		assertResourceValidation(t, "message", `{"channel_id":"3","poll":`+tc.value+"}", tc.want)
	}
}

func TestAccMessagePoll(t *testing.T) {
	var posts, edits, removals atomic.Int32
	var message map[string]any
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /users/@me":
			fmt.Fprint(w, `{"id":"2"}`)
			return
		case "POST /channels/3/messages":
			body := decodeObject(q)
			expectNoMentions(t, body)
			if posts.Add(1) != 1 {
				t.Error("poll was recreated")
			}
			expected := map[string]any{
				"question": map[string]any{"text": "When?"},
				"answers": []any{
					map[string]any{"poll_media": map[string]any{"text": "am", "emoji": map[string]any{"name": "🌅"}}},
					map[string]any{"poll_media": map[string]any{"text": "pm", "emoji": map[string]any{"id": "9007199254740993"}}}},
				"duration": float64(48), "allow_multiselect": true,
			}
			if !reflect.DeepEqual(body["poll"], expected) {
				t.Errorf("poll payload: %v", body)
			}
			message = map[string]any{"id": "7", "channel_id": "3", "author": map[string]string{"id": "2"}, "poll": map[string]any{
				"question": expected["question"], "answers": []any{map[string]int{"answer_id": 7}, map[string]int{"answer_id": 15}}, "expiry": "2025-01-02T10:00:00Z", "results": map[string]bool{"is_finalized": true}}}
		case "GET /channels/3/messages/7":
		case "PATCH /channels/3/messages/7":
			body := decodeObject(q)
			if _, ok := body["poll"]; ok || edits.Add(1) != 1 || body["content"] != "Results" {
				t.Errorf("unexpected poll edit %v", body)
			}
			message["content"] = body["content"]
		case "DELETE /channels/3/messages/7":
			removals.Add(1)
			w.WriteHeader(204)
			return
		default:
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(400)
			return
		}
		writeJSON(w, 200, message)
	})
	const first = `
resource "discord_message" "poll" {
 channel_id = "3"
 poll = {
  question = "When?"
  answers = [{text="am",emoji_name="🌅"},{text="pm",emoji_id="9007199254740993"}]
  duration_hours = 48
  allow_multiselect = true
 }
}`
	const rn = "discord_message.poll"
	edited := strings.Replace(first, `channel_id = "3"`, "channel_id = \"3\"\n content = \"Results\"", 1)
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: first, Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(rn, "poll_finalized", "true"), resource.TestCheckResourceAttr(rn, "poll_answer_ids.1", "15"), resource.TestCheckResourceAttr(rn, "poll_expiry", "2025-01-02T10:00:00Z"))},
		{Config: first, PlanOnly: true},
		{ResourceName: rn, ImportState: true, ImportStateId: "3/7", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"poll."}},
		{Config: edited},
		{Config: edited, PlanOnly: true},
		{Config: strings.Replace(edited, "48", "24", 1), PlanOnly: true, ExpectNonEmptyPlan: true},
	}})
	if posts.Load() != 1 || edits.Load() != 1 || removals.Load() != 1 {
		t.Errorf("%d poll posts, %d edits, %d deletes", posts.Load(), edits.Load(), removals.Load())
	}
}

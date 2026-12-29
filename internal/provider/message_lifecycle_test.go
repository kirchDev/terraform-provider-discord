package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func expectNoMentions(t *testing.T, body map[string]any) {
	t.Helper()
	if !reflect.DeepEqual(body["allowed_mentions"], map[string]any{"parse": []any{}, "replied_user": false}) {
		t.Errorf("default mentions policy missing: %v", body)
	}
}

func TestAccMessageComponentsMigration(t *testing.T) {
	const extraFlag = 1 << 20
	var writes []string
	var message map[string]any
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		if q.Method != "GET" {
			writes = append(writes, q.Method)
		}
		switch q.Method + " " + q.URL.Path {
		case "GET /users/@me":
			fmt.Fprint(w, `{"id":"2"}`)
		case "POST /channels/3/messages":
			body := decodeObject(q)
			expectNoMentions(t, body)
			ref, _ := body["message_reference"].(map[string]any)
			if body["content"] != "@everyone" || ref["message_id"] != "8" || ref["type"] != float64(0) || ref["fail_if_not_exists"] != true || body["flags"] != float64(messageSuppressNotifications) || !reflect.DeepEqual(body["sticker_ids"], []any{"12"}) {
				t.Errorf("unexpected create: %v", body)
			}
			message = map[string]any{"id": "7", "channel_id": "3", "author": map[string]string{"id": "2"}, "type": 19, "message_reference": ref, "content": body["content"], "embeds": body["embeds"], "flags": messageSuppressNotifications | extraFlag, "sticker_items": []map[string]string{{"id": "12"}}}
			writeJSON(w, 200, message)
		case "GET /channels/3/messages/7":
			writeJSON(w, 200, message)
		case "PATCH /channels/3/messages/7":
			body := decodeObject(q)
			if _, ok := body["message_reference"]; ok {
				t.Errorf("reply reference was resent: %v", body)
			}
			switch len(writes) {
			case 2:
				if !reflect.DeepEqual(body["allowed_mentions"], map[string]any{"parse": []any{}, "roles": []any{"9"}, "replied_user": true}) || body["content"] != "Hi <@&9>" || body["flags"] != float64(messageSuppressNotifications|extraFlag|messageSuppressEmbeds) {
					t.Errorf("wrong edit %v", body)
				}
			case 3:
				expectNoMentions(t, body)
				if text, present := body["content"]; !present || text != nil || !reflect.DeepEqual(body["embeds"], []any{}) || !reflect.DeepEqual(body["sticker_ids"], []any{}) || body["flags"] != float64(messageSuppressNotifications|extraFlag|messageComponentsV2) {
					t.Errorf("wrong conversion %v", body)
				}
				if _, ok := body["poll"]; ok {
					t.Errorf("reset absent poll %v", body)
				}
				delete(message, "sticker_items")
				rows, ok := body["components"].([]any)
				if !ok || len(rows) != 1 {
					t.Errorf("missing components %v", body)
					w.WriteHeader(400)
					return
				}
				rows[0].(map[string]any)["id"] = 1
			default:
				t.Errorf("unexpected extra edit: %v", body)
			}
			maps.Copy(message, body)
			writeJSON(w, 200, message)
		case "DELETE /channels/3/messages/7":
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	const rn = "discord_message.rules"
	const start = `resource "discord_message" "rules" {
 channel_id = "3"
 reply_to_message_id = "8"
 suppress_notifications = true
`
	const legacy = start + `
 content = "@everyone"
 embeds = [{title="Rules",fields=[{name="Start",value="Here"}]}]
 sticker_ids = ["12"]
}`
	const edit = start + `
 content = "Hi <@&9>"
 allowed_mentions = { roles = ["9"], replied_user = true }
 suppress_embeds = true
}`
	const v2 = start + `
 is_components_v2 = true
 suppress_embeds = false
 components_json = <<-JSON
` + componentExample + `
JSON
}`
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: legacy, Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "reply_to_message_id", "8"), resource.TestCheckResourceAttr(rn, "embeds.0.fields.0.inline", "false"), resource.TestCheckResourceAttr(rn, "author_id", "2"))},
		{Config: legacy, PlanOnly: true},
		{Config: legacy, ResourceName: rn, ImportState: true, ImportStateId: "3/7", ImportStateVerify: true},
		{Config: edit, Check: resource.TestCheckResourceAttr(rn, "suppress_embeds", "true")},
		{Config: v2, Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "is_components_v2", "true"), resource.TestCheckResourceAttr(rn, "embeds.#", "0"), resource.TestCheckResourceAttr(rn, "sticker_ids.#", "0"), resource.TestCheckResourceAttr(rn, "components_json", componentExample+"\n"))},
		{Config: v2, PlanOnly: true},
		{Config: legacy, PlanOnly: true, ExpectError: regexp.MustCompile("Components V2 cannot be disabled")},
	}})
	if !slices.Equal(writes, []string{"POST", "PATCH", "PATCH", "DELETE"}) {
		t.Fatalf("unexpected writes %v", writes)
	}
}

func parseMessageMultipart(t *testing.T, q *http.Request, names ...string) map[string]any {
	t.Helper()
	if err := q.ParseMultipartForm(1 << 20); err != nil {
		t.Errorf("multipart: %v", err)
		return nil
	}
	defer q.MultipartForm.RemoveAll()
	if len(q.MultipartForm.File) != len(names) {
		t.Errorf("expected %d files", len(names))
	}
	for i, name := range names {
		key := fmt.Sprintf("files[%d]", i)
		f, h, err := q.FormFile(key)
		if err != nil {
			t.Error(err)
			return nil
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil || h.Filename != name || h.Header.Get("Content-Type") == "" || len(data) == 0 {
			t.Errorf("invalid file part %s", key)
		}
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(q.FormValue("payload_json")), &body); err != nil {
		t.Error(err)
	}
	return body
}

func TestAccMessageAttachments(t *testing.T) {
	var message map[string]any
	var writes []string
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		if q.Method != "GET" {
			writes = append(writes, q.Method)
		}
		switch q.Method + " " + q.URL.Path {
		case "GET /users/@me":
			fmt.Fprint(w, `{"id":"2"}`)
		case "POST /channels/3/messages":
			body := parseMessageMultipart(t, q, "first.png", "second.png")
			expectNoMentions(t, body)
			if !reflect.DeepEqual(body["attachments"], []any{map[string]any{"id": float64(0), "filename": "first.png", "description": "First"}, map[string]any{"id": float64(1), "filename": "second.png", "is_spoiler": true}}) {
				t.Errorf("bad attachment placeholders %v", body)
			}
			message = map[string]any{"id": "7", "channel_id": "3", "author": map[string]string{"id": "2"}, "content": "Notes", "attachments": []any{map[string]any{"id": "8", "filename": "first.png", "size": 1, "description": "First"}, map[string]any{"id": "9", "filename": "second.png", "size": 1, "flags": 8}}}
			writeJSON(w, 200, message)
		case "GET /channels/3/messages/7":
			writeJSON(w, 200, message)
		case "PATCH /channels/3/messages/7":
			var body map[string]any
			switch len(writes) {
			case 2:
				body = parseMessageMultipart(t, q, "third.png")
				if !reflect.DeepEqual(body["attachments"], []any{map[string]any{"id": "8", "description": "Revised", "is_spoiler": true}, map[string]any{"id": float64(0), "filename": "third.png"}}) {
					t.Errorf("wrong retained ID or new index: %v", body)
				}
				message["attachments"] = []any{map[string]any{"id": "8", "filename": "first.png", "description": "Revised", "flags": 8}, map[string]any{"id": "10", "filename": "third.png"}}
			case 3:
				body = decodeObject(q)
				if _, ok := body["attachments"]; ok || body["content"] != "Changed" {
					t.Errorf("unmanaged attachments changed %v", body)
				}
				message["content"] = "Changed"
			case 4:
				body = decodeObject(q)
				if !reflect.DeepEqual(body["attachments"], []any{}) {
					t.Errorf("expected explicit removal %v", body)
				}
				message["attachments"] = []any{}
			default:
				t.Error("unexpected edit")
			}
			expectNoMentions(t, body)
			writeJSON(w, 200, message)
		case "DELETE /channels/3/messages/7":
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	const rn = "discord_message.example"
	const base = `resource "discord_message" "example" {
 channel_id = "3"
 content = "Notes"
`
	const first = base + ` files = [
 {filename = "first.png",data_uri = "data:image/png;base64,QQ==",description="First"},
 {filename = "second.png",data_uri = "data:image/png;base64,Qg==",is_spoiler=true}
 ]
}`
	const second = base + ` files = [
 {filename = "first.png",data_uri = "data:image/png;base64,QQ==",description="Revised",is_spoiler=true},
 {filename = "third.png",data_uri = "data:image/png;base64,Qw=="}
 ]
}`
	changed := strings.Replace(base, "Notes", "Changed", 1)
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: first, Check: resource.TestCheckResourceAttr(rn, "attachments.1.is_spoiler", "true")},
		{Config: first, PlanOnly: true},
		{Config: second, Check: resource.TestCheckResourceAttr(rn, "attachments.1.id", "10")},
		{Config: changed + "}", Check: resource.TestCheckResourceAttr(rn, "attachments.#", "2")},
		{Config: changed + " files=[]\n}", Check: resource.TestCheckResourceAttr(rn, "attachments.#", "0")},
		{Config: changed + " files=[]\n}", PlanOnly: true},
	}})
	if len(writes) != 5 {
		t.Fatal(writes)
	}
}

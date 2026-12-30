package provider

import (
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccMessageModes(t *testing.T) {
	for _, test := range []struct{ name, extra, key, value string }{
		{"forward", `forward_channel_id = "9"
 forward_message_id = "42"`, "forward_message_id", "42"},
		{"theme", `shared_client_theme = {colors=["AB1234","123456"],gradient_angle=360,base_mix=25,base_theme=1}`, "shared_client_theme.colors.1", "123456"},
		{"voice", `voice = {filename="message.ogg",data_uri="data:audio/ogg;base64,QQ==",duration_secs=1.5,waveform="AAEC"}`, "is_voice_message", "true"},
		{"suppressed", `suppress_embeds = true
 embeds = [{title="Rules",fields=[{name="Start",value="Here"}]}]`, "embeds.0.fields.0.inline", "false"},
	} {
		t.Run(test.name, func(t *testing.T) {
			msg := map[string]any{"id": "7", "channel_id": "3", "author": map[string]string{"id": "2"}}
			mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "GET /users/@me":
					fmt.Fprint(w, `{"id":"2"}`)
				case "POST /channels/3/messages":
					if test.name == "voice" {
						body := parseMessageMultipart(t, q, "message.ogg")
						if body["flags"] != float64(messageVoice) || len(body) != 2 || !reflect.DeepEqual(body["attachments"], []any{map[string]any{"id": float64(0), "filename": "message.ogg", "waveform": "AAEC", "duration_secs": 1.5}}) {
							t.Errorf("unexpected voice body %v", body)
						}
						msg["flags"] = messageVoice
						msg["attachments"] = []map[string]any{{"id": "17", "filename": "message.ogg", "duration_secs": 1.5}}
					} else {
						body := decodeObject(q)
						expectNoMentions(t, body)
						switch test.name {
						case "theme":
							if !reflect.DeepEqual(body["shared_client_theme"], map[string]any{"colors": []any{"AB1234", "123456"}, "gradient_angle": float64(360), "base_mix": float64(25), "base_theme": float64(1)}) {
								t.Errorf("invalid theme %v", body)
							}
							msg["shared_client_theme"] = body["shared_client_theme"]
						case "forward":
							if !reflect.DeepEqual(body["message_reference"], map[string]any{"type": float64(1), "message_id": "42", "channel_id": "9"}) {
								t.Errorf("bad forward %v", body)
							}
							msg["message_reference"] = body["message_reference"]
							msg["flags"] = 1 << 14
						case "suppressed":
							if body["flags"] != float64(messageSuppressEmbeds) || body["embeds"] == nil {
								t.Errorf("bad suppressed message %v", body)
							}
							msg["flags"] = messageSuppressEmbeds
						}
					}
					writeJSON(w, 200, msg)
				case "GET /channels/3/messages/7":
					writeJSON(w, 200, msg)
				case "DELETE /channels/3/messages/7":
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			cfg := fmt.Sprintf(`resource "discord_message" "m" {
 channel_id = "3"
 %s
}`, test.extra)
			const rn = "discord_message.m"
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
				{Config: cfg, Check: resource.TestCheckResourceAttr(rn, test.key, test.value)},
				{Config: cfg, PlanOnly: true},
			}})
		})
	}
}

func TestAccMessageEmptyCreation(t *testing.T) {
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		t.Errorf("unexpected %s %s", q.Method, q.URL)
		w.WriteHeader(400)
	})
	const base = `resource "discord_message" "m" {
 channel_id = "3"
}`
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: base, PlanOnly: true, ExpectError: regexp.MustCompile("Empty Discord message")},
		{Config: strings.Replace(base, "}", ` components_json = jsonencode([{type=10,content="Hi"}])
}`, 1), PlanOnly: true, ExpectError: regexp.MustCompile("Components V2 required")},
		{Config: strings.Replace(base, "}", ` files = [{id="8"}]
}`, 1), PlanOnly: true, ExpectError: regexp.MustCompile("Cannot retain an attachment")},
	}})
}

package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestThreadOriginValidation(t *testing.T) {
	const base = `{"channel_id":"3","name":"support",`
	assertResourceValidation(t, "thread", base+`"type":12,"message_id":"9"}`, "Conflicting thread origin")
	assertResourceValidation(t, "thread", base+`"message_id":"9","invitable":true}`, "", "Thread invitations setting ignored")
	assertResourceValidation(t, "thread", base+`"rate_limit_per_user":21601}`, "must be between")
	assertResourceValidation(t, "thread", base+`"type":12,"invitable":true}`, "")
}

func TestAccThreadOrigins(t *testing.T) {
	for _, tc := range []struct {
		name, extra, route string
		kind               int
	}{
		{"private", "type = 12\n invitable = true", "/channels/3/threads", 12},
		{"private_default", "type = 12", "/channels/3/threads", 12},
		{"legacy", "", "/channels/3/threads", 11},
		{"public", `message_id = "9"`, "/channels/3/messages/9/threads", 11},
		{"announcement", `type = 10
 message_id = "9"`, "/channels/3/messages/9/threads", 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ch map[string]any
			var meta map[string]any
			var created, deleted int
			mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /channels/3":
					fmt.Fprint(w, `{"id":"3","type":0}`)
				case "POST " + tc.route:
					created++
					body := decodeObject(r)
					if _, exists := body["type"]; strings.Contains(tc.route, "messages") && exists || !strings.Contains(tc.route, "messages") && body["type"] != float64(tc.kind) {
						t.Errorf("unexpected thread type: %v", body)
					}
					if _, exists := body["invitable"]; exists != (tc.kind == 12) || body["archived"] != nil || body["locked"] != nil {
						t.Errorf("unexpected create: %v", body)
					}
					if tc.name == "private_default" && body["invitable"] != false {
						t.Errorf("private invitable must default to false: %v", body)
					}
					meta = map[string]any{"archived": false, "locked": false, "auto_archive_duration": body["auto_archive_duration"], "invitable": body["invitable"]}
					ch = map[string]any{"id": "9", "owner_id": "4", "parent_id": "3", "guild_id": "2", "name": body["name"], "type": tc.kind, "rate_limit_per_user": body["rate_limit_per_user"], "thread_metadata": meta}
					writeJSON(w, 201, ch)
				case "GET /channels/9":
					if ch == nil {
						w.WriteHeader(404)
						return
					}
					writeJSON(w, 200, ch)
				case "PATCH /channels/9":
					for k, v := range decodeObject(r) {
						switch k {
						case "name", "rate_limit_per_user":
							ch[k] = v
						case "auto_archive_duration", "archived", "locked":
							meta[k] = v
						case "invitable":
							if tc.kind != 12 {
								t.Error("non-private thread received invitable")
							}
							meta[k] = v
						default:
							t.Errorf("unexpected PATCH field %s", k)
						}
					}
					writeJSON(w, 200, ch)
				case "DELETE /channels/9":
					deleted++
					ch = nil
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL)
					w.WriteHeader(400)
				}
			})
			const rn = "discord_thread.test"
			first := fmt.Sprintf(`
resource "discord_thread" "test" {
 channel_id = "3"
 name = "support"
 auto_archive_duration = 1440
 rate_limit_per_user = 5
 archived = true
 locked = true
 %s
}
`, tc.extra)
			second := strings.NewReplacer(`"support"`, `"discussion"`, " = true", " = false").Replace(first)
			steps := []resource.TestStep{
				{Config: first, Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "type", fmt.Sprint(tc.kind)), resource.TestCheckResourceAttr(rn, "locked", "true"), resource.TestCheckResourceAttr(rn, "archived", "true"), resource.TestCheckResourceAttr(rn, "owner_id", "4"),
				)},
				{Config: first, PlanOnly: true},
				{Config: second, Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "locked", "false"), resource.TestCheckResourceAttr(rn, "name", "discussion"))},
				{Config: second, PlanOnly: true},
				{ResourceName: rn, ImportState: true, ImportStateId: "9", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"message_id"}},
			}
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: steps})
			if created != 1 || deleted != 1 {
				t.Errorf("unexpected thread replacements: %d creates, %d deletes", created, deleted)
			}
		})
	}
}

func TestAccThreadImportSourceMessage(t *testing.T) {
	const cfg = `
resource "discord_thread" "existing" {
 channel_id = "3"
 message_id = "9"
 name = "support"
}
`
	mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /channels/3":
			fmt.Fprint(w, `{"id":"3","type":0}`)
		case "GET /channels/9":
			fmt.Fprint(w, `{"id":"9","name":"support","type":11,"parent_id":"3","thread_metadata":{"archived":false,"locked":false,"auto_archive_duration":1440}}`)
		case "DELETE /channels/9":
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected replacement: %s %s", r.Method, r.URL)
			w.WriteHeader(400)
		}
	})
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: cfg, ResourceName: "discord_thread.existing", ImportState: true, ImportStateId: "9", ImportStatePersist: true},
		{Config: cfg, Check: resource.TestCheckResourceAttr("discord_thread.existing", "message_id", "9")},
		{Config: cfg, PlanOnly: true},
	}})
}

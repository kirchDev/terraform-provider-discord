package provider

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccLobbyWebhook(t *testing.T) {
	for _, report := range []bool{true, false} {
		t.Run(fmt.Sprintf("reported=%t", report), func(t *testing.T) {
			const rn = "discord_lobby.test"
			const ds = "data.discord_lobby.current"
			const verified = "override_event_webhooks_url_verified"
			var mu sync.Mutex
			var current string
			var posts, patches, deletes int
			mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch q.Method + " " + q.URL.RequestURI() {
				case "GET /applications/@me":
					fmt.Fprint(w, `{"id":"30"}`)
					return
				case "POST /lobbies", "PATCH /lobbies/7":
					body := decodeObject(q)
					if len(body) != 1 || body[lobbyWebhookKey] == nil {
						t.Error("only the configured URL should be sent")
					}
					current, _ = body[lobbyWebhookKey].(string)
					if q.Method == "POST" {
						posts++
						if current != lobbyCallback || posts != 1 {
							t.Error("unexpected or repeated creation")
						}
						w.WriteHeader(201)
					} else {
						patches++
						if current != otherCallback {
							t.Error("unexpected lobby update")
						}
					}
					// Only the follow-up GET can confirm this API's writes.
					fmt.Fprint(w, lobbyReply(""))
				case "GET /lobbies/7":
					if deletes > 0 {
						http.Error(w, `{"code":10031}`, 404)
						return
					}
					extra := ""
					if report {
						extra = lobbyEcho(current)
					}
					fmt.Fprint(w, lobbyReply(extra))
				case "DELETE /lobbies/7":
					deletes++
					if current != otherCallback {
						t.Error("omission reset the callback")
					}
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			cfg := func(value string, include bool) string {
				argument := ""
				if value != "" {
					argument = fmt.Sprintf("override_event_webhooks_url = %q", value)
				}
				return fmt.Sprintf(`
resource "discord_lobby" "test" {
  application_id = "30"
  %s
}
data "discord_lobby" "current" {
  lobby_id = discord_lobby.test.id
  include_override_event_webhooks_url = %t
  depends_on = [discord_lobby.test]
}
`, argument, include)
			}
			check := func(value string, writes int) resource.TestCheckFunc {
				lookup := resource.TestCheckNoResourceAttr(ds, lobbyWebhookKey)
				if report {
					lookup = resource.TestCheckResourceAttr(ds, lobbyWebhookKey, value)
				}
				return resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "id", "7"),
					resource.TestCheckResourceAttr(rn, lobbyWebhookKey, value),
					resource.TestCheckResourceAttr(rn, verified, strconv.FormatBool(report)),
					lookup,
					func(*terraform.State) error {
						mu.Lock()
						defer mu.Unlock()
						if posts != 1 || patches != writes || deletes != 0 {
							return fmt.Errorf("lobby mutations: %d creates, %d updates, %d deletes", posts, patches, deletes)
						}
						return nil
					},
				)
			}
			create, update, omit := cfg(lobbyCallback, true), cfg(otherCallback, true), cfg("", false)
			steps := []resource.TestStep{
				{Config: create, Check: check(lobbyCallback, 0)},
				{Config: create, PlanOnly: true},
				{ResourceName: rn, ImportState: true, ImportStateId: "7", ImportStateVerify: true, ImportStateVerifyIgnore: []string{lobbyWebhookKey, verified}},
				{Config: update, Check: check(otherCallback, 1)},
				{Config: update, PlanOnly: true},
			}
			if report {
				drift := func() { mu.Lock(); defer mu.Unlock(); current = lobbyCallback }
				steps = append(steps,
					resource.TestStep{Config: update, PreConfig: drift, PlanOnly: true, ExpectNonEmptyPlan: true},
					resource.TestStep{Config: update, Check: check(otherCallback, 2)},
					resource.TestStep{Config: update, PlanOnly: true},
				)
			}
			steps = append(steps,
				resource.TestStep{Config: omit, Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(rn, lobbyWebhookKey),
					resource.TestCheckNoResourceAttr(rn, verified),
					resource.TestCheckNoResourceAttr(ds, lobbyWebhookKey),
				)},
				resource.TestStep{Config: omit, PlanOnly: true},
			)
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: steps,
				CheckDestroy: func(*terraform.State) error {
					mu.Lock()
					defer mu.Unlock()
					want := 1
					if report {
						want = 2
					}
					if posts != 1 || patches != want || deletes != 1 {
						return fmt.Errorf("unexpected create, update or delete count: %d, %d, %d", posts, patches, deletes)
					}
					return nil
				},
			})
		})
	}
}

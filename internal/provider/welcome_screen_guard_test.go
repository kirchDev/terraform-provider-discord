package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// The apply RPC can contain the raw configuration even when Terraform has
// replaced ignored paths with their prior values in the plan.
func TestWelcomeScreenPlannedUpdates(t *testing.T) {
	const (
		start  = `[{"channel_id":"4","description":"Start","emoji_id":null,"emoji_name":null}]`
		edited = `[{"channel_id":"4","description":"Start","emoji_id":null,"emoji_name":"!"}]`
		added  = `[{"channel_id":"4","description":"Start"},{"channel_id":"5","description":"Rules"}]`
	)
	screen := func(description string, enabled bool, channels string) string {
		return fmt.Sprintf(`{"server_id":"3","enabled":%t,"description":%q,"welcome_channels":%s}`, enabled, description, channels)
	}
	prior := screen("Hello", true, start)
	rename := screen("Changed", true, start)
	disable := screen("Hello", false, start)
	clear := screen("Hello", true, "[]")
	late := screen("Hello", true, added)
	const conflict = "new plan"
	for _, tc := range []struct {
		name, config, plan, live, patch, result, problem string
	}{
		{"ignored guild", strings.Replace(rename, `"server_id":"3"`, `"server_id":"9"`, 1),
			rename, prior, `{"description":"Changed"}`, rename, ""},
		{"ignored list and flag", screen("Changed", false, "[]"),
			rename, prior, `{"description":"Changed"}`, rename, ""},
		{"ignored description", screen("Ignored", false, start),
			disable, prior, `{"enabled":false}`, disable, ""},
		{"ignored channel description", screen("Hello", true, strings.Replace(edited, "Start", "Ignored", 1)),
			screen("Hello", true, edited), prior, `{"welcome_channels":` + edited + `}`, screen("Hello", true, edited), ""},
		{"explicit clear", clear, clear, prior, `{"welcome_channels":[]}`, clear, ""},
		{"list changed after plan", rename, rename, late, "", late, conflict},
		{"list changed before clear", clear, clear, late, "", late, conflict},
		{"flag changed after plan", rename, rename, disable, "", disable, conflict},
		{"description changed after plan", disable, disable, rename, "", rename, conflict},
		{"already applied", rename, rename, rename, "", rename, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var live map[string]any
			if err := json.Unmarshal([]byte(tc.live), &live); err != nil {
				t.Fatal(err)
			}
			var writes atomic.Int32
			server := providerProtocol(t, func(w http.ResponseWriter, req *http.Request) {
				switch req.Method + " " + req.URL.RequestURI() {
				case "GET /guilds/3":
					features := []string{"COMMUNITY"}
					if live["enabled"] == true {
						features = append(features, "WELCOME_SCREEN_ENABLED")
					}
					writeJSON(w, http.StatusOK, map[string]any{"features": features})
				case "PATCH /guilds/3/welcome-screen":
					writes.Add(1)
					body := decodeObject(req)
					if got, err := json.Marshal(body); err != nil || string(got) != tc.patch {
						t.Errorf("PATCH %s, want %q (marshal error %v)", got, tc.patch, err)
					}
					for k, v := range body {
						live[k] = v
					}
					fallthrough
				case "GET /guilds/3/welcome-screen":
					writeJSON(w, http.StatusOK, map[string]any{
						"description": live["description"], "welcome_channels": live["welcome_channels"],
					})
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			resp, err := server.ApplyResourceChange(t.Context(), &tfprotov6.ApplyResourceChangeRequest{
				TypeName: "discord_welcome_screen", PriorState: protocolValue(prior),
				Config: protocolValue(tc.config), PlannedState: protocolValue(tc.plan),
			})
			if err != nil {
				t.Fatal(err)
			}
			assertProtocolErrors(t, resp.Diagnostics, tc.problem)
			want := resourceState(t, NewWelcomeScreenResource(), tc.result)
			got, err := resp.NewState.Unmarshal(want.Raw.Type())
			if err != nil || !got.Equal(want.Raw) {
				t.Fatalf("state %s, want %s (unmarshal error %v)", got, want.Raw, err)
			}
			if n := writes.Load(); (tc.patch == "" && n != 0) || (tc.patch != "" && n != 1) {
				t.Fatalf("got %d PATCH requests, expected body %q", n, tc.patch)
			}
		})
	}
}

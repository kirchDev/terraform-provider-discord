package provider

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
)

func TestChannelCreateDiagnostics(t *testing.T) {
	const (
		post       = "POST /guilds/3/channels"
		read       = "GET /channels/7"
		put        = "PUT /channels/7/voice-status"
		final      = "Unable to read channel after create"
		status     = "Unable to set voice channel status"
		verify     = "Unable to verify newly created Discord channel"
		verifyText = "Unable to verify Discord text channel before syncing permissions"
		syncPerms  = `,"category":"4","sync_perms_with_category":true`
		voice      = `,"status":"Meeting"`
		forbidden  = `{"code":50013,"message":"https://private.invalid/?key=private"}`
		broken     = `{"id":"7","type":"private"}`
		saved      = `{"id":"7","server_id":"3"}`
	)
	once := []string{post, read}
	twice := []string{post, read, read}
	withStatus := []string{post, read, put}
	for _, tc := range []struct {
		name    string
		r       resource.Resource
		kind    int
		config  string
		calls   []string
		code    int
		body    string
		summary string
		want    string
	}{
		{"text", NewTextChannelResource(), 0, "", once, 403, forbidden, final, "HTTP 403 (code 50013)"},
		{"voice", NewVoiceChannelResource(), 2, "", twice, 404, `{"code":10003,"message":"private"}`, final, "HTTP 404 (code 10003)"},
		{"news", NewNewsChannelResource(), 5, "", twice, 400, `{"code":12345,"message":"private"}`, final, "HTTP 400 (code 12345)"},
		{"stage", NewStageChannelResource(), 13, "", twice, 403, forbidden, final, "HTTP 403 (code 50013)"},
		{"transport", NewTextChannelResource(), 0, "", once, 0, "", final, "Could not read"},
		{"syntax", NewTextChannelResource(), 0, "", once, 200, `{"private":`, final, "Could not decode"},
		{"wrong type", NewTextChannelResource(), 0, "", once, 200, `{"id":"7","guild_id":"3","type":5}`, final, "has type 5, expected type 0"},
		{"invalid permissions", NewTextChannelResource(), 0, `,"permissions":{}`, once, 200, `{"id":"7","guild_id":"3","type":0,"permission_overwrites":[{"id":"private","type":9}]}`, final, "Could not read"},
		{"text confirmation", NewTextChannelResource(), 0, syncPerms, once, 200, broken, verifyText, "Could not decode"},
		{"unbound confirmation", NewNewsChannelResource(), 5, "", once, 200, broken, verify, "Could not decode"},
		{"confirmation interrupted", NewStageChannelResource(), 13, "", once, 0, "", verify, "Could not read"},
		{"status denied", NewVoiceChannelResource(), 2, voice, withStatus, 403, forbidden, status, "HTTP 403 (code 50013)"},
		{"status interrupted", NewVoiceChannelResource(), 2, voice, withStatus, 0, "", status, "Could not confirm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var calls []string
			mockResource(t, tc.r, func(w http.ResponseWriter, q *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Connection", "close")
				call := q.Method + " " + q.URL.RequestURI()
				calls = append(calls, call)
				switch {
				case call == post:
					fmt.Fprint(w, `{"id":"7"}`)
				case call == read && len(calls) < len(tc.calls):
					fmt.Fprintf(w, `{"id":"7","guild_id":"3","type":%d}`, tc.kind)
				case tc.code == 0:
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					conn.Close()
				default:
					w.WriteHeader(tc.code)
					fmt.Fprint(w, tc.body)
				}
			})
			cfg := resourceState(t, tc.r, `{"server_id":"3","name":"hall"`+tc.config+"}")
			resp := resource.CreateResponse{State: resourceState(t, tc.r, "null")}
			tc.r.Create(t.Context(), resource.CreateRequest{Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg)}, &resp)
			mu.Lock()
			defer mu.Unlock()
			state := saved
			if tc.summary == verify {
				state = "null"
			}
			if !slices.Equal(calls, tc.calls) || !resp.State.Raw.Equal(resourceState(t, tc.r, state).Raw) {
				t.Fatalf("unexpected calls %v or saved state %v", calls, resp.State.Raw)
			}
			if len(resp.Diagnostics) != 1 || !resp.Diagnostics.HasError() || resp.Diagnostics[0].Summary() != tc.summary {
				t.Fatalf("expected one error %q, got %v", tc.summary, resp.Diagnostics)
			}
			detail := resp.Diagnostics[0].Detail()
			if !strings.Contains(detail, tc.want) || strings.Contains(detail, "private") || strings.Contains(detail, "127.0.0.1") {
				t.Errorf("expected safe diagnostic with %q, got %s", tc.want, detail)
			}
			switch tc.summary {
			case verify:
				if !strings.Contains(detail, "channel ID 7") || !strings.Contains(detail, "import it by ID") {
					t.Errorf("missing import guidance: %s", detail)
				}
			case verifyText:
				if !strings.Contains(detail, "The channel ID was saved. Permissions were not synced.") {
					t.Errorf("missing sync guidance: %s", detail)
				}
			case status:
				if !strings.Contains(detail, "channel ID was saved") || strings.Contains(detail, "retry") || strings.Contains(detail, "again") {
					t.Errorf("unexpected status guidance: %s", detail)
				}
			}
		})
	}
}

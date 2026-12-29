package provider

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestTypedChannelCreateConfirmation(t *testing.T) {
	const (
		post     = "POST /guilds/3/channels"
		read     = "GET /channels/7"
		parent   = "GET /channels/4"
		patch    = "PATCH /channels/7"
		status   = "PUT /channels/7/voice-status"
		base     = `{"id":"7","guild_id":"3","name":"hall","parent_id":"4","position":0,"flags":0`
		absent   = base + `}`
		null     = base + `,"type":null}`
		rejected = "Unexpected Discord channel identity"
	)
	for _, spec := range []struct {
		name        string
		kind        int
		newResource func() resource.Resource
	}{
		{"voice", channelTypeVoice, NewVoiceChannelResource},
		{"news", channelTypeNews, NewNewsChannelResource},
		{"stage", channelTypeStage, NewStageChannelResource},
	} {
		config := `{"server_id":"3","name":"hall","category":"4","sync_perms_with_category":true`
		normal := []string{post, parent, patch}
		if spec.kind == channelTypeVoice {
			config += `,"status":"Meeting"`
			normal = append(normal, status)
		}
		config += "}"
		normal = append(normal, read)
		confirmed := append([]string{post, read}, normal[1:]...)
		stopped := []string{post, read}
		refused := []string{post}
		valid := fmt.Sprintf(base+`,"type":%d}`, spec.kind)
		for _, tc := range []struct {
			name, created, channel string
			code                   int
			calls                  []string
			problem                string
		}{
			{"explicit", valid, valid, 200, normal, ""},
			{"omitted", absent, valid, 200, confirmed, ""},
			{"null", null, valid, 200, confirmed, ""},
			{"ID only", `{"id":"7"}`, valid, 200, confirmed, ""},
			{"zero", base + `,"type":0}`, valid, 200, refused, rejected},
			{"zero then null", base + `,"type":0,"type":null}`, valid, 200, refused, rejected},
			{"other type", base + `,"type":99}`, valid, 200, refused, rejected},
			{"wrong POST guild", `{"id":"7","guild_id":"9"}`, valid, 200, refused, rejected},
			{"bad POST ID", `{"id":"private","type":null}`, valid, 200, refused, rejected},
			{"missing on GET", absent, absent, 200, stopped, "Unable to verify"},
			{"null on GET", null, null, 200, stopped, "Unable to verify"},
			{"text on GET", absent, base + `,"type":0}`, 200, stopped, "Unable to verify"},
			{"wrong ID", null, strings.Replace(valid, `"id":"7"`, `"id":"8"`, 1), 200, stopped, "Unable to verify"},
			{"wrong guild", absent, strings.Replace(valid, `"guild_id":"3"`, `"guild_id":"9"`, 1), 200, stopped, "Unable to verify"},
			{"missing guild", null, strings.Replace(valid, `"guild_id":"3",`, "", 1), 200, stopped, "Unable to verify"},
			{"invalid JSON", absent, `{"private":`, 200, stopped, "Unable to verify"},
			{"forbidden", null, `{"code":50013,"message":"private"}`, 403, stopped, "HTTP 403"},
			{"not found", absent, `{"code":10003,"message":"private"}`, 404, stopped, "HTTP 404"},
		} {
			t.Run(spec.name+"/"+tc.name, func(t *testing.T) {
				r := spec.newResource()
				var mu sync.Mutex
				var calls []string
				mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
					mu.Lock()
					defer mu.Unlock()
					call := q.Method + " " + q.URL.RequestURI()
					calls = append(calls, call)
					switch call {
					case post:
						w.WriteHeader(http.StatusCreated)
						fmt.Fprint(w, tc.created)
					case read:
						w.WriteHeader(tc.code)
						fmt.Fprint(w, tc.channel)
					case parent:
						fmt.Fprint(w, `{"id":"4","guild_id":"3","type":4,"permission_overwrites":[]}`)
					case patch, status:
						w.WriteHeader(http.StatusNoContent)
					default:
						t.Errorf("unexpected request %s", call)
						w.WriteHeader(http.StatusBadRequest)
					}
				})
				cfg := resourceState(t, r, config)
				resp := resource.CreateResponse{State: resourceState(t, r, "null")}
				r.Create(t.Context(), resource.CreateRequest{Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg)}, &resp)
				mu.Lock()
				defer mu.Unlock()
				if !slices.Equal(calls, tc.calls) {
					t.Errorf("got %q, want %q", calls, tc.calls)
				}
				if tc.problem != "" {
					detail := fmt.Sprint(resp.Diagnostics.Errors())
					if !resp.State.Raw.IsNull() || !strings.Contains(detail, tc.problem) || strings.Contains(detail, "private") {
						t.Fatalf("expected no binding and %q, got %v", tc.problem, resp.Diagnostics)
					}
					if slices.Equal(tc.calls, stopped) && (!strings.Contains(detail, "channel ID 7") || !strings.Contains(detail, "import")) {
						t.Fatalf("missing recovery guidance for the POST ID: %s", detail)
					}
					return
				}
				if resp.Diagnostics.HasError() {
					t.Fatal(resp.Diagnostics)
				}
				for key, want := range map[string]string{"id": "7", "server_id": "3", "name": "hall"} {
					var got types.String
					if resp.State.GetAttribute(t.Context(), path.Root(key), &got).HasError() || got.ValueString() != want {
						t.Errorf("%s = %v, want %q", key, got, want)
					}
				}
			})
		}
	}
}

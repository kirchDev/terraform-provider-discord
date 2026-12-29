package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestCategorySyncSource(t *testing.T) {
	const (
		base  = `{"id":"4","guild_id":"3","type":4`
		list  = base + `,"permission_overwrites":`
		empty = list + `[]}`
		mixed = `[{"id":"3","type":0,"allow":"0","deny":"0"},{"id":"18446744073709551615","type":1,"allow":"18446744073709551616","deny":"1024"}]`
	)
	for _, tc := range []struct {
		name, parent, want string
	}{
		{"empty", empty, "[]"},
		{"everyone and member", list + mixed + "}", mixed},
		{"missing type", `{"id":"4","guild_id":"3","permission_overwrites":[]}`, ""},
		{"null type", strings.Replace(empty, `"type":4`, `"type":null`, 1), ""},
		{"voice", strings.Replace(empty, `"type":4`, `"type":2`, 1), ""},
		{"wrong ID", strings.Replace(empty, `"4"`, `"44"`, 1), ""},
		{"missing guild", `{"id":"4","type":4,"permission_overwrites":[]}`, ""},
		{"null guild", strings.Replace(empty, `"3"`, "null", 1), ""},
		{"missing overwrites", base + "}", ""},
		{"null overwrites", list + "null}", ""},
		{"duplicate identity", `{"id":"44",` + empty[1:], ""},
		{"duplicate overwrites", list + mixed + `,"permission_overwrites":[]}`, ""},
		{"obfuscated", base + `,"flags":131072,"permission_overwrites":[{"id":"3","type":0,"allow":"0","deny":"1024"}]}`, ""},
		{"null entry", list + "[null]}", ""},
		{"empty ID", list + `[{"id":"","type":0,"allow":"0","deny":"0"}]}`, ""},
		{"missing role type", strings.Replace(list+mixed+"}", `"type":0,`, "", 1), ""},
		{"null role type", strings.Replace(list+mixed+"}", `"type":0`, `"type":null`, 1), ""},
		{"unknown target", strings.Replace(list+mixed+"}", `"type":1`, `"type":9`, 1), ""},
		{"missing allow", strings.Replace(list+mixed+"}", `"allow":"0",`, "", 1), ""},
		{"null deny", strings.Replace(list+mixed+"}", `"deny":"0"`, `"deny":null`, 1), ""},
		{"invalid bits", strings.Replace(list+mixed+"}", `"1024"`, `"private-marker"`, 1), ""},
		{"duplicate target", strings.Replace(list+mixed+"}", `"18446744073709551615","type":1`, `"3","type":0`, 1), ""},
		{"invalid JSON", `{"private-marker":`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkCategorySync(t, NewTextChannelResource(), channelTypeText, false, tc.parent, tc.want)
		})
	}
}

func TestCategorySyncGuild(t *testing.T) {
	const foreign = `{"id":"4","guild_id":"99","type":4,"permission_overwrites":[]}`
	for _, spec := range []struct {
		name string
		kind int
		new  func() resource.Resource
	}{
		{"text", channelTypeText, NewTextChannelResource},
		{"voice", channelTypeVoice, NewVoiceChannelResource},
		{"news", channelTypeNews, NewNewsChannelResource},
		{"stage", channelTypeStage, NewStageChannelResource},
		{"forum", channelTypeForum, NewForumChannelResource},
		{"media", channelTypeMedia, NewMediaChannelResource},
	} {
		t.Run(spec.name+"/create", func(t *testing.T) {
			checkCategorySync(t, spec.new(), spec.kind, false, foreign, "")
		})
		t.Run(spec.name+"/update", func(t *testing.T) {
			checkCategorySync(t, spec.new(), spec.kind, true, foreign, "")
		})
	}
}

func checkCategorySync(t *testing.T, r resource.Resource, kind int, update bool, parent, want string) {
	t.Helper()
	ctx := t.Context()
	channel := fmt.Sprintf(`{"id":"7","type":%d,"guild_id":"3","name":"hall","parent_id":"4","position":0,"flags":0}`, kind)
	var mu sync.Mutex
	var calls []string
	var copied string
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		call := q.Method + " " + q.URL.RequestURI()
		switch call {
		case "GET /channels/4":
			fmt.Fprint(w, parent)
		case "PATCH /channels/7":
			var body map[string]json.RawMessage
			if err := json.NewDecoder(q.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if raw, ok := body["permission_overwrites"]; ok {
				if len(body) != 1 {
					t.Errorf("unexpected fields in permission PATCH")
				}
				copied = string(raw)
				call = "permissions"
			}
			fmt.Fprint(w, channel)
		case "POST /guilds/3/channels", "GET /channels/7":
			fmt.Fprint(w, channel)
		default:
			t.Errorf("unexpected request %q", call)
			w.WriteHeader(http.StatusBadRequest)
		}
		calls = append(calls, call)
	})
	const config = `"name":"hall","server_id":"3","category":"4","sync_perms_with_category":true}`
	cfg := resourceState(t, r, "{"+config)
	var state tfsdk.State
	var d diag.Diagnostics
	expected := []string{"POST /guilds/3/channels"}
	if update {
		prior := resourceState(t, r, `{"id":"7","name":"old","server_id":"3","category":"4"}`)
		plan := resourceState(t, r, `{"id":"7",`+config)
		resp := resource.UpdateResponse{State: prior}
		r.Update(ctx, resource.UpdateRequest{State: prior, Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(plan)}, &resp)
		state, d = resp.State, resp.Diagnostics
		expected = []string{"GET /channels/7", "PATCH /channels/7"}
	} else {
		resp := resource.CreateResponse{State: resourceState(t, r, "null")}
		r.Create(ctx, resource.CreateRequest{Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg)}, &resp)
		state, d = resp.State, resp.Diagnostics
		if kind == channelTypeForum {
			expected = append(expected, "GET /channels/7")
		}
	}
	expected = append(expected, "GET /channels/4")
	if want != "" {
		expected = append(expected, "permissions", "GET /channels/7")
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(calls, expected) || copied != want {
		t.Errorf("got %v copying %q, want %v copying %q", calls, copied, expected, want)
	}
	detail := fmt.Sprint(d.Errors())
	if d.HasError() != (want == "") || d.HasError() && !strings.Contains(detail, "Unable to sync channel permissions with category") || strings.Contains(detail, "private-marker") {
		t.Errorf("unexpected diagnostics %v", d)
	}
	for key, value := range map[string]string{"id": "7", "server_id": "3"} {
		var got types.String
		if state.GetAttribute(ctx, path.Root(key), &got).HasError() || got.ValueString() != value {
			t.Errorf("%s = %v, want %q", key, got, value)
		}
	}
}

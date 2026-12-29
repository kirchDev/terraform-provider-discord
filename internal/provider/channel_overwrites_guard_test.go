package provider

import (
	"encoding/json"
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

func TestOverwriteGuard(t *testing.T) {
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
		{"category", channelTypeCategory, NewCategoryChannelResource},
	} {
		for _, action := range []string{"rename", "added", "edited", "removed", "replace", "clear", "take over", "release"} {
			t.Run(spec.name+"/"+action, func(t *testing.T) {
				checkOverwriteGuard(t, spec.new(), spec.kind, action)
			})
		}
	}
}

func checkOverwriteGuard(t *testing.T, r resource.Resource, kind int, action string) {
	t.Helper()
	ctx := t.Context()
	const (
		role    = `{"id":"3","type":0,"allow":"1024","deny":"0"}`
		member  = `{"id":"77","type":1,"allow":"0","deny":"1024"}`
		initial = `{"role_overwrites":{"3":{"allow":["unknown_10"],"allow_bits":"1024","deny":[],"deny_bits":"0"}},"user_overwrites":{}}`
		empty   = `{"role_overwrites":{},"user_overwrites":{}}`
		both    = `{"role_overwrites":{"3":{"allow":["unknown_10"],"allow_bits":"1024","deny":[],"deny_bits":"0"}},"user_overwrites":{"77":{"allow":[],"allow_bits":"0","deny":["view_channel"],"deny_bits":"1024"}}}`
	)
	before, planned, config := initial, initial, initial
	live := "[" + role + "]"
	var expected string
	var conflict bool
	switch action {
	case "added":
		live, conflict = "["+member+","+role+"]", true
	case "edited":
		live, planned, conflict = `[{"id":"3","type":0,"allow":"0","deny":"1024"}]`, both, true
	case "removed":
		live, planned, conflict = "[]", both, true
	case "replace":
		// The configured role was ignored. Keep its planned value while adding the member.
		planned, config, expected = both, strings.Replace(both, "unknown_10", "send_messages", 1), "["+role+","+member+"]"
		config = strings.Replace(config, `"allow_bits":"1024"`, `"allow_bits":"2048"`, 1)
	case "clear":
		planned, config, expected = empty, empty, "[]"
	case "take over":
		before, live, expected = "null", "["+member+"]", "["+role+"]"
	case "release":
		planned, config = "null", "null"
	}
	makeState := func(name, permissions string) tfsdk.State {
		flags := ""
		if kind == channelTypeForum || kind == channelTypeMedia {
			flags = `"is_spoiler_channel":false,`
		}
		return resourceState(t, r, fmt.Sprintf(`{"id":"7","server_id":"3","name":%q,%s"permissions":%s}`, name, flags, permissions))
	}
	var mu sync.Mutex
	var calls []string
	var patch map[string]json.RawMessage
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, q.Method+" "+q.URL.RequestURI())
		if q.Method == http.MethodPatch {
			if err := json.NewDecoder(q.Body).Decode(&patch); err != nil {
				t.Error(err)
			}
			if value, ok := patch["permission_overwrites"]; ok {
				live = string(value)
			}
		}
		name := "old"
		if patch != nil {
			name = "renamed"
		}
		fmt.Fprintf(w, `{"id":"7","guild_id":"3","type":%d,"name":%q,"flags":8,"permission_overwrites":%s}`, kind, name, live)
	})
	prior := makeState("old", before)
	req := resource.UpdateRequest{State: prior, Plan: tfsdk.Plan(makeState("renamed", planned)), Config: tfsdk.Config(makeState("renamed", config))}
	resp := resource.UpdateResponse{State: prior}
	r.Update(ctx, req, &resp)
	mu.Lock()
	defer mu.Unlock()
	const read = "GET /channels/7"
	if conflict {
		if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), "fresh plan") || !slices.Equal(calls, []string{read}) {
			t.Fatalf("expected conflict before writing, got %v, %v", calls, resp.Diagnostics)
		}
		var entries []permissionOverwrite
		if err := json.Unmarshal([]byte(live), &entries); err != nil {
			t.Fatal(err)
		}
		var permissions types.Object
		if d := prior.GetAttribute(ctx, path.Root("permissions"), &permissions); d.HasError() {
			t.Fatal(d)
		}
		if err := applyLivePermissions(&permissions, entries); err != nil {
			t.Fatal(err)
		}
		if d := prior.SetAttribute(ctx, path.Root("permissions"), permissions); d.HasError() || !resp.State.Raw.Equal(prior.Raw) {
			t.Fatalf("expected only permissions to refresh on conflict: %v, %v", resp.State.Raw, d)
		}
		return
	}
	want := []string{read, "PATCH /channels/7", read}
	if action == "release" && kind != channelTypeForum && kind != channelTypeMedia {
		want = want[1:]
	}
	if resp.Diagnostics.HasError() || !slices.Equal(calls, want) || string(patch["name"]) != `"renamed"` || string(patch["permission_overwrites"]) != expected {
		t.Fatalf("calls %v, sent %q, want %q, diagnostics %v", calls, patch["permission_overwrites"], expected, resp.Diagnostics)
	}
	var permissions types.Object
	if d := resp.State.GetAttribute(ctx, path.Root("permissions"), &permissions); d.HasError() || permissions.IsNull() != (action == "release") {
		t.Fatalf("unexpected management state %v, %v", permissions, d)
	}
}

func TestOverwriteGuardInvalidRead(t *testing.T) {
	const (
		binding = `"id":"7","guild_id":"3","type":0`
		role    = `{"id":"3","type":0,"allow":"1024","deny":"0"}`
		list    = `"permission_overwrites":[` + role + `]`
	)
	for name, response := range map[string]string{
		"different channel":    strings.Replace(binding, `"7"`, `"8"`, 1) + "," + list,
		"different guild":      strings.Replace(binding, `"3"`, `"4"`, 1) + "," + list,
		"different kind":       strings.Replace(binding, ":0", ":2", 1) + "," + list,
		"missing type":         `"id":"7","guild_id":"3",` + list,
		"duplicate channel ID": `"id":"8",` + binding + "," + list,
		"null type":            `"id":"7","guild_id":"3","type":null,` + list,
		"obfuscated":           binding + `,"flags":131072,` + list,
		"missing":              binding,
		"null":                 binding + `,"permission_overwrites":null`,
		"duplicate list":       binding + "," + list + "," + list,
		"duplicate target":     binding + `,"permission_overwrites":[` + role + "," + role + "]",
		"invalid ID":           binding + "," + strings.Replace(list, `"3"`, `"03"`, 1),
		"missing type of role": binding + "," + strings.Replace(list, `"type":0,`, "", 1),
		"unsupported type":     binding + "," + strings.Replace(list, `"type":0`, `"type":2`, 1),
		"missing deny":         binding + "," + strings.Replace(list, `,"deny":"0"`, "", 1),
		"duplicate mask":       binding + "," + strings.Replace(list, `"deny":"0"`, `"deny":"1024","deny":"0"`, 1),
		"mask overflow":        binding + "," + strings.Replace(list, "1024", "18446744073709551616", 1),
		"invalid mask":         binding + "," + strings.Replace(list, "1024", "private", 1),
		"forbidden":            "",
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r := NewTextChannelResource()
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				if q.Method != http.MethodGet || q.URL.RequestURI() != "/channels/7" {
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
				}
				if response == "" {
					http.Error(w, `{"code":50013,"message":"private"}`, http.StatusForbidden)
					return
				}
				fmt.Fprint(w, "{"+response+"}")
			})
			prior := resourceState(t, r, `{"id":"7","server_id":"3","name":"old","permissions":{"role_overwrites":{"3":{"allow":["view_channel"],"allow_bits":"1024","deny":[],"deny_bits":"0"}},"user_overwrites":{}}}`)
			change := resourceState(t, r, `{"id":"7","server_id":"3","name":"new","permissions":{"role_overwrites":{},"user_overwrites":{}}}`)
			resp := resource.UpdateResponse{State: prior}
			r.Update(ctx, resource.UpdateRequest{State: prior, Plan: tfsdk.Plan(change), Config: tfsdk.Config(change)}, &resp)
			detail := fmt.Sprint(resp.Diagnostics.Errors())
			if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) || !strings.Contains(detail, "fresh plan") || strings.Contains(detail, "private") ||
				(response == "" && !strings.Contains(detail, "HTTP 403 (code 50013)")) {
				t.Fatalf("unverified response changed state or leaked detail: %v", detail)
			}
		})
	}
}

func TestOverwriteGuardPlanIdentity(t *testing.T) {
	for _, binding := range []string{
		`"id":"8","server_id":"3"`, `"id":"7","server_id":"4"`, `"id":"07","server_id":"3"`,
	} {
		t.Run(binding, func(t *testing.T) {
			ctx := t.Context()
			r := NewTextChannelResource()
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				t.Errorf("request with mismatched binding: %s %s", q.Method, q.URL)
				w.WriteHeader(http.StatusBadRequest)
			})
			const data = `,"name":"new","permissions":{"role_overwrites":{},"user_overwrites":{}}}`
			prior := resourceState(t, r, `{"id":"7","server_id":"3","name":"old"}`)
			change := resourceState(t, r, "{"+binding+data)
			resp := resource.UpdateResponse{State: prior}
			r.Update(ctx, resource.UpdateRequest{State: prior, Plan: tfsdk.Plan(change), Config: tfsdk.Config(change)}, &resp)
			if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) {
				t.Fatalf("unverified binding changed state: %v", resp.Diagnostics)
			}
		})
	}
}

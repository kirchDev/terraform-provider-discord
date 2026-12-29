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

func TestCategoryRecovery(t *testing.T) {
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
		for _, action := range []string{"create", "move", "rename", "rejected", "unconfirmed", "lost edit", "foreign child", "moved after import"} {
			t.Run(spec.name+"/"+action, func(t *testing.T) {
				checkCategoryRecovery(t, spec.new(), spec.kind, action)
			})
		}
	}
}

// A move or rename can succeed before the permission copy fails. Refresh must
// preserve the incomplete sync without performing it. An explicit update uses
// the current category overwrites, even if they have since become empty.
func checkCategoryRecovery(t *testing.T, r resource.Resource, kind int, action string) {
	t.Helper()
	ctx := t.Context()
	const (
		post   = "POST /guilds/3/channels"
		read   = "GET /channels/7"
		change = "PATCH /channels/7"
		parent = "GET /channels/4"
		copyOp = "permissions"
		list   = `[{"id":"3","type":0,"allow":"0","deny":"1024"}]`
	)
	channel := fmt.Sprintf(`{"id":"7","guild_id":"3","type":%d,"name":"hall","parent_id":"4","position":3,"flags":0}`, kind)
	config := `"server_id":"3","name":"hall","category":"4","sync_perms_with_category":true}`
	var foreignRead int
	switch action {
	case "foreign child":
		foreignRead = 1
	case "moved after import":
		foreignRead = 1
	}
	var mu sync.Mutex
	var calls []string
	var copied []string
	recovered := false
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		call := q.Method + " " + q.URL.RequestURI()
		if call == change {
			var body map[string]json.RawMessage
			if err := json.NewDecoder(q.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if raw, ok := body["permission_overwrites"]; ok {
				copied = append(copied, string(raw))
				call = copyOp
			}
		}
		calls = append(calls, call)
		switch {
		case call == parent && recovered:
			fmt.Fprint(w, `{"id":"4","guild_id":"3","type":4,"permission_overwrites":[]}`)
		case call == parent && (action == "move" || action == "create"):
			http.Error(w, `{"code":50013,"message":"private"}`, http.StatusForbidden)
		case call == parent && action == "rename":
			fmt.Fprint(w, `{"id":"4","guild_id":"3","type":4}`)
		case call == parent:
			fmt.Fprint(w, `{"id":"4","guild_id":"3","type":4,"permission_overwrites":`+list+"}")
		case call == copyOp && !recovered && action == "unconfirmed":
			http.Error(w, `{"message":"private"}`, http.StatusServiceUnavailable)
		case call == copyOp && !recovered && action == "rejected":
			http.Error(w, `{"code":50013,"message":"private"}`, http.StatusForbidden)
		case call == change && !recovered && action == "lost edit":
			http.Error(w, `{"message":"private"}`, http.StatusServiceUnavailable)
		case call == read && action == "moved after import":
			fmt.Fprint(w, strings.Replace(channel, `"parent_id":"4"`, `"parent_id":"5"`, 1))
		case call == read && len(calls) == foreignRead:
			fmt.Fprint(w, strings.Replace(channel, `"guild_id":"3"`, `"guild_id":"99"`, 1))
		case call == post || call == read || call == change || call == copyOp:
			fmt.Fprint(w, channel)
		default:
			t.Errorf("unexpected call %s", call)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	cfg := tfsdk.Config(resourceState(t, r, "{"+config))
	plan := tfsdk.Plan(resourceState(t, r, `{"id":"7",`+config))
	prior := resourceState(t, r, `{"id":"7","server_id":"3","name":"hall","position":3,"category":"5","sync_perms_with_category":true}`)
	if action == "rename" {
		prior = resourceState(t, r, `{"id":"7","server_id":"3","name":"old","category":"4","sync_perms_with_category":true}`)
	}
	if foreignRead != 0 {
		prior = tfsdk.State(plan)
		if d := prior.SetAttribute(ctx, path.Root("sync_perms_with_category"), false); d.HasError() {
			t.Fatal(d)
		}
		if action == "moved after import" {
			prior = resourceState(t, r, `{"id":"7","server_id":"3","name":"hall","category":"4"}`)
		}
	}
	update := func(state tfsdk.State) resource.UpdateResponse {
		resp := resource.UpdateResponse{State: state}
		r.Update(ctx, resource.UpdateRequest{State: state, Config: cfg, Plan: plan}, &resp)
		return resp
	}
	var saved tfsdk.State
	var d diag.Diagnostics
	if action == "create" {
		resp := resource.CreateResponse{State: resourceState(t, r, "null")}
		r.Create(ctx, resource.CreateRequest{Config: cfg, Plan: plan}, &resp)
		saved, d = resp.State, resp.Diagnostics
	} else {
		resp := update(prior)
		saved, d = resp.State, resp.Diagnostics
	}
	mu.Lock()
	if foreignRead != 0 {
		defer mu.Unlock()
		want := slices.Repeat([]string{read}, foreignRead)
		if !d.HasError() || !saved.Raw.Equal(prior.Raw) || !slices.Equal(calls, want) {
			t.Fatalf("changed an unverified channel: %v, %v", calls, d)
		}
		return
	}
	checkSync := func(state tfsdk.State, want bool) {
		t.Helper()
		var value types.Bool
		if state.GetAttribute(ctx, path.Root("sync_perms_with_category"), &value).HasError() || !value.Equal(types.BoolValue(want)) {
			t.Errorf("sync = %v, want %v", value, want)
		}
	}
	checkSync(saved, false)
	if action != "create" {
		want := prior
		if want.SetAttribute(ctx, path.Root("sync_perms_with_category"), false).HasError() || !saved.Raw.Equal(want.Raw) {
			t.Errorf("unexpected state after failed update: %v", saved.Raw)
		}
	}
	expect := "No permission update was sent."
	if action == "lost edit" {
		// The edit itself may have moved the channel. No copy was attempted.
		if len(d) != 2 || !d.HasError() || d[1].Summary() != "Category permissions not synced" || slices.Contains(calls, parent) {
			t.Fatalf("expected an edit error and a sync warning, got %v, %v", calls, d)
		}
		d, expect = d[1:], "its permissions were not copied"
	} else if len(d) != 1 || !d.HasError() || d[0].Summary() != "Unable to sync channel permissions with category" {
		t.Fatalf("expected one sync error, got %v", d)
	}
	var sent []string
	if action == "unconfirmed" || action == "rejected" {
		sent = []string{list}
		expect = "Discord may have applied the permission PATCH."
		if action == "rejected" {
			expect = "Discord rejected the permission PATCH."
		}
	}
	detail := d[0].Detail()
	if !slices.Equal(copied, sent) || !strings.Contains(detail, expect) || !strings.Contains(detail, "fresh plan") ||
		strings.Contains(detail, "private") || strings.Contains(detail, "retry") {
		t.Errorf("unexpected copies %q or recovery advice %q", copied, detail)
	}
	calls, copied, recovered = nil, nil, true
	mu.Unlock()

	refresh := resource.ReadResponse{State: saved}
	r.Read(ctx, resource.ReadRequest{State: saved}, &refresh)
	checkSync(refresh.State, false)
	mu.Lock()
	if refresh.Diagnostics.HasError() || !slices.Equal(calls, []string{read}) {
		t.Fatalf("refresh must only read the bound channel: %v, %v", calls, refresh.Diagnostics)
	}
	calls = nil
	mu.Unlock()

	done := update(refresh.State)
	mu.Lock()
	defer mu.Unlock()
	checkSync(done.State, true)
	if done.Diagnostics.HasError() || !slices.Equal(calls, []string{read, parent, copyOp, read}) || !slices.Equal(copied, []string{"[]"}) {
		t.Fatalf("unexpected recovery %v, %v, %v", calls, copied, done.Diagnostics)
	}
}

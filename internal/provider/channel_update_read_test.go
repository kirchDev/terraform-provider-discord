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

const channelTestPermissions = `"permissions":{"role_overwrites":{"3":{"allow":["view_channel"],"allow_bits":"1024","deny":[],"deny_bits":"0"}},"user_overwrites":{}}`

// Permissions, tags and flags must agree on one response before the write.
func TestChannelUpdateSharesRead(t *testing.T) {
	for _, spec := range []struct {
		name string
		kind int
		new  func() resource.Resource
	}{
		{"text", channelTypeText, NewTextChannelResource},
		{"forum", channelTypeForum, NewForumChannelResource},
		{"media", channelTypeMedia, NewMediaChannelResource},
	} {
		for name, flags := range map[string]string{
			"kept": `,"flags":64`, "missing": "", "null": `,"flags":null`, "duplicate": `,"flags":64,"flags":0`,
		} {
			t.Run(spec.name+"/"+name, func(t *testing.T) {
				r := spec.new()
				var mu sync.Mutex
				var calls []string
				var sent map[string]json.RawMessage
				mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
					mu.Lock()
					defer mu.Unlock()
					calls = append(calls, q.Method)
					channel, reported := "old", flags
					if q.Method == http.MethodPatch {
						if err := json.NewDecoder(q.Body).Decode(&sent); err != nil {
							t.Error(err)
						}
					}
					if sent != nil {
						channel, reported = "new", fmt.Sprintf(`,"flags":%d`, 64|channelFlagSpoiler)
					}
					fmt.Fprintf(w, `{"id":"7","guild_id":"3","type":%d,"name":%q,"available_tags":[{"id":"9","name":"Later"}],"permission_overwrites":[{"id":"3","type":0,"allow":"1024","deny":"0"}]%s}`, spec.kind, channel, reported)
				})
				state := func(name string, spoiler bool) tfsdk.State {
					return resourceState(t, r, fmt.Sprintf(`{"id":"7","server_id":"3","name":%q,"is_spoiler_channel":%t,%s}`, name, spoiler, channelTestPermissions))
				}
				prior, next := state("old", false), state("new", true)
				resp := resource.UpdateResponse{State: prior}
				r.Update(t.Context(), resource.UpdateRequest{State: prior, Config: tfsdk.Config(next), Plan: tfsdk.Plan(next)}, &resp)
				mu.Lock()
				defer mu.Unlock()
				if name != "kept" {
					if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) || !slices.Equal(calls, []string{"GET"}) {
						t.Fatalf("unconfirmed flags did not stop the update: %v, %v", calls, resp.Diagnostics)
					}
					return
				}
				if resp.Diagnostics.HasError() || !slices.Equal(calls, []string{"GET", "PATCH", "GET"}) || len(sent) != 2 ||
					string(sent["flags"]) != fmt.Sprint(64|channelFlagSpoiler) {
					t.Fatalf("calls %v, sent %s, %v", calls, sent, resp.Diagnostics)
				}
			})
		}
	}
}

// Discord limits the list in a request to 100 entries, not in a response.
func TestOverwriteGuardLongList(t *testing.T) {
	entries := []string{`{"id":"3","type":0,"allow":"1024","deny":"0"}`}
	for i := range 100 {
		entries = append(entries, fmt.Sprintf(`{"id":"%d","type":1,"allow":"0","deny":"1024"}`, 100+i))
	}
	live := "[" + strings.Join(entries, ",") + "]"
	r := NewTextChannelResource()
	var calls []string
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		calls = append(calls, q.Method)
		if q.Method == http.MethodPatch {
			live = "[" + entries[0] + "]"
		}
		fmt.Fprintf(w, `{"id":"7","guild_id":"3","type":0,"name":"hall","flags":0,"permission_overwrites":%s}`, live)
	})
	next := resourceState(t, r, `{"id":"7","server_id":"3","name":"hall",`+channelTestPermissions+`}`)
	read := resource.ReadResponse{State: next}
	r.Read(t.Context(), resource.ReadRequest{State: next}, &read)
	calls = nil
	resp := resource.UpdateResponse{State: read.State}
	r.Update(t.Context(), resource.UpdateRequest{State: read.State, Config: tfsdk.Config(next), Plan: tfsdk.Plan(next)}, &resp)
	if read.Diagnostics.HasError() || resp.Diagnostics.HasError() || !slices.Equal(calls, []string{"GET", "PATCH", "GET"}) {
		t.Fatalf("could not shorten the list: %v, %v, %v", calls, read.Diagnostics, resp.Diagnostics)
	}
}

// A clear rejection cannot have moved the channel. Keep the saved sync.
func TestChannelEditRejectedKeepsSync(t *testing.T) {
	r := NewTextChannelResource()
	var writes string
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		writes += q.Method
		if q.Method == http.MethodGet {
			writes = ""
			fmt.Fprint(w, `{"id":"7","guild_id":"3","type":0,"name":"hall","parent_id":"5","flags":0}`)
			return
		}
		http.Error(w, `{"code":50013,"message":"private"}`, http.StatusForbidden)
	})
	prior := resourceState(t, r, `{"id":"7","server_id":"3","name":"hall","category":"5","sync_perms_with_category":true}`)
	next := resourceState(t, r, `{"id":"7","server_id":"3","name":"hall","category":"4","sync_perms_with_category":true}`)
	resp := resource.UpdateResponse{State: prior}
	r.Update(t.Context(), resource.UpdateRequest{State: prior, Config: tfsdk.Config(next), Plan: tfsdk.Plan(next)}, &resp)
	if writes != "PATCH" || !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) {
		t.Fatalf("rejected edit changed state: %v", resp.Diagnostics)
	}
}

// The first read can save the whole new forum and still report a problem.
// The skipped copy must stay visible once the resource is untainted.
func TestForumCreateSkippedSync(t *testing.T) {
	r := NewForumChannelResource()
	var calls []string
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		calls = append(calls, q.Method+" "+q.URL.Path)
		fmt.Fprint(w, `{"id":"7","guild_id":"3","type":15,"name":"hall","parent_id":"4","flags":0}`)
	})
	config := resourceState(t, r, `{"server_id":"3","name":"hall","category":"4","sync_perms_with_category":true,"default_tag_setting":"match_all"}`)
	resp := resource.CreateResponse{State: resourceState(t, r, "null")}
	r.Create(t.Context(), resource.CreateRequest{Config: tfsdk.Config(config), Plan: tfsdk.Plan(config)}, &resp)
	var id types.String
	var sync types.Bool
	resp.State.GetAttribute(t.Context(), path.Root("id"), &id)
	resp.State.GetAttribute(t.Context(), path.Root("sync_perms_with_category"), &sync)
	if !resp.Diagnostics.HasError() || id.ValueString() != "7" || !sync.Equal(types.BoolValue(false)) || slices.Contains(calls, "GET /channels/4") {
		t.Fatalf("id=%v sync=%v calls=%v: %v", id, sync, calls, resp.Diagnostics)
	}
}

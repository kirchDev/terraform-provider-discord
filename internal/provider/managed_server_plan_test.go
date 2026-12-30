package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccManagedServerUpdateIgnoresUnplannedSettings(t *testing.T) {
	newMockDiscord(t)
	const addr = "discord_managed_server.example"
	config := func(name string, level, filter int, paused bool, ignore string) string {
		return fmt.Sprintf(`
resource "discord_managed_server" "example" {
  server_id               = "3"
  name                    = %q
  verification_level      = %d
  explicit_content_filter = %d
  invites_disabled        = %t
  lifecycle {
    ignore_changes = [%s]
  }
}
`, name, level, filter, paused, ignore)
	}
	const ignored = "verification_level, explicit_content_filter, invites_disabled"
	rename := config("New", 0, 0, false, ignored)
	lower := config("New", 0, 0, false, "")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config("Old", 4, 2, true, ignored)},
			{Config: rename, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "name", "New"),
				resource.TestCheckResourceAttr(addr, "verification_level", "4"),
				resource.TestCheckResourceAttr(addr, "explicit_content_filter", "2"),
				resource.TestCheckResourceAttr(addr, "invites_disabled", "true"),
				resource.TestCheckTypeSetElemAttr(addr, "features.*", "INVITES_DISABLED"),
			)},
			{Config: rename, PlanOnly: true},
			{Config: lower, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "verification_level", "0"),
				resource.TestCheckResourceAttr(addr, "explicit_content_filter", "0"),
				resource.TestCheckResourceAttr(addr, "invites_disabled", "false"),
				resource.TestCheckTypeSetElemAttr(addr, "features.*", "FUTURE_FEATURE"),
			)},
		},
	})
}

func TestManagedServerUpdatePatch(t *testing.T) {
	type fields = map[string]any
	const image = "data:image/png;base64,QQ=="
	rename := fields{"name": "New"}
	base := fields{
		"id": "3", "server_id": "3", "name": "Old", "owner_id": "8", "description": "Original",
		"verification_level": 4, "explicit_content_filter": 2, "system_channel_flags": 7,
		"invites_disabled": true, "community": false, "icon_data_uri": image, "icon_hash": "first",
	}
	ignored := fields{
		"owner_id": "9", "description": "", "verification_level": 0, "explicit_content_filter": 0,
		"system_channel_flags": 0, "invites_disabled": false, "community": true, "icon_data_uri": "",
	}
	for _, tc := range []struct {
		name                   string
		plan, raw, live, patch fields
		conflict               bool
	}{
		{"ignored settings", rename, ignored, nil, rename, false},
		{"ignored guild ID", rename, fields{"server_id": "9"}, nil, rename, false},
		{"plan targets another guild", fields{"name": "New", "server_id": "9"}, nil, nil, nil, true},
		{"plan targets another object", fields{"name": "New", "id": "8"}, nil, nil, nil, true},
		{"concurrent image without reupload", rename, fields{"icon_data_uri": image}, fields{"icon": "new"}, rename, false},
		{"already renamed", rename, nil, rename, nil, false},
		{"remove image input", fields{"icon_data_uri": nil}, nil, nil, nil, false},
		{"clear image", fields{"icon_data_uri": ""}, nil, nil, fields{"icon": nil}, false},
		{"clear description", fields{"description": ""}, nil, nil, fields{"description": nil}, false},
		{"description already cleared", fields{"description": ""}, nil, fields{"description": nil}, nil, false},
		{"merge feature", fields{"community": true}, fields{"invites_disabled": false}, fields{"features": []string{"NEW", "INVITES_DISABLED"}}, fields{"features": []any{"NEW", "INVITES_DISABLED", "COMMUNITY"}}, false},
		{"disable feature", fields{"invites_disabled": false}, nil, nil, fields{"features": []any{"OTHER"}}, false},
		{"empty feature list", fields{"invites_disabled": false}, nil, fields{"features": []string{"INVITES_DISABLED"}}, fields{"features": []any{}}, false},
		{"feature already disabled", fields{"invites_disabled": false}, nil, fields{"features": []string{"OTHER"}}, nil, false},
		{"ignored switch changed", rename, ignored, fields{"features": []string{"OTHER"}}, nil, true},
		{"missing features", rename, nil, fields{"features": nil}, nil, true},
		{"ignored level changed", rename, ignored, fields{"verification_level": 1}, nil, true},
		{"planned level changed", fields{"verification_level": 0}, nil, fields{"verification_level": 1}, nil, true},
		{"missing level when lowering", fields{"name": "New", "verification_level": 0}, nil, fields{"verification_level": nil}, nil, true},
		{"missing filter when lowering", fields{"name": "New", "explicit_content_filter": 0}, nil, fields{"explicit_content_filter": nil}, nil, true},
		{"changed filter", rename, nil, fields{"explicit_content_filter": 1}, nil, true},
		{"changed flags", rename, nil, fields{"system_channel_flags": 12}, nil, true},
		{"changed owner", rename, nil, fields{"owner_id": "9"}, nil, true},
		{"replaced image", fields{"icon_data_uri": ""}, nil, fields{"icon": "new"}, nil, true},
		{"wrong guild", rename, nil, fields{"id": "4"}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewManagedServerResource()
			state := func(values, edits fields) tfsdk.State {
				t.Helper()
				data := fields{"server_id": "3"}
				maps.Copy(data, values)
				maps.Copy(data, edits)
				b, err := json.Marshal(data)
				if err != nil {
					t.Fatal(err)
				}
				return resourceState(t, r, string(b))
			}
			prior := state(base, nil)
			plan := state(base, tc.plan)
			config := state(tc.plan, tc.raw)
			live := maps.Clone(base)
			delete(live, "icon_data_uri")
			live["icon"] = "first"
			live["features"] = []string{"OTHER", "INVITES_DISABLED"}
			maps.Copy(live, tc.live)
			var writes atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path != "/guilds/3" {
					t.Errorf("unexpected path %s", req.URL.Path)
				}
				switch req.Method {
				case "GET":
					reply := maps.Clone(live)
					if writes.Load() != 0 {
						maps.Copy(reply, tc.patch)
					}
					writeJSON(w, http.StatusOK, reply)
				case "PATCH":
					writes.Add(1)
					if got := decodeObject(req); !reflect.DeepEqual(got, tc.patch) {
						t.Errorf("PATCH = %v, want %v", got, tc.patch)
					}
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected %s", req.Method)
				}
			})
			resp := fwresource.UpdateResponse{State: prior}
			r.Update(t.Context(), fwresource.UpdateRequest{State: prior, Plan: tfsdk.Plan(plan), Config: tfsdk.Config(config)}, &resp)
			if resp.Diagnostics.HasError() != tc.conflict || (tc.patch == nil && writes.Load() != 0) || (tc.patch != nil && writes.Load() != 1) {
				t.Fatalf("got %d writes and diagnostics %v", writes.Load(), resp.Diagnostics)
			}
			if tc.conflict && !resp.State.Raw.Equal(prior.Raw) {
				t.Fatal("conflict changed state")
			}
		})
	}
}

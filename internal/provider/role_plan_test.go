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

func TestAccRoleUpdateIgnoresUnplannedPermissions(t *testing.T) {
	api := newMockDiscord(t)
	const addr = "discord_role.example"
	config := func(name, permissions string, position int, visible bool, ignore string) string {
		return fmt.Sprintf(`
resource "discord_role" "example" {
  server_id   = "3"
  name        = %q
  permissions = %q
  position    = %d
  hoist       = %t
  mentionable = %t
  lifecycle {
    ignore_changes = [%s]
  }
}
`, name, permissions, position, visible, visible, ignore)
	}
	rename := config("New", "1032", 7, false, "permissions, position, hoist, mentionable")
	move := config("New", "1032", 6, false, "permissions, hoist, mentionable")
	lower := config("New", "0", 6, false, "")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config("Old", "1024", 2, true, "permissions, position, hoist, mentionable")},
			{Config: rename, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "name", "New"),
				resource.TestCheckResourceAttr(addr, "permissions", "1024"),
				resource.TestCheckResourceAttr(addr, "position", "2"),
				resource.TestCheckResourceAttr(addr, "hoist", "true"),
				resource.TestCheckResourceAttr(addr, "mentionable", "true"),
			)},
			{Config: rename, PlanOnly: true},
			{Config: move, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "position", "6"),
				resource.TestCheckResourceAttr(addr, "permissions", "1024"),
			)},
			{Config: lower, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "permissions", "0"),
				resource.TestCheckResourceAttr(addr, "hoist", "false"),
				resource.TestCheckResourceAttr(addr, "mentionable", "false"),
			)},
		},
	})
	if n := api.rolePatchCount(); n != 2 {
		t.Errorf("expected position changes on create and move only, got %d", n)
	}
}

// Exercise the resource boundary with the raw configuration, final plan and
// server response supplied independently, as they are for a saved plan.
func TestRoleUpdatePatch(t *testing.T) {
	type fields = map[string]any
	const image = "data:image/png;base64,QQ=="
	rename := fields{"name": "New"}
	gradient := fields{"primary_color": 724, "secondary_color": 850}
	base := fields{
		"id": "7", "server_id": "3", "name": "Old", "permissions": "1024", "position": 4,
		"hoist": true, "mentionable": true, "color": 724, "colors": gradient,
		"description": "Local", "icon_data_uri": image, "icon_hash": "first",
	}
	ignored := fields{
		"permissions": "1032", "position": 8, "hoist": false, "mentionable": false,
		"colors": fields{"primary_color": 123}, "icon_data_uri": nil,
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
		{"local description only", fields{"description": nil}, nil, nil, nil, false},
		{"already renamed", rename, nil, rename, nil, false},
		{"remove image", fields{"icon_data_uri": nil}, nil, nil, fields{"icon": nil}, false},
		{"switch to emoji", fields{"icon_data_uri": nil, "unicode_emoji": "🌟"}, nil, nil, fields{"icon": nil, "unicode_emoji": "🌟"}, false},
		{"preserved upload conflicts with emoji", fields{"unicode_emoji": "🌟"}, nil, nil, nil, true},
		{"replaced image", fields{"icon_data_uri": nil}, nil, fields{"icon": "new"}, nil, true},
		{"ignored permission changed", rename, ignored, fields{"permissions": "3072"}, nil, true},
		{"planned permission changed", fields{"permissions": "0"}, nil, fields{"permissions": "3072"}, nil, true},
		{"ignored position changed", rename, ignored, fields{"position": 6}, nil, true},
		{"position conflict before rename", fields{"name": "New", "position": 6}, nil, fields{"position": 5}, nil, true},
		{"permission conflict before move", fields{"position": 6}, nil, fields{"permissions": "3072"}, nil, true},
		{"gradient changed", fields{"color": 0, "colors": nil}, nil, fields{"colors": fields{"primary_color": 724, "secondary_color": 987}}, nil, true},
		{"missing permissions", rename, nil, fields{"permissions": nil}, nil, true},
		{"wrong role", rename, nil, fields{"id": "8"}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRoleResource()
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
			delete(live, "description")
			delete(live, "icon_data_uri")
			live["icon"] = "first"
			maps.Copy(live, tc.live)
			var writes atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path != "/guilds/3/roles/7" {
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

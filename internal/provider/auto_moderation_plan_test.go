package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"sync/atomic"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// Capture the request itself. A final GET cannot undo a stale PATCH that
// already replaced a set of exemptions or an entire trigger configuration.
func TestAutoModPlanUpdate(t *testing.T) {
	type fields = map[string]any
	filters := fields{"keyword_filter": []string{"one"}, "regex_patterns": []string{"x.*"}, "allow_list": []string{"safe"}}
	base := fields{
		"id": "5", "guild_id": "3", "creator_id": "4", "name": "old", "event_type": 1, "trigger_type": 1,
		"actions": []fields{{"type": 1}}, "enabled": true, "trigger_metadata": filters,
		"exempt_roles": []string{"7"}, "exempt_channels": []string{"17"},
	}
	rename := fields{"name": "new"}
	preset := fields{"trigger_type": 4, "trigger_metadata": fields{"presets": []int{1}, "allow_list": []string{"safe"}}}
	mention := fields{"trigger_type": 5, "trigger_metadata": fields{"mention_total_limit": 4, "mention_raid_protection_enabled": true}}
	limit := fields{"trigger_metadata": fields{"mention_total_limit": 0, "mention_raid_protection_enabled": true}}
	clear := fields{"exempt_roles": []string{}, "enabled": false}
	keywords := fields{"trigger_metadata": fields{"keyword_filter": []string{"two"}, "regex_patterns": []string{"x.*"}, "allow_list": []string{"safe"}}}
	for _, tc := range []struct {
		name                   string
		seed, edit, live, want fields
		conflict               bool
	}{
		{"rename only", nil, rename, nil, rename, false},
		{"already applied", nil, rename, rename, nil, false},
		{"clear roles and disable", nil, clear, nil, clear, false},
		{"clear not reflected by GET", nil, clear, nil, clear, true},
		{"keep other filters", nil, keywords, nil, keywords, false},
		{"keep raid protection", mention, limit, nil, limit, false},
		{"role added", nil, rename, fields{"exempt_roles": []string{"7", "8"}}, nil, true},
		{"channel added", nil, rename, fields{"exempt_channels": []string{"17", "18"}}, nil, true},
		{"preset added", preset, rename, fields{"trigger_metadata": fields{"presets": []int{1, 2}, "allow_list": []string{"safe"}}}, nil, true},
		{"sibling filter changed", nil, keywords, fields{"trigger_metadata": fields{"keyword_filter": []string{"one"}, "regex_patterns": []string{"x.*"}, "allow_list": []string{"safe", "new"}}}, nil, true},
		{"raid setting changed", mention, limit, fields{"trigger_metadata": fields{"mention_total_limit": 4, "mention_raid_protection_enabled": false}}, nil, true},
		{"competing rename", nil, rename, fields{"name": "other"}, nil, true},
		{"action changed", nil, rename, fields{"actions": []fields{{"type": 1, "metadata": fields{"custom_message": "new"}}}}, nil, true},
		{"different guild", nil, rename, fields{"guild_id": "8"}, nil, true},
		{"different rule", nil, rename, fields{"id": "8"}, nil, true},
		{"different trigger", nil, rename, fields{"trigger_type": 3}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewAutoModerationRuleResource()
			prior := maps.Clone(base)
			maps.Copy(prior, tc.seed)
			planned, live := maps.Clone(prior), maps.Clone(prior)
			maps.Copy(planned, tc.edit)
			maps.Copy(live, tc.live)
			state := func(rule fields) tfsdk.State {
				t.Helper()
				flat := maps.Clone(rule)
				flat["server_id"] = flat["guild_id"]
				delete(flat, "guild_id")
				maps.Copy(flat, rule["trigger_metadata"].(fields))
				delete(flat, "trigger_metadata")
				raw, err := json.Marshal(flat)
				if err != nil {
					t.Fatal(err)
				}
				return resourceState(t, r, string(raw))
			}
			before, after := state(prior), state(planned)
			var calls atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				n := calls.Add(1)
				if q.URL.Path != "/guilds/3/auto-moderation/rules/5" {
					t.Errorf("unexpected path %s", q.URL.Path)
				}
				switch {
				case n == 1 && q.Method == "GET":
					writeJSON(w, http.StatusOK, live)
				case n == 2 && tc.want != nil && q.Method == "PATCH":
					got := decodeObject(q)
					raw, err := json.Marshal(tc.want)
					var want fields
					if err != nil || json.Unmarshal(raw, &want) != nil || !reflect.DeepEqual(got, want) {
						t.Errorf("PATCH = %v, want %v", got, tc.want)
					}
					writeJSON(w, http.StatusOK, planned)
				case n == 3 && tc.want != nil && q.Method == "GET":
					if tc.conflict {
						writeJSON(w, http.StatusOK, live)
						return
					}
					writeJSON(w, http.StatusOK, planned)
				default:
					t.Errorf("unexpected request %d: %s", n, q.Method)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			resp := fwresource.UpdateResponse{State: before}
			r.Update(t.Context(), fwresource.UpdateRequest{State: before, Plan: tfsdk.Plan(after)}, &resp)
			wantCalls := int32(1)
			if tc.want != nil {
				wantCalls = 3
			}
			if resp.Diagnostics.HasError() != tc.conflict || calls.Load() != wantCalls {
				t.Fatalf("got %d calls and diagnostics %v", calls.Load(), resp.Diagnostics)
			}
			if tc.conflict {
				if !resp.State.Raw.Equal(before.Raw) {
					t.Fatal("conflict changed state")
				}
			} else if !resp.State.Raw.Equal(after.Raw) {
				t.Fatalf("unexpected result %s", resp.State.Raw)
			}
		})
	}
}

// Add an exemption after the plan has been saved, before the provider runs.
type addAutoModExemption struct{ api *mockDiscord }

func (c addAutoModExemption) CheckPlan(_ context.Context, _ plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	c.api.mu.Lock()
	defer c.api.mu.Unlock()
	if len(c.api.automod) != 1 {
		resp.Error = fmt.Errorf("expected exactly one rule")
		return
	}
	for _, rule := range c.api.automod {
		rule["exempt_roles"] = []any{"7", "8"}
	}
}

func TestAccAutoModSavedPlan(t *testing.T) {
	api := newMockDiscord(t)
	const addr = "discord_auto_moderation_rule.test"
	config := func(name, extra string) string {
		return fmt.Sprintf(`
resource "discord_auto_moderation_rule" "test" {
  server_id    = "3"
  name         = %q
  event_type   = 1
  trigger_type = 3
  actions      = [{ type = 1 }]
  %s
}
`, name, extra)
	}
	rename := config("new", "")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config("old", `exempt_roles = ["7"]`)},
			{
				Config: rename,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectKnownValue(addr, tfjsonpath.New("exempt_roles"), knownvalue.SetExact([]knownvalue.Check{knownvalue.StringExact("7")})),
					addAutoModExemption{api},
				}},
				ExpectError: regexp.MustCompile("changed since planning"),
			},
			{Config: rename, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "name", "new"),
				resource.TestCheckTypeSetElemAttr(addr, "exempt_roles.*", "8"),
			)},
		},
	})
}

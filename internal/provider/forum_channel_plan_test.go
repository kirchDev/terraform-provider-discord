package provider

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// Drive the framework, including defaults and attribute plan modifiers. A
// proposal with a null list must converge only when the rest is unchanged.
func TestPostChannelPlanWithExistingTags(t *testing.T) {
	const current = `{
	  "server_id":"3", "name":"posts", "id":"7", "nsfw":false, "sync_perms_with_category":false,
	  "flags":0, "is_spoiler_channel":false, "require_tag":false, "rate_limit_per_user":0,
	  "default_tag_setting":"match_all", "available_tags":[{"key":"help","id":"9","name":"Help","moderated":false}]
	}`
	const tags = "available_tags"
	elem := types.ObjectType{AttrTypes: forumTagAttrTypes}
	empty := types.ListValueMust(elem, []attr.Value{})
	tagList := func(key, name, id types.String) types.List {
		tag := forumTestTag(key, "", "")
		tag.ID, tag.Name = id, name
		return forumTestTags(t, tag)
	}
	key, name := types.StringValue("help"), types.StringValue("Help")
	other, unknown := types.StringValue("other"), types.StringUnknown()
	for _, tc := range []struct {
		name, field   string
		prior, config attr.Value
		want          attr.Value
	}{
		{name: "omitted"},
		{name: "unknown-list", field: tags, config: types.ListUnknown(elem)},
		{name: "unknown-name", field: "name", config: unknown},
		{name: "unknown-setting", field: "default_tag_setting", config: unknown},
		{name: "unknown-flag", field: "require_tag", config: types.BoolUnknown()},
		{name: "unknown-key", field: tags, config: tagList(unknown, name, types.StringNull()), want: tagList(unknown, name, unknown)},
		{name: "unknown-subfield", field: tags, config: tagList(key, unknown, types.StringNull()), want: tagList(key, unknown, types.StringValue("9"))},
		{name: "replace-key", field: tags, config: tagList(other, name, types.StringNull()), want: tagList(other, name, unknown)},
		{name: "empty", field: tags, config: empty},
		{name: "clear-topic", field: "topic", prior: types.StringValue("old"), config: types.StringNull()},
		{name: "explicit-flag", field: "require_tag", config: types.BoolValue(true)},
		{name: "default-nsfw", field: "nsfw", prior: types.BoolValue(true), config: types.BoolNull(), want: types.BoolValue(false)},
		{name: "default-sync", field: "sync_perms_with_category", prior: types.BoolValue(true), config: types.BoolNull(), want: types.BoolValue(false)},
		{name: "sync-retry", field: "sync_perms_with_category", config: types.BoolValue(true)},
		{name: "create"},
		{name: "destroy"},
		{name: "pending"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			server := providerProtocol(t, func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("unexpected HTTP %s", r.Method)
				w.WriteHeader(http.StatusBadRequest)
			})
			r := NewForumChannelResource()
			config := resourceState(t, r, `{"server_id":"3","name":"posts"}`)
			prior := resourceState(t, r, current)
			proposal := resourceState(t, r, current)
			set := func(s *tfsdk.State, field string, value attr.Value) {
				t.Helper()
				if d := s.SetAttribute(ctx, path.Root(field), value); d.HasError() {
					t.Fatal(d)
				}
			}
			set(&proposal, tags, types.ListNull(elem))
			if tc.prior != nil {
				set(&prior, tc.field, tc.prior)
			}
			if tc.config != nil {
				set(&config, tc.field, tc.config)
				set(&proposal, tc.field, tc.config)
			}
			var private []byte
			switch tc.name {
			case "create":
				prior, proposal = resourceState(t, r, "null"), config
			case "destroy":
				proposal = resourceState(t, r, "null")
				config = proposal
			case "pending":
				var err error
				private, err = json.Marshal(map[string][]byte{forumPendingRead: []byte("true")})
				if err != nil {
					t.Fatal(err)
				}
			}
			typ := prior.Raw.Type()
			dynamic := func(s tfsdk.State) *tfprotov6.DynamicValue {
				t.Helper()
				v, err := tfprotov6.NewDynamicValue(typ, s.Raw)
				if err != nil {
					t.Fatal(err)
				}
				return &v
			}
			result, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
				TypeName: "discord_forum_channel", Config: dynamic(config), PriorState: dynamic(prior),
				ProposedNewState: dynamic(proposal), PriorPrivate: private,
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "pending" {
				assertProtocolErrors(t, result.Diagnostics, "not yet verified")
				return
			}
			assertProtocolErrors(t, result.Diagnostics, "")
			raw, err := result.PlannedState.Unmarshal(typ)
			if err != nil {
				t.Fatal(err)
			}
			if raw.Equal(prior.Raw) != (tc.name == "omitted") || raw.IsNull() != (tc.name == "destroy") || len(result.RequiresReplace) != 0 {
				t.Fatalf("unexpected plan: unchanged=%t null=%t replace=%v", raw.Equal(prior.Raw), raw.IsNull(), result.RequiresReplace)
			}
			if raw.IsNull() || tc.name == "omitted" {
				return
			}
			plan := tfsdk.Plan{Schema: prior.Schema, Raw: raw}
			var obj types.Object
			if d := plan.Get(ctx, &obj); d.HasError() {
				t.Fatal(d)
			}
			fields := obj.Attributes()
			if !fields["flags"].IsUnknown() {
				t.Error("assigned stale flags to a real change")
			}
			if tc.config != nil {
				want := tc.want
				if want == nil {
					want = tc.config
				}
				if got := fields[tc.field]; !got.Equal(want) {
					t.Errorf("planned %s = %v, want %v", tc.field, got, want)
				}
			}
		})
	}
}

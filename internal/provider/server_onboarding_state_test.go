package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// A refresh-only apply with v0.11.0 could save the same key on a newly
// inserted sibling and the old entry, even though their Discord IDs differ.
func TestServerOnboardingDuplicateStateKeys(t *testing.T) {
	for noun, entries := range map[string]string{
		"prompt": `[{"id":"555555555555555555","key":"private-key","title":"External","type":0,
			"options":[{"id":"666666666666666666","key":"eu","title":"EU"}]},
			{"id":"111111111111111111","key":"private-key","title":"Pick","type":0,
			"options":[{"id":"18446744073709551615","key":"news","title":"News"}]}]`,
		"option": `[{"id":"111111111111111111","key":"pick","title":"Pick","type":0,
			"options":[{"id":"666666666666666666","key":"private-key","title":"External"},
			{"id":"18446744073709551615","key":"private-key","title":"News"}]}]`,
	} {
		t.Run(noun, func(t *testing.T) {
			ctx := t.Context()
			r := NewServerOnboardingResource()
			mockResource(t, r, func(w http.ResponseWriter, req *http.Request) {
				t.Errorf("unexpected %s with ambiguous state", req.Method)
				http.Error(w, `{"message":"missing"}`, http.StatusNotFound)
			})
			prior := resourceState(t, r, `{"server_id":"999","enabled":false,"mode":0,"default_channel_ids":["123"],"prompts":`+entries+`}`)
			check := func(action string, d diag.Diagnostics, state tfsdk.State) {
				t.Helper()
				msg := fmt.Sprint(d.Errors())
				for _, want := range []string{"Duplicate onboarding " + noun + " keys in state", "Back up", "workspace", "guild ID", "re-import"} {
					if !strings.Contains(msg, want) || strings.Contains(msg, "private-key") || !state.Raw.Equal(prior.Raw) {
						t.Errorf("%s: expected a safe state recovery diagnostic and unchanged state, got %v", action, d)
						break
					}
				}
			}
			var m serverOnboardingResourceModel
			if d := prior.Get(ctx, &m); d.HasError() {
				t.Fatal(d)
			}
			typ := types.ObjectType{AttrTypes: onboardingPromptAttrTypes}
			for _, cfg := range []types.List{types.ListNull(typ), types.ListUnknown(typ), onboardingTestPrompts(t),
				onboardingTestPrompts(t, onboardingTestPrompt(t, types.StringValue("private-key"), "",
					onboardingTestOption(types.StringValue("private-key"), "", "News")))} {
				resp := planmodifier.ListResponse{PlanValue: cfg}
				onboardingIdentity().PlanModifyList(ctx, planmodifier.ListRequest{
					ConfigValue: cfg, PlanValue: cfg, StateValue: m.Prompts,
				}, &resp)
				check("plan", resp.Diagnostics, prior)
				if !cfg.Equal(resp.PlanValue) {
					t.Error("selected an ID despite ambiguous state")
				}
			}
			read := resource.ReadResponse{State: prior}
			r.Read(ctx, resource.ReadRequest{State: prior}, &read)
			check("read", read.Diagnostics, read.State)
			cfg := resourceState(t, r, `{"server_id":"999","enabled":false,"mode":1}`)
			update := resource.UpdateResponse{State: prior}
			r.Update(ctx, resource.UpdateRequest{State: prior, Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg)}, &update)
			check("update", update.Diagnostics, update.State)
			if planner, ok := r.(resource.ResourceWithModifyPlan); ok {
				destroy := resource.ModifyPlanResponse{}
				planner.ModifyPlan(ctx, resource.ModifyPlanRequest{State: prior, Plan: tfsdk.Plan(resourceState(t, r, "null"))}, &destroy)
				check("destroy plan", destroy.Diagnostics, prior)
			} else {
				t.Error("missing destroy plan guard")
			}
			del := resource.DeleteResponse{State: prior}
			r.Delete(ctx, resource.DeleteRequest{State: prior}, &del)
			check("delete", del.Diagnostics, del.State)
		})
	}
}

func TestServerOnboardingReadKeyConflicts(t *testing.T) {
	const prompt = `"prompts":[{"id":"555555555555555555","type":0,"title":"Region","single_select":true,"required":true,"in_onboarding":false,
		"options":[{"id":"666666666666666666","title":"EU","channel_ids":[],"role_ids":[]}]},`
	const option = `"options":[{"id":"666666666666666666","title":"Chat","channel_ids":[],"role_ids":[]},`
	const state = `{"server_id":"999","prompts":[{"id":"111111111111111111","key":"555555555555555555","title":"Pick",
		"options":[{"id":"18446744073709551615","key":"666666666666666666","title":"News"}]}]}`
	for _, tc := range []struct{ field, extra, want string }{
		{"prompts", prompt, "onboarding prompt key in state conflicts with a Discord ID"},
		{"options", option, "onboarding option key in state conflicts with a Discord ID"},
		{"prompts", strings.Replace(prompt, "555555555555555555", "111111111111111111", 1), "invalid or ambiguous Discord onboarding prompt"},
		{"options", strings.Replace(option, "666666666666666666", "18446744073709551615", 1), "invalid or ambiguous Discord onboarding option"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			r := NewServerOnboardingResource()
			mockResource(t, r, func(w http.ResponseWriter, req *http.Request) {
				if req.Method != http.MethodGet {
					t.Errorf("unexpected %s", req.Method)
				}
				fmt.Fprint(w, strings.Replace(existingOnboarding, `"`+tc.field+`":[`, tc.extra, 1))
			})
			prior := resourceState(t, r, state)
			resp := resource.ReadResponse{State: prior}
			r.Read(t.Context(), resource.ReadRequest{State: prior}, &resp)
			if !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), tc.want) || !resp.State.Raw.Equal(prior.Raw) {
				t.Fatalf("wanted %q with unchanged state, got %v", tc.want, resp.Diagnostics)
			}
		})
	}
}

func TestOnboardingStateOptionKeysAreLocal(t *testing.T) {
	key := types.StringValue
	tree := onboardingTestPrompts(t,
		onboardingTestPrompt(t, key("a"), "111111111111111111", onboardingTestOption(key("same"), "333333333333333333", "News")),
		onboardingTestPrompt(t, key("b"), "222222222222222222", onboardingTestOption(key("same"), "444444444444444444", "News")))
	planned := onboardingTestPlan(t, t.Context(), tree, tree)
	assertOptionID(t, onboardingTestOptionsOf(t, t.Context(), planned[0])[0], "333333333333333333")
	assertOptionID(t, onboardingTestOptionsOf(t, t.Context(), planned[1])[0], "444444444444444444")
}

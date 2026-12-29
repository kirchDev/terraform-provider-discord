package provider

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestOnboardingPlanResolvesIndependentKeys(t *testing.T) {
	const prompt, news, chat = "111111111111111111", "222222222222222222", "333333333333333333"
	key := types.StringValue
	prior := onboardingTestPrompts(t, onboardingTestPrompt(t, key("pick"), prompt,
		onboardingTestOption(key("news"), news, "News"),
		onboardingTestOption(key("chat"), chat, "Chat"),
	))
	c := onboardingTestOption(key("chat"), "", "")
	c.Title = types.StringUnknown()
	c.RoleIDs = types.SetValueMust(types.StringType, []attr.Value{types.StringUnknown()})
	p := onboardingTestPrompt(t, key("pick"), "", c, onboardingTestOption(types.StringUnknown(), "", "News"))
	p.Title = types.StringUnknown()
	p.Required = types.BoolNull()
	p.SingleSelect = types.BoolUnknown()
	planned := onboardingTestPlan(t, t.Context(), onboardingTestPrompts(t, p), prior)
	assertPromptID(t, planned[0], prompt)
	if !planned[0].Title.IsUnknown() || !planned[0].SingleSelect.IsUnknown() || !planned[0].Required.Equal(types.BoolValue(true)) {
		t.Fatalf("unexpected prompt values: %v", planned[0])
	}
	options := onboardingTestOptionsOf(t, t.Context(), planned[0])
	assertOptionID(t, options[0], chat)
	if !options[0].RoleIDs.Equal(c.RoleIDs) || !options[0].Title.IsUnknown() || !options[1].Key.IsUnknown() || !options[1].ID.IsUnknown() {
		t.Fatalf("unexpected option values: %v", options)
	}
	p.Options = types.ListUnknown(p.Options.ElementType(t.Context()))
	planned = onboardingTestPlan(t, t.Context(), onboardingTestPrompts(t, p), prior)
	assertPromptID(t, planned[0], prompt)
	if !planned[0].Options.IsUnknown() {
		t.Fatal("unknown options were replaced")
	}
}

func TestOnboardingPlanDefersUncertainAdoption(t *testing.T) {
	const left, right = "111111111111111111", "222222222222222222"
	key := types.StringValue
	prior := onboardingTestPrompts(t,
		onboardingTestPromptTitled(t, key(left), left, "Left"),
		onboardingTestPromptTitled(t, key(right), right, "Right"),
	)
	p := onboardingTestPromptTitled(t, key("custom"), "", "Left")
	q := onboardingTestPromptTitled(t, key(right), "", "Right")
	p.Title = types.StringUnknown()
	planned := onboardingTestPlan(t, t.Context(), onboardingTestPrompts(t, p, q), prior)
	assertPromptID(t, planned[1], right)
	if !planned[0].ID.IsUnknown() || !planned[0].Title.IsUnknown() {
		t.Fatalf("guessed an identity without its title: %v", planned[0])
	}

	// The unknown key could resolve to the first imported ID. An exact
	// match would then outrank the provisional match at index zero.
	p.Title = key("Left")
	later := onboardingTestPromptTitled(t, types.StringUnknown(), "", "Left")
	planned = onboardingTestPlan(t, t.Context(), onboardingTestPrompts(t, p, later, q), prior)
	assertPromptID(t, planned[2], right)
	if !planned[0].ID.IsUnknown() || !planned[1].ID.IsUnknown() {
		t.Fatalf("reserved an ID that another key may claim: %v", planned)
	}
	later.Key = key(left)
	planned = onboardingTestPlan(t, t.Context(), onboardingTestPrompts(t, p, later, q), prior)
	assertPromptID(t, planned[1], left)
	if !planned[0].ID.IsUnknown() {
		t.Fatal("the new prompt inherited the ID claimed by its sibling")
	}
}

func TestOnboardingPlanRejectsKnownErrorsEarly(t *testing.T) {
	const left, right = "111111111111111111", "222222222222222222"
	key := types.StringValue
	prior := onboardingTestPrompts(t,
		onboardingTestPromptTitled(t, key(left), left, "Pick"),
		onboardingTestPromptTitled(t, key(right), right, "Pick"),
	)
	for _, tc := range []struct {
		key, want string
	}{
		{"local", "Ambiguous onboarding prompt"},
		{"", "Empty onboarding prompt key"},
	} {
		p := onboardingTestPromptTitled(t, key(tc.key), "", "Pick")
		p.Required = types.BoolUnknown()
		cfg := onboardingTestPrompts(t, p)
		resp := &planmodifier.ListResponse{PlanValue: cfg}
		onboardingIdentity().PlanModifyList(t.Context(), planmodifier.ListRequest{
			ConfigValue: cfg, PlanValue: cfg, StateValue: prior,
		}, resp)
		if !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), tc.want) {
			t.Fatalf("wanted %q, got %v", tc.want, resp.Diagnostics)
		}
	}
}

// A new role must stay unknown without obscuring IDs moved by the insert.
func TestAccServerOnboardingPlanKnownIDs(t *testing.T) {
	m := newMockDiscord(t)
	var live map[string]any
	if err := json.Unmarshal([]byte(existingOnboarding), &live); err != nil {
		t.Fatal(err)
	}
	m.onboard["999"] = live
	const rn = "discord_server_onboarding.test"
	const head = `resource "discord_server_onboarding" "test" {
  server_id = "999"
`
	const original = `{ key = "pick", type = 0, title = "Pick", options = [
    { key = "news", title = "News", description = "Daily",
      emoji_id = "777777777777777777", emoji_name = "wave" }
  ] }`
	const keys = head + "  prompts = [" + original + "]\n}"
	const update = `resource "terraform_data" "role" { input = "987654321098765432" }
` + head + `  prompts = [
    { key = "region", type = 0, title = "Region", options = [{ key = "eu", title = "EU" }] },
    { key = "pick", type = 0, title = "Choose", options = [
      { key = "news", title = "News", description = "Daily",
        emoji_id = "777777777777777777", emoji_name = "wave",
        role_ids = [terraform_data.role.output] }
    ] }
  ]
}`
	p := tfjsonpath.New("prompts").AtSliceIndex(1)
	o := p.AtMapKey("options").AtSliceIndex(0)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: head + "}", ResourceName: rn, ImportState: true, ImportStatePersist: true, ImportStateId: "999"},
			{Config: keys},
			{
				Config: update,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectKnownValue(rn, p.AtMapKey("id"), knownvalue.StringExact("111111111111111111")),
					plancheck.ExpectKnownValue(rn, o.AtMapKey("id"), knownvalue.StringExact("18446744073709551615")),
					plancheck.ExpectKnownValue(rn, p.AtMapKey("required"), knownvalue.Bool(true)),
					plancheck.ExpectUnknownValue(rn, o.AtMapKey("role_ids").AtSliceIndex(0)),
					plancheck.ExpectUnknownValue(rn, tfjsonpath.New("prompts").AtSliceIndex(0).AtMapKey("id")),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "prompts.1.id", "111111111111111111"),
					resource.TestCheckResourceAttr(rn, "prompts.1.options.0.id", "18446744073709551615"),
					resource.TestCheckTypeSetElemAttr(rn, "prompts.1.options.0.role_ids.*", "987654321098765432"),
					resource.TestCheckTypeSetElemAttr(rn, "prompts.1.options.0.channel_ids.*", "123"),
				),
			},
			{Config: update, PlanOnly: true},
		},
	})
}

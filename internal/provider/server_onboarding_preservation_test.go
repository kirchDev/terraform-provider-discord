package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const existingOnboarding = `{
  "guild_id":"999", "enabled":false, "mode":0, "default_channel_ids":["123"],
  "prompts":[{"id":"111111111111111111","type":0,"title":"Pick","single_select":true,"required":true,"in_onboarding":false,
    "options":[{"id":"18446744073709551615","title":"News","channel_ids":["123"],"role_ids":["456"],
      "description":"Daily", "emoji":{"id":"777777777777777777","name":"wave","animated":true}}]}]
}`

func TestAccServerOnboardingPreserveImport(t *testing.T) {
	m := newMockDiscord(t)
	var live map[string]any
	if err := json.Unmarshal([]byte(existingOnboarding), &live); err != nil {
		t.Fatal(err)
	}
	m.onboard["999"] = live

	const rn = "discord_server_onboarding.test"
	const partial = `resource "discord_server_onboarding" "test" {
  server_id = "999"
  enabled = false
  mode = 0
`
	const omitted = partial + "}"
	const mode = `resource "terraform_data" "mode" { input = 1 }
resource "discord_server_onboarding" "test" {
  server_id = "999"
  enabled = false
  mode = terraform_data.mode.output
}`
	const rekey = `resource "terraform_data" "title" { input = "Pick" }
resource "discord_server_onboarding" "test" {
  server_id = "999"
  enabled = false
  mode = 1
  prompts = [{
    key = "pick"
    type = 0
    title = terraform_data.title.output
    options = [{
      key = "news"
      title = "News"
      description = "Daily"
      emoji_id = "777777777777777777"
      emoji_name = "wave"
    }]
  }]
}`
	const clear = `resource "terraform_data" "prompts" { input = [] }
` + partial + `
  prompts = terraform_data.prompts.output
}`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: omitted, ResourceName: rn, ImportState: true, ImportStatePersist: true, ImportStateId: "999"},
			{Config: omitted, PlanOnly: true},
			{Config: partial + "  prompts = null\n  default_channel_ids = null\n}", PlanOnly: true},
			{Config: mode, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "mode", "1"),
				resource.TestCheckResourceAttr(rn, "prompts.0.id", "111111111111111111"),
				resource.TestCheckResourceAttr(rn, "prompts.0.options.0.id", "18446744073709551615"),
				resource.TestCheckResourceAttr(rn, "prompts.0.options.0.emoji_animated", "true"),
				resource.TestCheckResourceAttr(rn, "default_channel_ids.#", "1"),
			)},
			{Config: mode, PlanOnly: true},
			{Config: rekey, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "prompts.0.key", "pick"),
				resource.TestCheckResourceAttr(rn, "prompts.0.id", "111111111111111111"),
				resource.TestCheckResourceAttr(rn, "prompts.0.options.0.key", "news"),
				resource.TestCheckResourceAttr(rn, "prompts.0.options.0.id", "18446744073709551615"),
				resource.TestCheckResourceAttr(rn, "prompts.0.options.0.role_ids.#", "1"),
				resource.TestCheckResourceAttr(rn, "default_channel_ids.#", "1"),
			)},
			{Config: rekey, PlanOnly: true},
			{Config: clear, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "prompts.#", "0"),
				resource.TestCheckResourceAttr(rn, "default_channel_ids.#", "1"),
			)},
			{Config: partial + "  default_channel_ids = []\n}", Check: resource.TestCheckResourceAttr(rn, "default_channel_ids.#", "0")},
		},
	})
}

// A saved plan is not a fresh source for an omitted collection. Simulate a
// prompt and an option inserted in Discord before an unrelated update.
func TestServerOnboardingPreserveLateAdditions(t *testing.T) {
	r := NewServerOnboardingResource()
	ctx := t.Context()
	current := strings.NewReplacer(
		`"default_channel_ids":["123"]`, `"default_channel_ids":["123","789"]`,
		`"prompts":[`, `"prompts":[{"id":"888888888888888888","type":1,"title":"Region","single_select":false,"required":false,"in_onboarding":true,"options":[{"id":"999999999999999999","title":"EU","channel_ids":[],"role_ids":[]}]},`,
		`"options":[`, `"options":[{"id":"555555555555555555","title":"Chat","channel_ids":[],"role_ids":[]},`,
	).Replace(existingOnboarding)
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		if q.Method != "GET" || q.URL.Path != "/guilds/999/onboarding" {
			t.Errorf("unexpected request %s %v", q.Method, q.URL)
		}
		fmt.Fprint(w, current)
	})
	prior := resourceState(t, r, `{"server_id":"999","enabled":false,"mode":0,"default_channel_ids":["123"],
      "prompts":[{"id":"111111111111111111","key":"pick","title":"Pick","type":0,
        "options":[{"id":"18446744073709551615","key":"news","title":"News"}]}]}`)
	cfg := resourceState(t, r, `{"server_id":"999","enabled":false,"mode":1}`)
	plan := tfsdk.Plan(prior)
	var m serverOnboardingResourceModel
	if d := plan.Get(ctx, &m); d.HasError() {
		t.Fatal(d)
	}
	m.Mode = types.Int64Value(1)
	if d := plan.Set(ctx, &m); d.HasError() {
		t.Fatal(d)
	}
	resp := fwresource.UpdateResponse{State: prior}
	r.Update(ctx, fwresource.UpdateRequest{State: prior, Config: tfsdk.Config(cfg), Plan: plan}, &resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), "new plan") || !resp.State.Raw.Equal(prior.Raw) {
		t.Fatalf("expected a stale plan error and unchanged state, got %v", resp.Diagnostics)
	}
	read := fwresource.ReadResponse{State: prior}
	r.Read(ctx, fwresource.ReadRequest{State: prior}, &read)
	if read.Diagnostics.HasError() {
		t.Fatal(read.Diagnostics)
	}
	if d := read.State.Get(ctx, &m); d.HasError() {
		t.Fatal(d)
	}
	var prompts []onboardingPromptModel
	if d := m.Prompts.ElementsAs(ctx, &prompts, false); d.HasError() || len(prompts) != 2 {
		t.Fatalf("prompts=%v diagnostics=%v", prompts, d)
	}
	opts := onboardingTestOptionsOf(t, ctx, prompts[1])
	if prompts[0].Key.ValueString() != "888888888888888888" || prompts[1].Key.ValueString() != "pick" ||
		len(opts) != 2 || opts[0].Key.ValueString() != "555555555555555555" || opts[1].Key.ValueString() != "news" {
		t.Fatalf("misassigned keys: %v", m.Prompts)
	}
}

func TestServerOnboardingRefusesAmbiguousKeys(t *testing.T) {
	const prompt, left, right = "111111111111111111", "222222222222222222", "333333333333333333"
	prior := onboardingTestPrompts(t, onboardingTestPrompt(t, types.StringValue(prompt), prompt,
		onboardingTestOption(types.StringValue(left), left, "News"),
		onboardingTestOption(types.StringValue(right), right, "News"),
	))
	for _, key := range []string{"", "local"} {
		cfg := onboardingTestPrompts(t, onboardingTestPrompt(t, types.StringValue(prompt), "",
			onboardingTestOption(types.StringValue(key), "", "News"),
			onboardingTestOption(types.StringValue("sports"), "", "News"),
		))
		resp := &planmodifier.ListResponse{PlanValue: cfg}
		onboardingIdentity().PlanModifyList(t.Context(), planmodifier.ListRequest{
			ConfigValue: cfg, PlanValue: cfg, StateValue: prior,
		}, resp)
		want := "Ambiguous onboarding option"
		if key == "" {
			want = "Empty onboarding option key"
		}
		if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), want) {
			t.Fatalf("expected %q for key %q, got %v", want, key, resp.Diagnostics)
		}
	}
}

// A create also targets the guild's existing singleton. Assert the exact
// write shape so the test cannot pass just because the mock kept a field.
func TestServerOnboardingAdopt(t *testing.T) {
	const expected = `{
      "enabled":false,"mode":1,"default_channel_ids":["123"],
      "prompts":[{"id":"111111111111111111","type":0,"title":"Pick","single_select":true,"required":true,"in_onboarding":false,
        "options":[{"id":"18446744073709551615","title":"News","channel_ids":["123"],"role_ids":["456"],
          "description":"Daily","emoji_id":"777777777777777777","emoji_name":"wave","emoji_animated":true}]}]
    }`
	var want map[string]any
	if err := json.Unmarshal([]byte(expected), &want); err != nil {
		t.Fatal(err)
	}
	for name, reply := range map[string]string{
		"valid":             existingOnboarding,
		"missing mode":      strings.Replace(existingOnboarding, `"mode":0,`, "", 1),
		"missing flag":      strings.Replace(existingOnboarding, `"required":true,`, "", 1),
		"invalid emoji":     strings.Replace(existingOnboarding, `"777777777777777777"`, `"bad"`, 1),
		"missing prompts":   `{"guild_id":"999","enabled":false,"mode":0,"default_channel_ids":["123"]}`,
		"null defaults":     strings.Replace(existingOnboarding, `"default_channel_ids":["123"]`, `"default_channel_ids":null`, 1),
		"wrong guild":       strings.Replace(existingOnboarding, `"999"`, `"888"`, 1),
		"missing option ID": strings.Replace(existingOnboarding, `"id":"18446744073709551615",`, "", 1),
		"missing prompt ID": strings.Replace(existingOnboarding, `"id":"111111111111111111",`, "", 1),
	} {
		t.Run(name, func(t *testing.T) {
			r := NewServerOnboardingResource()
			calls := ""
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				calls += q.Method + " "
				if q.Method == http.MethodPut {
					got := decodeObject(q)
					if !reflect.DeepEqual(got, want) {
						t.Errorf("unexpected onboarding PUT: %v", got)
					}
					reply = strings.Replace(reply, `"mode":0`, `"mode":1`, 1)
				}
				fmt.Fprint(w, reply)
			})
			cfg := resourceState(t, r, `{"server_id":"999","enabled":false,"mode":1}`)
			resp := fwresource.CreateResponse{State: resourceState(t, r, "null")}
			r.Create(t.Context(), fwresource.CreateRequest{Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg)}, &resp)
			if name == "valid" {
				if resp.Diagnostics.HasError() || calls != "GET PUT GET " {
					t.Fatalf("calls=%q, diagnostics=%v", calls, resp.Diagnostics)
				}
			} else if !resp.Diagnostics.HasError() || calls != "GET " || !resp.State.Raw.IsNull() {
				t.Fatalf("unsafe create: calls=%q, diagnostics=%v", calls, resp.Diagnostics)
			}
		})
	}
}

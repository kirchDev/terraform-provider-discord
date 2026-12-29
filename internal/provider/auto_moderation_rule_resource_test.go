package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccAutoModerationRuleResource covers a nested-list resource: the flattened
// trigger_metadata (keyword_filter) and the nested actions list round-trip
// through create → update → import.
func TestAccAutoModerationRuleResource(t *testing.T) {
	newMockDiscord(t)
	const rn = "discord_auto_moderation_rule.test"

	cfg := func(name string) string {
		return fmt.Sprintf(`
resource "discord_auto_moderation_rule" "test" {
  server_id      = "999"
  name           = %q
  event_type     = 1
  trigger_type   = 1
  enabled        = true
  keyword_filter = ["badword"]
  actions        = [{ type = 1 }]
}
`, name)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{ // create
				Config: cfg("no badwords"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "name", "no badwords"),
					resource.TestCheckResourceAttr(rn, "event_type", "1"),
					resource.TestCheckResourceAttr(rn, "trigger_type", "1"),
					resource.TestCheckResourceAttr(rn, "enabled", "true"),
					resource.TestCheckResourceAttr(rn, "keyword_filter.#", "1"),
					resource.TestCheckResourceAttr(rn, "actions.#", "1"),
					resource.TestCheckResourceAttr(rn, "actions.0.type", "1"),
					resource.TestCheckResourceAttrSet(rn, "id"),
				),
			},
			{ // update name
				Config: cfg("blocked words"),
				Check:  resource.TestCheckResourceAttr(rn, "name", "blocked words"),
			},
			{ // import by "server_id/rule_id"
				ResourceName:      rn,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: importIDFunc(rn, "server_id", "id"),
			},
		},
	})
}

// TestAccAutoModerationRuleResourceMentionSpam covers the mention-spam trigger
// (trigger_type 5): mention_total_limit and mention_raid_protection_enabled
// round-trip through create → update → import.
func TestAccAutoModerationRuleResourceMentionSpam(t *testing.T) {
	newMockDiscord(t)
	const rn = "discord_auto_moderation_rule.mention"

	cfg := func(limit int, raid bool) string {
		return fmt.Sprintf(`
resource "discord_auto_moderation_rule" "mention" {
  server_id                       = "999"
  name                            = "no mention spam"
  event_type                      = 1
  trigger_type                    = 5
  enabled                         = true
  mention_total_limit             = %d
  mention_raid_protection_enabled = %t
  actions                         = [{ type = 1 }]
}
`, limit, raid)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{ // create with raid protection on
				Config: cfg(5, true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "trigger_type", "5"),
					resource.TestCheckResourceAttr(rn, "mention_total_limit", "5"),
					resource.TestCheckResourceAttr(rn, "mention_raid_protection_enabled", "true"),
					resource.TestCheckResourceAttrSet(rn, "id"),
				),
			},
			{ // update the limit, keep raid protection on
				Config: cfg(10, true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "mention_total_limit", "10"),
					resource.TestCheckResourceAttr(rn, "mention_raid_protection_enabled", "true"),
				),
			},
			{ // import by "server_id/rule_id"
				ResourceName:      rn,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: importIDFunc(rn, "server_id", "id"),
			},
		},
	})
}

func TestAutoModProfileValidation(t *testing.T) {
	for _, tc := range []struct{ name, config, want string }{
		{"valid", `"event_type":2,"trigger_type":6,"keyword_filter":["review"],"actions":[{"type":4}]`, ""},
		{"event", `"event_type":1,"trigger_type":6,"keyword_filter":["review"],"actions":[{"type":4}]`, "Incompatible AutoMod event"},
		{"action", `"event_type":1,"trigger_type":1,"actions":[{"type":4}]`, "Incompatible AutoMod action"},
		{"timeout", `"event_type":2,"trigger_type":6,"regex_patterns":["a"],"actions":[{"type":3,"duration_seconds":60}]`, "Incompatible AutoMod timeout"},
		{"profile metadata", `"event_type":2,"trigger_type":6,"keyword_filter":["review"],"actions":[{"type":4,"custom_message":"no"}]`, "Invalid action metadata"},
		{"missing channel", `"event_type":1,"trigger_type":3,"actions":[{"type":2}]`, "Invalid action metadata"},
		{"trigger metadata", `"event_type":1,"trigger_type":3,"keyword_filter":["review"],"actions":[{"type":1}]`, "Incompatible trigger metadata"},
		{"missing metadata", `"event_type":2,"trigger_type":6,"actions":[{"type":4}]`, "Missing profile filter"},
		{"empty actions", `"event_type":1,"trigger_type":3,"actions":[]`, "Invalid AutoMod actions"},
		{"presets", `"event_type":1,"trigger_type":4,"presets":[4],"actions":[{"type":1}]`, "Invalid keyword preset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertResourceValidation(t, "auto_moderation_rule", `{"server_id":"999","name":"test",`+tc.config+"}", tc.want)
		})
	}
}

func TestAccAutoModMemberProfile(t *testing.T) {
	newMockDiscord(t)
	const rn = "discord_auto_moderation_rule.profile"
	config := func(filter string) string {
		return fmt.Sprintf(`
resource "discord_auto_moderation_rule" "profile" {
  server_id = "999"
  name = "Review profiles"
  event_type = 2
  trigger_type = 6
  keyword_filter = [%q]
  regex_patterns = ["test.*"]
  allow_list = ["tester"]
  actions = [{type=4}, {type=2, channel_id="123"}]
}
data "discord_auto_moderation_rule" "one" {
  server_id = "999"
  rule_id = discord_auto_moderation_rule.profile.id
  depends_on = [discord_auto_moderation_rule.profile]
}
data "discord_auto_moderation_rules" "all" {
  server_id = "999"
  depends_on = [discord_auto_moderation_rule.profile]
}
`, filter)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config("first"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "trigger_type", "6"),
				resource.TestCheckResourceAttr(rn, "creator_id", mockAppUserID),
				resource.TestCheckResourceAttr(rn, "actions.0.type", "4"),
				resource.TestCheckResourceAttr("data.discord_auto_moderation_rule.one", "actions.1.channel_id", "123"),
				resource.TestCheckResourceAttr("data.discord_auto_moderation_rules.all", "rules.0.actions.0.type", "4"),
			)},
			{Config: config("second"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckTypeSetElemAttr(rn, "keyword_filter.*", "second"),
				resource.TestCheckTypeSetElemAttr("data.discord_auto_moderation_rule.one", "allow_list.*", "tester"),
				resource.TestCheckTypeSetElemAttr("data.discord_auto_moderation_rules.all", "rules.0.regex_patterns.*", "test.*"),
				resource.TestCheckNoResourceAttr(rn, "mention_total_limit"),
			)},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateIdFunc: importIDFunc(rn, "server_id", "id")},
		},
	})
}

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Discord replaces the complete list. A topic edit or a local key adoption
// must not even send a copy of the old list with all its IDs.
func checkNoTagWrites(m *mockDiscord, rn string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs := s.RootModule().Resources[rn]
		if rs == nil {
			return fmt.Errorf("missing %s", rn)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, patch := range m.channelPatches[rs.Primary.ID] {
			if _, sent := patch["available_tags"]; sent {
				return fmt.Errorf("an unrelated update included available_tags")
			}
		}
		return nil
	}
}

func TestAccPostChannelTagLifecycle(t *testing.T) {
	for _, kind := range []string{"discord_forum_channel", "discord_media_channel"} {
		t.Run(kind, func(t *testing.T) {
			m := newMockDiscord(t)
			rn := kind + ".test"
			config := func(tags string) string {
				return fmt.Sprintf(`
resource %q "test" {
  server_id = "999"
  name      = "ideas"
  %s
}
`, kind, tags)
			}
			const managed = `available_tags = [{key = "a", name = "Help"}]`
			var id, tag string
			keep := resource.ComposeAggregateTestCheckFunc(
				checkAttrEquals(rn, "available_tags.0.id", &tag),
				resource.TestCheckResourceAttr(rn, "available_tags.0.key", "a"),
				checkNoTagWrites(m, rn),
			)
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
				Steps: []resource.TestStep{
					{Config: config(managed), Check: resource.ComposeAggregateTestCheckFunc(
						captureAttr(rn, "id", &id), captureAttr(rn, "available_tags.0.id", &tag),
					)},
					{Config: config(""), Check: keep},
					{Config: config("available_tags = null"), Check: keep},
					{Config: config("available_tags = []"), Check: resource.ComposeAggregateTestCheckFunc(
						resource.TestCheckResourceAttr(rn, "available_tags.#", "0"),
						func(*terraform.State) error {
							if sent := m.forumTagIDsSent(id); len(sent) != 1 || len(sent[0]) != 0 {
								return fmt.Errorf("expected a single empty list, got %v", sent)
							}
							return nil
						},
					)},
					{Config: config(managed), Check: resource.ComposeAggregateTestCheckFunc(
						checkAttrEquals(rn, "id", &id),
						resource.TestCheckResourceAttr(rn, "available_tags.0.key", "a"),
						resource.TestCheckResourceAttrWith(rn, "available_tags.0.id", func(got string) error {
							if got == "" || got == tag {
								return fmt.Errorf("expected a fresh tag ID")
							}
							return nil
						}),
					)},
					{Config: config(managed), PlanOnly: true},
				},
			})
		})
	}
}

func TestAccPostChannelIgnoredTags(t *testing.T) {
	for _, kind := range []string{"discord_forum_channel", "discord_media_channel"} {
		t.Run(kind, func(t *testing.T) {
			m := newMockDiscord(t)
			rn := kind + ".test"
			config := func(name string) string {
				return fmt.Sprintf(`
resource %q "test" {
  server_id      = "999"
  name           = %q
  available_tags = [{key = "a", name = "Help"}]
  lifecycle { ignore_changes = [available_tags] }
}
`, kind, name)
			}
			const other = "9007199254740995"
			var id, original string
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
				Steps: []resource.TestStep{
					{Config: config("ideas"), Check: resource.ComposeAggregateTestCheckFunc(
						captureAttr(rn, "id", &id), captureAttr(rn, "available_tags.0.id", &original),
					)},
					{
						Config: config("renamed"),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{postChannelPlanHook(func() {
								m.mu.Lock()
								defer m.mu.Unlock()
								channel := m.channels[id]
								channel["available_tags"] = append(channel["available_tags"].([]any), map[string]any{"id": other, "name": "Late"})
							})},
						},
						ExpectError: regexp.MustCompile("Channel tags changed"),
					},
					{
						PreConfig: func() {
							m.mu.Lock()
							defer m.mu.Unlock()
							if len(m.channelPatches[id]) != 0 || m.channels[id]["name"] != "ideas" {
								t.Fatal("stale plan wrote to Discord")
							}
						},
						Config: config("renamed"),
						Check: resource.ComposeAggregateTestCheckFunc(
							checkNoTagWrites(m, rn),
							resource.TestCheckResourceAttr(rn, "name", "renamed"),
							checkAttrEquals(rn, "available_tags.0.id", &original),
							resource.TestCheckResourceAttr(rn, "available_tags.0.key", "a"),
							resource.TestCheckResourceAttr(rn, "available_tags.1.id", other),
							resource.TestCheckResourceAttr(rn, "available_tags.1.key", other),
						),
					},
					{Config: config("renamed"), PlanOnly: true},
				},
			})
		})
	}
}

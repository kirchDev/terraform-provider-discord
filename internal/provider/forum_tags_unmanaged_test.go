package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Emulate an external edit between creating and applying a saved plan.
type postChannelPlanHook func()

func (hook postChannelPlanHook) CheckPlan(context.Context, plancheck.CheckPlanRequest, *plancheck.CheckPlanResponse) {
	hook()
}

func TestAccPostChannelUnmanagedTags(t *testing.T) {
	for _, kind := range []string{"discord_forum_channel", "discord_media_channel"} {
		t.Run(kind, func(t *testing.T) {
			m := newMockDiscord(t)
			rn := kind + ".test"
			config := func(name string) string {
				return fmt.Sprintf(`
resource %q "test" {
  server_id = "999"
  name      = %q
}
`, kind, name)
			}
			const tagID = "9007199254740993"
			const otherID = "9007199254740995"
			var id string
			addTag := func(tagID, name string, moderated bool) {
				m.mu.Lock()
				defer m.mu.Unlock()
				channel := m.channels[id]
				tags, _ := channel["available_tags"].([]any)
				channel["available_tags"] = append(tags, map[string]any{"id": tagID, "name": name, "moderated": moderated})
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
				Steps: []resource.TestStep{
					{Config: config("ideas"), Check: captureAttr(rn, "id", &id)},
					{
						PreConfig: func() { addTag(tagID, "Help", true) },
						Config:    config("ideas"),
						PlanOnly:  true,
					},
					{
						Config: config("ideas"),
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(rn, "available_tags.#", "1"),
							resource.TestCheckResourceAttr(rn, "available_tags.0.id", tagID),
							resource.TestCheckResourceAttr(rn, "available_tags.0.key", tagID),
							resource.TestCheckResourceAttr(rn, "available_tags.0.name", "Help"),
							resource.TestCheckResourceAttr(rn, "available_tags.0.moderated", "true"),
							func(*terraform.State) error {
								m.mu.Lock()
								defer m.mu.Unlock()
								if patches := m.channelPatches[id]; len(patches) != 0 {
									return fmt.Errorf("unexpected PATCH after reading unmanaged tags: %v", patches)
								}
								return nil
							},
						),
					},
					{
						Config: config("renamed"),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{postChannelPlanHook(func() { addTag(otherID, "Other", false) })},
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(rn, "name", "renamed"),
							resource.TestCheckResourceAttr(rn, "available_tags.#", "2"),
							resource.TestCheckResourceAttr(rn, "available_tags.0.id", tagID),
							resource.TestCheckResourceAttr(rn, "available_tags.1.id", otherID),
							resource.TestCheckResourceAttr(rn, "available_tags.1.key", otherID),
							func(*terraform.State) error {
								m.mu.Lock()
								defer m.mu.Unlock()
								patches := m.channelPatches[id]
								if len(patches) != 1 || patches[0]["name"] != "renamed" {
									return fmt.Errorf("expected a single rename, got %v", patches)
								}
								if _, sent := patches[0]["available_tags"]; sent {
									return fmt.Errorf("rename included unmanaged tags: %v", patches)
								}
								return nil
							},
						),
					},
					{Config: config("renamed"), PlanOnly: true},
				},
			})
		})
	}
}

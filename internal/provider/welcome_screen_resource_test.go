package provider

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestAccWelcomeScreenUnmanagedChannels(t *testing.T) {
	enabled := true
	screen := map[string]any{
		"description": "Hello",
		"welcome_channels": []any{
			map[string]any{"channel_id": "4", "description": "Start", "emoji_id": nil, "emoji_name": nil},
		},
	}
	var patches []map[string]any
	server := mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /guilds/3":
			features := []string{"COMMUNITY"}
			if enabled {
				features = append(features, "WELCOME_SCREEN_ENABLED")
			}
			writeJSON(w, http.StatusOK, map[string]any{"features": features})
		case "PATCH /guilds/3/welcome-screen":
			body := decodeObject(r)
			patches = append(patches, body)
			for k, v := range body {
				if k == "enabled" {
					enabled = v.(bool)
				} else {
					screen[k] = v
				}
			}
			fallthrough
		case "GET /guilds/3/welcome-screen":
			writeJSON(w, http.StatusOK, screen)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	const rn = "discord_welcome_screen.test"
	config := func(fields string) string {
		return fmt.Sprintf(`resource "discord_welcome_screen" "test" {
  server_id = "3"
  %s
}
`, fields)
	}
	imported := config(`description = "Hello"`)
	unknownEnabled := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
		plancheck.ExpectUnknownValue(rn, tfjsonpath.New("enabled")),
	}}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: imported, ResourceName: rn, ImportState: true, ImportStatePersist: true,
				ImportStateId: "3", ImportStateVerifyIdentifierAttribute: "server_id",
			},
			{
				Config:           imported,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "enabled", "true"),
					resource.TestCheckResourceAttr(rn, "welcome_channels.0.channel_id", "4"),
				),
			},
			{
				Config:           config(`enabled = terraform_data.toggle.output`) + `resource "terraform_data" "toggle" { input = false }`,
				ConfigPlanChecks: unknownEnabled,
				Check:            resource.TestCheckResourceAttr(rn, "enabled", "false"),
			},
			{
				Config:           config("description = \"Changed\"\n  welcome_channels = null"),
				ConfigPlanChecks: unknownEnabled,
				Check:            resource.TestCheckResourceAttr(rn, "welcome_channels.#", "1"),
			},
			{
				Config:           config("welcome_channels = []"),
				ConfigPlanChecks: unknownEnabled,
				Check:            resource.TestCheckResourceAttr(rn, "welcome_channels.#", "0"),
			},
		},
	})
	server.Close()
	want := []map[string]any{
		{"enabled": false}, {"description": "Changed"}, {"welcome_channels": []any{}},
		{"enabled": false}, // Destroy disables the welcome screen.
	}
	if !reflect.DeepEqual(patches, want) {
		t.Fatalf("got PATCH bodies %#v, want %#v", patches, want)
	}
}

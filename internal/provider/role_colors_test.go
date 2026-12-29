package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestRoleColorValidation(t *testing.T) {
	for _, tc := range []struct{ name, values, want string }{
		{"colors", `"colors":{"primary_color":0}`, ""},
		{"legacy", `"color":555`, ""},
		{"both", `"color":555,"colors":{"primary_color":555}`, "Conflicting role colors"},
		{"gradient", `"colors":{"primary_color":123,"secondary_color":16777215}`, ""},
		{"missing", `"colors":{"secondary_color":555}`, "Missing primary role color"},
		{"invalid hologram", `"colors":{"primary_color":1,"tertiary_color":16761760}`, "Invalid holographic role colors"},
		{"hologram", `"colors":{"primary_color":11127295,"secondary_color":16759788,"tertiary_color":16761760}`, ""},
		{"icons", `"icon_data_uri":"test","unicode_emoji":"🌟"`, "Conflicting role icons"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertResourceValidation(t, "role", `{"server_id":"1",`+tc.values+`}`, tc.want)
		})
	}
}

func TestRoleColorsPayloadAndTags(t *testing.T) {
	var a roleAttributes
	if err := json.Unmarshal([]byte(`{"color":724,"tags":{"bot_id":"9007199254740993","premium_subscriber":null,"guild_connections":null}}`), &a); err != nil {
		t.Fatal(err)
	}
	if a.colors().Primary != 724 || a.colors().Secondary != nil {
		t.Fatalf("flat color: %+v", a)
	}
	tags := a.Tags.value().Attributes()
	if !tags["bot_id"].Equal(types.StringValue("9007199254740993")) || !tags["premium_subscriber"].Equal(types.BoolValue(true)) || !tags["guild_connections"].Equal(types.BoolValue(true)) || !tags["available_for_purchase"].Equal(types.BoolValue(false)) {
		t.Fatalf("incorrect role tags: %+v", tags)
	}
	r := roleResource{}
	body := r.body(&roleResourceModel{Color: types.Int64Value(724), Description: types.StringValue("legacy")})
	data, err := json.Marshal(body["colors"])
	if err != nil || string(data) != `{"primary_color":724,"secondary_color":null,"tertiary_color":null}` {
		t.Fatalf("colors payload: %s (%v)", data, err)
	}
	for _, k := range []string{"description", "color", "position"} {
		if _, ok := body[k]; ok {
			t.Errorf("role request should omit %s", k)
		}
	}
	if _, ok := r.body(&roleResourceModel{})["colors"]; ok {
		t.Error("unmanaged colors sent in update")
	}
}

func TestAccRoleColorsMigration(t *testing.T) {
	newMockDiscord(t)
	const rn = "discord_role.test"
	cfg := func(colors string) string {
		return fmt.Sprintf(`
resource "discord_role" "test" {
  server_id = "999"
  name = "Test"
  %s
}
data "discord_role" "one" {
  server_id = "999"
  role_id   = discord_role.test.id
}
data "discord_roles" "all" {
  server_id = "999"
  depends_on = [discord_role.test]
}
`, colors)
	}
	legacy := cfg("color = 724")
	solid := cfg("colors = {primary_color = 724}")
	gradient := cfg("colors = {primary_color = 724, secondary_color = 850}")
	hologram := cfg("colors = {primary_color = 11127295, secondary_color = 16759788, tertiary_color = 16761760}")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: legacy, Check: resource.TestCheckResourceAttr(rn, "colors.primary_color", "724")},
			{Config: legacy, PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: solid, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "color", "724"),
				resource.TestCheckNoResourceAttr(rn, "colors.secondary_color"),
				resource.TestCheckNoResourceAttr(rn, "colors.tertiary_color"),
				resource.TestCheckResourceAttr("data.discord_role.one", "colors.primary_color", "724"),
				resource.TestCheckResourceAttr("data.discord_roles.all", "roles.0.colors.primary_color", "724"),
			)},
			{Config: gradient, Check: resource.TestCheckResourceAttr(rn, "colors.secondary_color", "850")},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateIdFunc: importIDFunc(rn, "server_id", "id")},
			{Config: hologram, Check: resource.TestCheckResourceAttr(rn, "colors.tertiary_color", "16761760")},
			{Config: solid, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "colors.primary_color", "724"),
				resource.TestCheckNoResourceAttr(rn, "colors.secondary_color"),
				resource.TestCheckNoResourceAttr(rn, "colors.tertiary_color"),
			)},
			{Config: solid, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
}

func TestAccRoleColorsUnrelatedEdits(t *testing.T) {
	const rn = "discord_role.test"
	const hologram = "color = 11127295"
	const gradient = "colors = {primary_color = 724, secondary_color = 850}"
	const solid = "colors = {primary_color = 724}"
	cfg := func(name, colors string) string {
		return fmt.Sprintf(`resource "discord_role" "test" {
  server_id = "999"
  name = %q
  %s
}`, name, colors)
	}
	role := map[string]any{"id": "7", "permissions": "0", "position": 1}
	var external atomic.Bool
	var patches atomic.Int32
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "POST /guilds/999/roles":
			maps.Copy(role, decodeObject(q))
		case "GET /guilds/999/roles/7":
			if external.Swap(false) {
				role["colors"] = map[string]any{"primary_color": 11127295, "secondary_color": 16759788, "tertiary_color": 16761760}
			}
		case "PATCH /guilds/999/roles/7":
			body := decodeObject(q)
			if _, ok := body["color"]; ok {
				t.Error("legacy key in PATCH")
			}
			colors, sent := body["colors"]
			switch patches.Add(1) {
			case 1, 4:
				if sent {
					t.Errorf("unrelated rename sent colors %v", colors)
				}
			case 2, 5:
				if !reflect.DeepEqual(colors, map[string]any{"primary_color": float64(724), "secondary_color": nil, "tertiary_color": nil}) {
					t.Errorf("expected explicit solid color, got %v", colors)
				}
			case 3:
				if !reflect.DeepEqual(colors, map[string]any{"primary_color": float64(724), "secondary_color": float64(850), "tertiary_color": nil}) {
					t.Errorf("expected explicit gradient, got %v", colors)
				}
			default:
				t.Errorf("unexpected PATCH %v", body)
			}
			maps.Copy(role, body)
		case "DELETE /guilds/999/roles/7":
			w.WriteHeader(204)
			return
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
			return
		}
		writeJSON(w, 200, role)
	})
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: cfg("Original", hologram)},
		{Config: cfg("Renamed", hologram), PreConfig: func() { external.Store(true) }, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(rn, "colors.secondary_color", "16759788"),
			resource.TestCheckResourceAttr(rn, "colors.tertiary_color", "16761760"),
		)},
		{Config: cfg("Renamed", hologram), PlanOnly: true},
		{Config: cfg("Renamed", "color = 724"), Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckNoResourceAttr(rn, "colors.secondary_color"),
			resource.TestCheckNoResourceAttr(rn, "colors.tertiary_color"),
		)},
		{Config: cfg("Renamed", gradient), Check: resource.TestCheckResourceAttr(rn, "colors.secondary_color", "850")},
		{Config: cfg("Other", gradient), Check: resource.TestCheckResourceAttr(rn, "colors.secondary_color", "850")},
		{Config: cfg("Other", solid), Check: resource.TestCheckNoResourceAttr(rn, "colors.secondary_color")},
		{Config: cfg("Other", solid), PlanOnly: true},
	}})
	if patches.Load() != 5 {
		t.Fatalf("got %d PATCH requests", patches.Load())
	}
}

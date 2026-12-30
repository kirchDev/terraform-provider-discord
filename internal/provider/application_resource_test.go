package provider

import (
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccApplicationProfiles(t *testing.T) {
	const appName = "discord_application.test"
	const botName = "discord_application_bot.test"
	const image = "data:image/png;base64,QQ=="
	app := map[string]any{
		"id": "7", "name": "Example", "description": "Before", "flags": int64(8192 + 64), "flags_new": "18446744073709551615",
		"bot": map[string]string{"id": "7"}, "custom_install_url": "https://example.org/install",
		"event_webhooks_status": 3, "owner": map[string]string{"id": "99"}, "verify_key": "public-key",
	}
	bot := map[string]any{"id": "7", "username": "Bot", "discriminator": "1234", "banner": "original"}
	appWrites, botWrites := 0, 0
	mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /applications/@me":
			writeJSON(w, http.StatusOK, app)
		case "GET /users/@me":
			writeJSON(w, http.StatusOK, bot)
		case "PATCH /applications/@me":
			appWrites++
			body := decodeObject(r)
			switch appWrites {
			case 1:
				if body["description"] != "First" || body["icon"] != image || body["cover_image"] != image || body["flags"] != float64(8192+32768) || body["event_webhooks_status"] != float64(2) || body["event_webhooks_url"] != "https://example.org/events" || body["interactions_endpoint_url"] != "https://example.org/interactions" || body["role_connections_verification_url"] != "https://example.org/verify" {
					t.Errorf("wrong initial application settings: %v", body)
				}
				settings, ok := body["install_params"].(map[string]any)
				if !ok || settings["permissions"] != "9007199254740993" {
					t.Errorf("install settings: %v", settings)
				}
				if _, ok := body["integration_types_config"].(map[string]any); !ok {
					t.Errorf("missing install contexts: %v", body)
				}
				if _, ok := body["custom_install_url"]; ok {
					t.Error("unconfigured custom_install_url was changed")
				}
				body["icon"] = "icon-hash"
				body["cover_image"] = "cover-hash"
			case 2:
				want := map[string]any{"description": "Second", "event_webhooks_status": float64(1), "event_webhooks_types": []any{}, "event_webhooks_url": nil, "tags": []any{}, "flags": float64(32768), "cover_image": nil}
				if !reflect.DeepEqual(body, want) {
					t.Errorf("wrong partial PATCH: got %v, want %v", body, want)
				}
			default:
				t.Errorf("unexpected application PATCH: %v", body)
			}
			for _, key := range []string{"id", "name", "owner", "flags_new", "bot_public", "verify_key", "redirect_uris"} {
				if _, ok := body[key]; ok {
					t.Errorf("read-only attribute %s sent in PATCH", key)
				}
			}
			if flags, ok := body["flags"].(float64); ok {
				body["flags"] = int64(flags) | 64
			}
			maps.Copy(app, body)
			writeJSON(w, http.StatusOK, app)
		case "PATCH /users/@me":
			botWrites++
			body := decodeObject(r)
			if botWrites == 1 {
				if !reflect.DeepEqual(body, map[string]any{"username": "ExampleBot", "avatar": image}) {
					t.Errorf("wrong bot PATCH: %v", body)
				}
				body["avatar"] = "avatar-hash"
			} else if botWrites != 2 || !reflect.DeepEqual(body, map[string]any{"username": "ExampleBot", "banner": nil}) {
				t.Errorf("wrong image-only bot PATCH: %v", body)
			}
			maps.Copy(bot, body)
			writeJSON(w, http.StatusOK, bot)
		default:
			t.Errorf("unexpected profile operation %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	config := func(appExtra, botExtra string) string {
		return fmt.Sprintf(`
resource "discord_application" "test" {
  icon_data_uri = %q
  install_params = {
    scopes      = ["bot", "applications.commands"]
    permissions = "9007199254740993"
  }
  integration_types_config = {
    "0" = {}
    "1" = { oauth2_install_params = { scopes = ["applications.commands"], permissions = "0" } }
  }
  %s
}
resource "discord_application_bot" "test" {
  avatar_data_uri = %q
  %s
}
`, image, appExtra, image, botExtra)
	}
	first := config(`
  description = "First"
  tags = ["game", "fun"]
  cover_image_data_uri = "data:image/png;base64,QQ=="
  event_webhooks_url = "https://example.org/events"
  event_webhooks_status = 2
  event_webhooks_types = ["APPLICATION_AUTHORIZED"]
  interactions_endpoint_url = "https://example.org/interactions"
  role_connections_verification_url = "https://example.org/verify"
  gateway_guild_members_limited = true
 `, `username = "ExampleBot"`)
	second := config(`
  description = "Second"
  tags = []
  cover_image_data_uri = ""
  event_webhooks_url = ""
  event_webhooks_status = 1
  event_webhooks_types = []
  gateway_presence_limited = false
 `, `banner_data_uri = ""`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: first, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(appName, "id", "7"),
				resource.TestCheckResourceAttr(appName, "bot_id", "7"),
				resource.TestCheckResourceAttr(appName, "icon_hash", "icon-hash"),
				resource.TestCheckResourceAttr(appName, "cover_image_hash", "cover-hash"),
				resource.TestCheckResourceAttr(appName, "flags_new", "18446744073709551615"),
				resource.TestCheckResourceAttr(appName, "gateway_presence_limited", "true"),
				resource.TestCheckResourceAttr(appName, "gateway_guild_members_limited", "true"),
				resource.TestCheckResourceAttr(appName, "install_params.permissions", "9007199254740993"),
				resource.TestCheckResourceAttr(appName, "integration_types_config.1.oauth2_install_params.permissions", "0"),
				resource.TestCheckResourceAttr(botName, "username", "ExampleBot"),
				resource.TestCheckResourceAttr(botName, "avatar_hash", "avatar-hash"),
			)},
			{Config: first, PlanOnly: true},
			{ResourceName: appName, ImportState: true, ImportStateId: "7", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"icon_data_uri", "cover_image_data_uri"}},
			{ResourceName: botName, ImportState: true, ImportStateId: "7", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"avatar_data_uri"}},
			{Config: second, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(appName, "description", "Second"),
				resource.TestCheckResourceAttr(appName, "tags.#", "0"),
				resource.TestCheckResourceAttr(appName, "gateway_presence_limited", "false"),
				resource.TestCheckResourceAttr(appName, "gateway_guild_members_limited", "true"),
				resource.TestCheckResourceAttr(appName, "custom_install_url", "https://example.org/install"),
				resource.TestCheckResourceAttr(appName, "event_webhooks_url", ""),
				resource.TestCheckResourceAttr(appName, "event_webhooks_types.#", "0"),
				resource.TestCheckNoResourceAttr(appName, "cover_image_hash"),
				resource.TestCheckNoResourceAttr(botName, "banner_hash"),
			)},
			{Config: second, PlanOnly: true},
			{ResourceName: appName, ImportState: true, ImportStateId: "8", ExpectError: regexp.MustCompile("Unexpected Discord application")},
			{ResourceName: botName, ImportState: true, ImportStateId: "8", ExpectError: regexp.MustCompile("Unexpected Discord bot user")},
		},
	})
}

func TestAccApplicationRoleConnectionMetadata(t *testing.T) {
	const rn = "discord_application_role_connection_metadata.test"
	records := []any{map[string]any{"key": "old", "type": 3, "name": "Old", "description": "Old"}}
	puts := 0
	server := mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/applications/7/role-connections/metadata" || (r.Method != "GET" && r.Method != "PUT") {
			t.Errorf("unexpected metadata operation %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Method == "PUT" {
			puts++
			records = decodeArray(r)
			if records == nil || puts > 3 || len(records) != 3-puts {
				t.Errorf("PUT #%d got %v", puts, records)
			}
			for _, raw := range records {
				item := raw.(map[string]any)
				if _, ok := item["id"]; ok {
					t.Error("metadata has no id")
				}
				if _, ok := item["name_localizations"]; !ok {
					item["name_localizations"] = nil
				}
			}
		}
		writeJSON(w, http.StatusOK, records)
	})
	config := func(extra string) string {
		return fmt.Sprintf(`
resource "discord_application_role_connection_metadata" "test" {
  application_id = "7"
  records = [
    {
      key = "level"
      type = 2
      name = "Level"
      name_localizations = { de = "Stufe" }
      description = "Level reached"
      description_localizations = { de = "Erreichte Stufe" }
    },
    %s
  ]
}
`, extra)
	}
	first := config(`{ key = "verified", type = 7, name = "Verified", description = "Email verified" }`)
	second := config("")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: first, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "id", "7"),
				resource.TestCheckResourceAttr(rn, "records.#", "2"),
				resource.TestCheckResourceAttr(rn, "records.0.name_localizations.de", "Stufe"),
				resource.TestCheckResourceAttr(rn, "records.1.key", "verified"),
			)},
			{ResourceName: rn, ImportState: true, ImportStateId: "7", ImportStateVerify: true},
			{Config: second, Check: resource.TestCheckResourceAttr(rn, "records.#", "1")},
			{Config: second, PlanOnly: true},
		},
	})
	server.Close()
	if puts != 3 || records == nil || len(records) != 0 {
		t.Errorf("destroy must PUT [], saw %d PUTs and %v", puts, records)
	}
}

func TestAccApplicationCommands(t *testing.T) {
	const global = "discord_application_command.launch"
	const guild = "discord_application_command.upload"
	const globalPath = "/applications/7/commands"
	const guildPath = "/applications/7/guilds/3/commands"
	commands := map[string]map[string]any{}
	mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch r.Method {
		case "POST":
			body := decodeObject(r)
			switch p {
			case globalPath:
				if body["type"] != float64(4) || body["handler"] != float64(2) || body["name"] != "launch" || body["description"] != "Launch" {
					t.Errorf("wrong entry point: %v", body)
				}
				if _, ok := body["dm_permission"]; ok {
					t.Error("unexpected legacy dm_permission")
				}
				// Discord omits duplicate translations of the default text.
				body["name_localizations"] = map[string]string{"de": "start"}
				body["id"] = "8"
				p += "/8"
			case guildPath:
				for _, field := range []string{"contexts", "integration_types", "dm_permission", "handler"} {
					if _, ok := body[field]; ok {
						t.Errorf("%s must never be set on a guild command", field)
					}
				}
				if body["type"] != float64(1) || body["default_member_permissions"] != "9007199254740993" {
					t.Errorf("wrong guild command: %v", body)
				}
				opts, ok := body["options"].([]any)
				if !ok || len(opts) != 1 || !reflect.DeepEqual(opts[0].(map[string]any)["file_types"], []any{"image", ".pdf"}) {
					t.Errorf("attachment options missing: %v", opts)
				}
				body["id"] = "9"
				p += "/9"
			default:
				t.Errorf("unexpected command POST to %s", p)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			body["version"] = "18446744073709551614"
			commands[p] = body
			writeJSON(w, http.StatusCreated, body)
		case "PATCH":
			body := decodeObject(r)
			if _, exists := body["type"]; exists {
				t.Error("type is immutable")
			}
			if _, exists := body["version"]; exists {
				t.Error("version is read-only")
			}
			switch p {
			case globalPath + "/8":
				if body["handler"] != float64(1) {
					t.Errorf("handler not updated: %v", body)
				}
			case guildPath + "/9":
				if _, ok := body["dm_permission"]; ok {
					t.Error("dm_permission must not be sent on guild PATCH")
				}
				for _, key := range []string{"default_member_permissions", "name_localizations", "description_localizations"} {
					if v, ok := body[key]; !ok || v != nil {
						t.Errorf("expected explicit null for %s: %v", key, body)
					}
				}
				if !reflect.DeepEqual(body["options"], []any{}) {
					t.Errorf("expected options reset: %v", body)
				}
			default:
				t.Errorf("unexpected PATCH %s", p)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			body["version"] = "18446744073709551615"
			maps.Copy(commands[p], body)
			writeJSON(w, http.StatusOK, commands[p])
		case "GET":
			if c, ok := commands[p]; ok {
				writeJSON(w, http.StatusOK, c)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case "DELETE":
			if _, ok := commands[p]; !ok {
				t.Errorf("unexpected DELETE %s", p)
			}
			delete(commands, p)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected command operation %s %s", r.Method, p)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	config := func(handler int, extra string) string {
		return fmt.Sprintf(`
resource "discord_application_command" "launch" {
  application_id = "7"
  type = 4
  handler = %d
  name = "launch"
  description = "Launch"
  name_localizations = { de = "start", "en-US" = "launch" }
  contexts = [0, 1, 2]
  integration_types = [0, 1]
}
resource "discord_application_command" "upload" {
  application_id = "7"
  guild_id = "3"
  name = "upload"
  description = "Upload a file"
  %s
}
`, handler, extra)
	}
	first := config(2, `
  dm_permission = true
  name_localizations = { de = "hochladen" }
  description_localizations = { de = "Datei hochladen" }
  default_member_permissions = "9007199254740993"
  options_json = jsonencode([{type = 11, name = "attachment", description = "File", file_types = ["image", ".pdf"]}])
 `)
	second := config(1, "")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: first, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(global, "handler", "2"),
				resource.TestCheckResourceAttr(global, "version", "18446744073709551614"),
				resource.TestCheckResourceAttr(global, "name_localizations.en-US", "launch"),
				resource.TestCheckResourceAttr(global, "contexts.#", "3"),
				resource.TestCheckResourceAttr(guild, "dm_permission", "true"),
				resource.TestCheckResourceAttr(guild, "default_member_permissions", "9007199254740993"),
			)},
			{Config: first, PlanOnly: true},
			{ResourceName: global, ImportState: true, ImportStateId: "7/8", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"name_localizations"}},
			// Import cannot determine which translations Terraform owns.
			{ResourceName: guild, ImportState: true, ImportStateId: "7/3/9", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"options_json", "dm_permission", "name_localizations", "description_localizations"}},
			{Config: second, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(global, "handler", "1"),
				resource.TestCheckResourceAttr(global, "version", "18446744073709551615"),
				resource.TestCheckNoResourceAttr(guild, "default_member_permissions"),
				resource.TestCheckNoResourceAttr(guild, "options_json"),
			)},
			{Config: second, PlanOnly: true},
		},
	})
}

func TestAccApplicationEmoji(t *testing.T) {
	const rn = "discord_application_emoji.test"
	const endpoint = "/applications/7/emojis"
	var emoji map[string]any
	mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST " + endpoint:
			body := decodeObject(r)
			if !reflect.DeepEqual(body, map[string]any{"name": "logo", "image": "data:image/png;base64,QQ=="}) {
				t.Errorf("unexpected create: %v", body)
			}
			emoji = map[string]any{"id": "20", "name": "logo", "require_colons": true, "available": true, "user": map[string]string{"id": "42"}}
			writeJSON(w, http.StatusCreated, emoji)
		case "GET " + endpoint + "/20":
			if emoji == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			writeJSON(w, http.StatusOK, emoji)
		case "PATCH " + endpoint + "/20":
			body := decodeObject(r)
			if !reflect.DeepEqual(body, map[string]any{"name": "updated"}) {
				t.Errorf("unexpected update: %v", body)
			}
			maps.Copy(emoji, body)
			writeJSON(w, http.StatusOK, emoji)
		case "DELETE " + endpoint + "/20":
			emoji = nil
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected emoji operation %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	const first = `
resource "discord_application_emoji" "test" {
  application_id = "7"
  name = "logo"
  image_data_uri = "data:image/png;base64,QQ=="
  roles = ["123"]
}
`
	const second = `
resource "discord_application_emoji" "test" {
  application_id = "7"
  name = "updated"
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: second, PlanOnly: true, ExpectError: regexp.MustCompile("Missing application emoji image")},
			{Config: first, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "id", "20"),
				resource.TestCheckResourceAttr(rn, "user_id", "42"),
				resource.TestCheckResourceAttr(rn, "require_colons", "true"),
				resource.TestCheckTypeSetElemAttr(rn, "roles.*", "123"),
			)},
			{Config: first, PlanOnly: true},
			{ResourceName: rn, ImportState: true, ImportStateId: "7/20", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"image_data_uri", "roles"}},
			{Config: second, Check: resource.TestCheckResourceAttr(rn, "name", "updated")},
			{Config: second, PlanOnly: true},
		},
	})
}

// A command created with the legacy switch can migrate to contexts in place.
// The computed dm_permission returned by Discord must not be echoed on PATCH.
func TestAccApplicationCommandDMConversion(t *testing.T) {
	const rn = "discord_application_command.test"
	var command map[string]any
	mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /applications/7/commands":
			command = decodeObject(r)
			if command["dm_permission"] != false || command["contexts"] != nil {
				t.Errorf("legacy DM setting missing: %v", command)
			}
			command["id"] = "8"
			command["version"] = "1"
			writeJSON(w, http.StatusCreated, command)
		case "GET /applications/7/commands/8":
			if command == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			writeJSON(w, http.StatusOK, command)
		case "PATCH /applications/7/commands/8":
			body := decodeObject(r)
			if _, exists := body["dm_permission"]; exists {
				t.Errorf("legacy option echoed when migrating: %v", body)
			}
			if !reflect.DeepEqual(body["contexts"], []any{float64(1)}) {
				t.Errorf("missing DM context: %v", body)
			}
			command["dm_permission"] = true
			command["version"] = "2"
			maps.Copy(command, body)
			writeJSON(w, http.StatusOK, command)
		case "DELETE /applications/7/commands/8":
			command = nil
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected command operation %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	config := func(setting string) string {
		return fmt.Sprintf(`
resource "discord_application_command" "test" {
  application_id = "7"
  name = "ping"
  description = "Reply"
  %s
}
`, setting)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config("dm_permission = false"), Check: resource.TestCheckResourceAttr(rn, "dm_permission", "false")},
			{Config: config("contexts = [1]"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "id", "8"),
				resource.TestCheckResourceAttr(rn, "dm_permission", "true"),
				resource.TestCheckResourceAttr(rn, "version", "2"),
			)},
			{Config: config("contexts = [1]"), PlanOnly: true},
		},
	})
}

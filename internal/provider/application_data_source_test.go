package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestApplicationAndBotDataSources(t *testing.T) {
	const id = "18446744073709551614"
	const flags = "18446744073709551615"
	const payload = `{
  "id":"18446744073709551614","name":"Example","description":"Example app","bot":{"id":"55"},
  "owner":{"id":"12"},"team":{"id":"13"},"flags":40960,"flags_new":"18446744073709551615",
  "verify_key":"public-key","bot_public":false,"bot_require_code_grant":true,"event_webhooks_status":3,
  "redirect_uris":["https://example.org/callback"],"approximate_user_authorization_count":1337,
  "event_webhooks_types":["APPLICATION_AUTHORIZED"],"tags":["games"],
  "install_params":{"scopes":["bot"],"permissions":"9007199254740993"},
  "integration_types_config":{"0":{},"1":{"oauth2_install_params":{"scopes":["applications.commands"],"permissions":"0"}}}
 }`
	data := readDataSource(t, NewApplicationDataSource(), "{}", lookupResponse(t, "/applications/@me", payload), "")
	for name, want := range map[string]attr.Value{
		"id": types.StringValue(id), "bot_id": types.StringValue("55"), "owner_id": types.StringValue("12"), "team_id": types.StringValue("13"),
		"flags": types.Int64Value(40960), "flags_new": types.StringValue(flags), "gateway_presence_limited": types.BoolValue(true),
		"gateway_guild_members_limited": types.BoolValue(true), "gateway_message_content_limited": types.BoolValue(false),
		"bot_public": types.BoolValue(false), "bot_require_code_grant": types.BoolValue(true),
		"event_webhooks_status": types.Int64Value(3), "approximate_user_authorization_count": types.Int64Value(1337),
		"verify_key": types.StringValue("public-key"), "icon_hash": types.StringNull(),
	} {
		if !data[name].Equal(want) {
			t.Errorf("%s = %v, want %v", name, data[name], want)
		}
	}
	if !data["install_params"].(types.Object).Attributes()["permissions"].Equal(types.StringValue("9007199254740993")) {
		t.Fatal("install permissions lost precision")
	}
	configs := data["integration_types_config"].(types.Map).Elements()
	if !configs["0"].(types.Object).Attributes()["oauth2_install_params"].IsNull() ||
		!configs["1"].(types.Object).Attributes()["oauth2_install_params"].(types.Object).Attributes()["permissions"].Equal(types.StringValue("0")) {
		t.Fatalf("invalid installation settings: %v", configs)
	}

	sparse := readDataSource(t, NewApplicationDataSource(), "{}", lookupResponse(t, "/applications/@me", `{"id":"7","name":"test","description":null}`), "")
	for _, name := range []string{"description", "bot_id", "team_id", "owner_id", "gateway_presence_limited", "install_params", "flags_new"} {
		if !sparse[name].IsNull() {
			t.Errorf("%s must be null, got %v", name, sparse[name])
		}
	}
	bot := readDataSource(t, NewApplicationBotDataSource(), "{}", lookupResponse(t, "/users/@me", `{"id":"55","username":"robot","avatar":"a","banner":"b","accent_color":123,"public_flags":4}`), "")
	if !bot["id"].Equal(types.StringValue("55")) || !bot["avatar_hash"].Equal(types.StringValue("a")) || !bot["banner_hash"].Equal(types.StringValue("b")) || !bot["accent_color"].Equal(types.Int64Value(123)) || !bot["global_name"].IsNull() {
		t.Fatalf("unexpected bot profile: %v", bot)
	}
}

func TestApplicationCommandLookups(t *testing.T) {
	const command = `{"id":"8","name":"launch","description":"Run","type":4,"handler":2,"version":"18446744073709551614","default_member_permissions":"9007199254740993","name_localizations":{"de":"start"},"description_localizations":{"de":"Starten"},"contexts":[0,1,2],"integration_types":[0,1],"nsfw":true}`
	const option = `[{"type":11,"name":"upload","description":"A file","file_types":["image",".pdf"]}]`
	const guildCommand = `{"id":"9","name":"attach","description":"Attach","type":1,"version":"23","options":` + option + `}`
	for _, tc := range []struct {
		source              datasource.DataSource
		config, route, body string
		list, guild         bool
	}{
		{NewApplicationCommandDataSource(), `{"application_id":"7","command_id":"8"}`, "/applications/7/commands/8", command, false, false},
		{NewApplicationCommandDataSource(), `{"application_id":"7","guild_id":"3","command_id":"9"}`, "/applications/7/guilds/3/commands/9", guildCommand, false, true},
		{NewApplicationCommandsDataSource(), `{"application_id":"7"}`, "/applications/7/commands?with_localizations=true", "[" + command + "]", true, false},
		{NewApplicationCommandsDataSource(), `{"application_id":"7","guild_id":"3"}`, "/applications/7/guilds/3/commands?with_localizations=true", "[" + guildCommand + "]", true, true},
	} {
		t.Run(tc.route, func(t *testing.T) {
			data := readDataSource(t, tc.source, tc.config, lookupResponse(t, tc.route, tc.body), "")
			if tc.list {
				data = data["commands"].(types.List).Elements()[0].(types.Object).Attributes()
				if data["id"].IsNull() {
					t.Fatal("missing command ID")
				}
			}
			if tc.guild {
				if !data["options_json"].Equal(types.StringValue(option)) || !data["handler"].IsNull() || !data["dm_permission"].IsNull() {
					t.Fatalf("unexpected guild command: %v", data)
				}
				return
			}
			if !data["handler"].Equal(types.Int64Value(2)) || !data["nsfw"].Equal(types.BoolValue(true)) || !data["version"].Equal(types.StringValue("18446744073709551614")) || !data["default_member_permissions"].Equal(types.StringValue("9007199254740993")) || len(data["contexts"].(types.Set).Elements()) != 3 || !data["name_localizations"].(types.Map).Elements()["de"].Equal(types.StringValue("start")) || !data["options_json"].Equal(types.StringValue("[]")) {
				t.Fatalf("unexpected global command: %v", data)
			}
		})
	}
}

func TestApplicationCommandPermissionsLookups(t *testing.T) {
	const record = `{"id":"8","application_id":"7","guild_id":"3","permissions":[{"id":"18446744073709551614","type":3,"permission":false}]}`
	for _, tc := range []struct{ config, route, body string }{
		{`{"application_id":"7","guild_id":"3","command_id":"8"}`, "/applications/7/guilds/3/commands/8/permissions", record},
		{`{"application_id":"7","guild_id":"3"}`, "/applications/7/guilds/3/commands/permissions", "[" + record + "]"},
	} {
		handler := lookupResponse(t, tc.route, tc.body)
		data := readDataSource(t, NewApplicationCommandPermissionsDataSource(), tc.config, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bot test" {
				t.Error("expected bot authentication")
			}
			handler(w, r)
		}, "")
		command := data["commands"].(types.List).Elements()[0].(types.Object).Attributes()
		permission := command["permissions"].(types.List).Elements()[0].(types.Object).Attributes()
		if !command["id"].Equal(types.StringValue("8")) || !permission["id"].Equal(types.StringValue("18446744073709551614")) || !permission["type"].Equal(types.Int64Value(3)) || !permission["permission"].Equal(types.BoolValue(false)) {
			t.Fatalf("unexpected overrides: %v", data)
		}
	}
	readDataSource(t, NewApplicationCommandPermissionsDataSource(), `{"application_id":"7","guild_id":"3"}`, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"code":50013,"message":"Missing Permissions"}`, http.StatusForbidden)
	}, "50013")
}

func TestApplicationEmojiLookups(t *testing.T) {
	const emoji = `{"id":"18","name":"logo","user":{"id":"37"},"roles":[],"require_colons":true,"managed":false,"available":true,"animated":true}`
	item := readDataSource(t, NewApplicationEmojiDataSource(), `{"application_id":"7","emoji_id":"18"}`, lookupResponse(t, "/applications/7/emojis/18", emoji), "")
	list := readDataSource(t, NewApplicationEmojisDataSource(), `{"application_id":"7"}`, lookupResponse(t, "/applications/7/emojis", `{"items":[`+emoji+`]}`), "")
	entry := list["emojis"].(types.List).Elements()[0].(types.Object).Attributes()
	for _, values := range []map[string]attr.Value{item, entry} {
		if !values["user_id"].Equal(types.StringValue("37")) || !values["require_colons"].Equal(types.BoolValue(true)) || !values["name"].Equal(types.StringValue("logo")) || !values["animated"].Equal(types.BoolValue(true)) {
			t.Fatalf("unexpected application emoji: %v", values)
		}
	}
	if !entry["id"].Equal(item["emoji_id"]) {
		t.Fatal("incorrect emoji id")
	}
}

func TestApplicationRoleConnectionMetadataLookup(t *testing.T) {
	data := readDataSource(t, NewApplicationRoleConnectionMetadataDataSource(), `{"application_id":"7"}`, lookupResponse(t, "/applications/7/role-connections/metadata", `[{"type":7,"key":"verified","name":"Verified","name_localizations":{"de":"Geprüft"},"description":"Has a verified account"}]`), "")
	record := data["records"].(types.List).Elements()[0].(types.Object).Attributes()
	if !data["id"].Equal(types.StringValue("7")) || !record["name_localizations"].(types.Map).Elements()["de"].Equal(types.StringValue("Geprüft")) || !record["description_localizations"].IsNull() {
		t.Fatalf("unexpected metadata: %v", data)
	}
}

func TestApplicationEmptyCollections(t *testing.T) {
	for _, tc := range []struct {
		source             datasource.DataSource
		route, body, field string
	}{
		{NewApplicationEmojisDataSource(), "/applications/7/emojis", `{"items":[]}`, "emojis"},
		{NewApplicationCommandsDataSource(), "/applications/7/commands?with_localizations=true", "null", "commands"},
		{NewApplicationRoleConnectionMetadataDataSource(), "/applications/7/role-connections/metadata", "null", "records"},
	} {
		data := readDataSource(t, tc.source, `{"application_id":"7"}`, lookupResponse(t, tc.route, tc.body), "")
		list := data[tc.field].(types.List)
		if !known(list) || len(list.Elements()) != 0 {
			t.Errorf("%s: expected empty list, got %v", tc.route, list)
		}
	}
}

func TestApplicationResourceValidation(t *testing.T) {
	const record = `{"key":"level","type":2,"name":"Level","description":"Minimum level"}`
	const command = `{"application_id":"7","name":"play","description":"Play"`
	const emoji = `{"application_id":"7","name":"logo"`
	const metadata = "application_role_connection_metadata"
	for _, tc := range []struct{ name, config, want string }{
		{"application", `{"tags":["a","b","c","d","e","f"]}`, "Too many application tags"},
		{"application", `{"event_webhooks_status":3}`, "must be one of"},
		{"application", `{"integration_types_config":{"0":{},"1":{"oauth2_install_params":{"scopes":["applications.commands"],"permissions":"0"}}}}`, ""},
		{"application", `{"integration_types_config":{"2":{}}}`, "Invalid installation context"},
		{"application", `{"install_params":{"scopes":["identify"],"permissions":"0"}}`, "Invalid installation scope"},
		{"application", `{"install_params":{"scopes":["bot"],"permissions":"-1"}}`, "Invalid installation permissions"},
		{"application", `{"event_webhooks_url":"bad"}`, "Invalid application URL"},
		{"application", `{"icon_data_uri":"not-an-image"}`, "Invalid application image"},
		{"application", `{"event_webhooks_types":[""]}`, "Invalid webhook event"},
		{"application_bot", `{"avatar_data_uri":"bad"}`, "Invalid application image"},
		{"application_bot", `{"username":"x"}`, "Invalid string length"},
		{"application_emoji", emoji + `,"roles":["1"]}`, ""},
		{"application_emoji", emoji + `,"roles":[],"image_data_uri":"data:image/png;base64,QQ=="}`, ""},
		{"application_emoji", emoji + `,"image_data_uri":"invalid"}`, "Invalid application image"},
		{metadata, `{"application_id":"7","records":[` + record + "," + record + "]}", "Duplicate metadata key"},
		{metadata, `{"application_id":"7","records":[` + strings.Replace(record, "level", "INVALID", 1) + "]}", "Invalid metadata key"},
		{metadata, `{"application_id":"7","records":[` + strings.Repeat(record+",", 5) + record + "]}", "Too many metadata records"},
		{metadata, `{"application_id":"7","records":[` + strings.Replace(record, `"type":2`, `"type":9`, 1) + "]}", "must be between"},
		{metadata, `{"application_id":"7","records":[]}`, ""},
		{"application_command", `{"application_id":"7","name":"Show details","type":3}`, ""},
		{"application_command", `{"application_id":"7","name":"Show Details","description":"Details"}`, "Invalid chat input command name"},
		{"application_command", `{"application_id":"7","name":"übersicht","description":"Details","name_localizations":{"th":"ข้อมูล","hi":"जानकारी"}}`, ""},
		{"application_command", command + `,"type":4,"handler":2}`, ""},
		{"application_command", command + `,"type":4,"handler":3}`, "must be one of"},
		{"application_command", command + `,"guild_id":"3","type":4}`, "Invalid command scope"},
		{"application_command", command + `,"handler":2}`, "Invalid command handler"},
		{"application_command", command + `,"contexts":[3]}`, "Invalid command context"},
		{"application_command", command + `,"integration_types":[]}`, "Empty command contexts"},
		{"application_command", command + `,"guild_id":""}`, ""},
		{"application_command", command + `,"guild_id":"0"}`, "Invalid Discord ID"},
		{"application_command", command + `,"guild_id":"bad"}`, "Invalid Discord ID"},
		{"application_command", command + `,"contexts":[0],"dm_permission":false}`, ""},
		{"application_command", command + `,"guild_id":"3","dm_permission":false}`, ""},
		{"application_command", command + `,"guild_id":"3","dm_permission":true}`, ""},
		{"application_command", command + `,"guild_id":"3","integration_types":[0]}`, ""},
		{"application_command", command + `,"type":2}`, "Invalid command description"},
		{"application_command", `{"application_id":"7","name":"go"}`, "Missing command description"},
		{"application_command", command + `,"options_json":"{}"}`, "Invalid command options"},
		{"application_command", command + `,"options_json":"null"}`, "Invalid command options"},
		{"application_command", command + `,"options_json":"[{}]"}`, "Invalid command options"},
	} {
		t.Run(fmt.Sprintf("%s/%s", tc.name, tc.want), func(t *testing.T) { assertResourceValidation(t, tc.name, tc.config, tc.want) })
	}
}

func TestApplicationIgnoredSettingsWarn(t *testing.T) {
	assertResourceValidation(t, "application_emoji", `{"application_id":"7","name":"logo","roles":["1"]}`, "", "Application emoji roles are ignored")
	assertResourceValidation(t, "application_command", `{"application_id":"7","guild_id":"3","name":"go","description":"Run","dm_permission":true}`, "", "Guild command DM setting is ignored")
	assertResourceValidation(t, "application_command", `{"application_id":"7","guild_id":"3","name":"go","description":"Run","contexts":[0],"integration_types":[0]}`, "", "contexts is only supported for global commands", "integration_types is only supported for global commands")
	assertResourceValidation(t, "application_command", `{"application_id":"7","guild_id":"","name":"go","description":"Run","dm_permission":false,"contexts":[0]}`, "", "Command contexts take precedence")
}

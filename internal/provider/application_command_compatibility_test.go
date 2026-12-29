package provider

import (
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestApplicationCommandPermissionsMissing(t *testing.T) {
	const one = `{"application_id":"7","guild_id":"3","command_id":"8"}`
	const all = `{"application_id":"7","guild_id":"3"}`
	for _, tc := range []struct {
		config       string
		status, code int
		wantError    string
	}{
		{one, 404, 10066, ""},
		{one, 404, 10063, "10063"},
		{one, 404, 10004, "10004"},
		{one, 404, 0, "404"},
		{one, 403, 10066, "403"},
		{all, 404, 10066, "10066"},
	} {
		t.Run(fmt.Sprintf("%d_%d", tc.status, tc.code), func(t *testing.T) {
			data := readDataSource(t, NewApplicationCommandPermissionsDataSource(), tc.config, func(w http.ResponseWriter, r *http.Request) {
				route := "/applications/7/guilds/3/commands"
				if tc.config == one {
					route += "/8"
				}
				if r.Method != "GET" || r.URL.Path != route+"/permissions" {
					t.Errorf("wrong request %s %s", r.Method, r.URL)
				}
				writeJSON(w, tc.status, map[string]any{"code": tc.code, "message": "test error"})
			}, tc.wantError)
			if tc.wantError == "" {
				if list := data["commands"].(types.List); !known(list) || len(list.Elements()) != 0 {
					t.Fatalf("expected an empty permissions list, got %v", list)
				}
			}
		})
	}
}

func TestApplicationCommandLegacyGuildLookups(t *testing.T) {
	server, err := testAccProtoV6ProviderFactories()["discord"]()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind, config string
		valid        bool
	}{
		{"application_command", `{"application_id":"7","command_id":"8","guild_id":""}`, true},
		{"application_commands", `{"application_id":"7","guild_id":""}`, true},
		{"application_command", `{"application_id":"7","command_id":"8","guild_id":"0"}`, false},
		{"application_commands", `{"application_id":"7","guild_id":"not-a-guild"}`, false},
		{"application_command_permissions", `{"application_id":"7","command_id":"8","guild_id":""}`, false},
	} {
		resp, err := server.ValidateDataResourceConfig(t.Context(), &tfprotov6.ValidateDataResourceConfigRequest{TypeName: "discord_" + tc.kind, Config: &tfprotov6.DynamicValue{JSON: []byte(tc.config)}})
		if err != nil {
			t.Fatal(err)
		}
		var msgs []string
		for _, d := range resp.Diagnostics {
			if d.Severity == tfprotov6.DiagnosticSeverityError {
				msgs = append(msgs, d.Summary)
			}
		}
		if tc.valid && len(msgs) != 0 || !tc.valid && !strings.Contains(strings.Join(msgs, " "), "Invalid Discord ID") {
			t.Errorf("%s %s: %v", tc.kind, tc.config, msgs)
		}
	}
	const result = `{"id":"8","name":"ping","type":1,"description":"Ping","dm_permission":false}`
	single := readDataSource(t, NewApplicationCommandDataSource(), `{"application_id":"7","command_id":"8","guild_id":""}`, lookupResponse(t, "/applications/7/commands/8", result), "")
	list := readDataSource(t, NewApplicationCommandsDataSource(), `{"application_id":"7","guild_id":""}`, lookupResponse(t, "/applications/7/commands?with_localizations=true", "["+result+"]"), "")
	if !single["dm_permission"].Equal(types.BoolValue(false)) || len(list["commands"].(types.List).Elements()) != 1 {
		t.Fatalf("global lookups: %v %v", single, list)
	}
}

// Exercise a legacy state directly. Both a populated contexts response and a
// legacy empty guild ID must still allow changes to dm_permission to surface.
func TestApplicationCommandLegacyRead(t *testing.T) {
	r := NewApplicationCommandResource()
	mockResource(t, r, lookupResponse(t, "/applications/7/commands/8", `{"id":"8","name":"ping","description":"Ping","type":1,"version":"22","dm_permission":false,"contexts":[0],"name_localizations":{"de":"ruf"},"description_localizations":{"de":"Ruf"}}`))
	for _, tc := range []struct {
		prior   string
		managed bool
	}{
		{`{"application_id":"7","id":"8","guild_id":"","name":"ping","description":"Ping","type":1,"dm_permission":true,"contexts":[0,1]}`, false},
		{`{"application_id":"7","id":"8","guild_id":"","name":"ping","description":"Ping","type":1,"dm_permission":true,"name_localizations":{"de":"alt"}}`, true},
		{`{"application_id":"7","id":"8"}`, false}, // imported
	} {
		prior := resourceState(t, r, tc.prior)
		read := fwresource.ReadResponse{State: prior}
		r.Read(t.Context(), fwresource.ReadRequest{State: prior}, &read)
		if read.Diagnostics.HasError() {
			t.Fatal(read.Diagnostics)
		}
		var got applicationCommandResourceModel
		if d := read.State.Get(t.Context(), &got); d.HasError() {
			t.Fatal(d)
		}
		if !got.DMPermission.Equal(types.BoolValue(false)) || len(got.Contexts.Elements()) != 1 || !got.DescriptionLocalizations.IsNull() {
			t.Fatalf("incorrect refresh: %+v", got)
		}
		if tc.managed {
			if got.NameLocalizations.IsNull() || !got.NameLocalizations.Elements()["de"].Equal(types.StringValue("ruf")) {
				t.Fatalf("managed translations not refreshed: %v", got.NameLocalizations)
			}
		} else if !got.NameLocalizations.IsNull() {
			t.Fatalf("adopted external translations: %v", got.NameLocalizations)
		}
	}
}

func TestAccApplicationCommandLegacyScope(t *testing.T) {
	const name = "discord_application_command.test"
	const global = "/applications/7/commands"
	const guild = "/applications/7/guilds/3/commands"
	var command map[string]any
	var endpoint string
	var writes []string
	server := mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.Method != "GET" {
			writes = append(writes, r.Method+" "+p)
		}
		if r.Method == "POST" {
			command = decodeObject(r)
			switch p {
			case global:
				command["id"] = "8"
				if command["dm_permission"] != true {
					t.Errorf("legacy DM not sent: %v", command)
				}
				command["contexts"] = []int{0, 1}
				command["integration_types"] = []int{0}
			case guild:
				command["id"] = "9"
				for _, field := range []string{"dm_permission", "contexts", "integration_types"} {
					if _, present := command[field]; present {
						t.Errorf("guild request contained %s: %v", field, command)
					}
				}
			default:
				t.Errorf("unexpected POST %s", p)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			endpoint = p + "/" + command["id"].(string)
			command["version"] = "1"
			writeJSON(w, http.StatusCreated, command)
			return
		}
		if command == nil || p != endpoint {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.Method {
		case "GET":
			writeJSON(w, http.StatusOK, command)
		case "DELETE":
			command = nil
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected write %s %s", r.Method, p)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	config := func(scope string) string {
		return fmt.Sprintf(`
resource "discord_application_command" "test" {
 application_id = "7"
 name = "ping"
 description = "Ping"
 dm_permission = true
 %s
}
`, scope)
	}
	empty := config(`guild_id = ""`)
	unset := config("guild_id = null")
	scoped := config(`guild_id = "3"
 contexts = [0]
 integration_types = [0]`)
	changedIgnored := config(`guild_id = "3"
 contexts = [1,2]
 integration_types = [1]`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: empty, Check: resource.TestCheckResourceAttr(name, "id", "8")},
			{Config: unset, Check: resource.TestCheckResourceAttr(name, "id", "8")},
			{Config: empty, Check: resource.TestCheckResourceAttr(name, "id", "8")},
			{Config: empty, PlanOnly: true},
			{Config: scoped, Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(name, "id", "9"), resource.TestCheckResourceAttr(name, "contexts.#", "1"), resource.TestCheckResourceAttr(name, "integration_types.#", "1"))},
			{Config: changedIgnored, Check: resource.TestCheckResourceAttr(name, "contexts.#", "2")},
			{Config: changedIgnored, PlanOnly: true},
		},
	})
	server.Close()
	if want := []string{"POST " + global, "DELETE " + global + "/8", "POST " + guild, "DELETE " + guild + "/9"}; !reflect.DeepEqual(writes, want) {
		t.Fatalf("scope migration writes: got %v, want %v", writes, want)
	}
}

func TestAccApplicationCommandLegacyDMOverride(t *testing.T) {
	const rn = "discord_application_command.test"
	var command map[string]any
	writes := 0
	server := mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /applications/7/commands":
			command = decodeObject(r)
			if _, ok := command["dm_permission"]; ok || !reflect.DeepEqual(command["contexts"], []any{float64(0), float64(1)}) {
				t.Errorf("expected contexts only: %v", command)
			}
			command["id"] = "8"
			command["version"] = "1"
			command["dm_permission"] = true
		case "GET /applications/7/commands/8":
			if command == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
		case "PATCH /applications/7/commands/8":
			writes++
			body := decodeObject(r)
			if !reflect.DeepEqual(body, map[string]any{"dm_permission": false}) {
				t.Errorf("wrong patch: %v", body)
			}
			command["version"] = "2"
			command["dm_permission"] = false
			command["contexts"] = []int{0}
		case "DELETE /applications/7/commands/8":
			command = nil
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, command)
	})
	config := func(settings string) string {
		return fmt.Sprintf(`
resource "discord_application_command" "test" {
 application_id = "7"
 guild_id = ""
 name = "ping"
 description = "Ping"
 %s
}
`, settings)
	}
	both := config("dm_permission = false\n contexts = [0,1]")
	modern := config("contexts = [0,1]")
	legacy := config("dm_permission = false")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: both, Check: resource.TestCheckResourceAttr(rn, "dm_permission", "false")},
			{Config: both, PlanOnly: true},
			{Config: modern, Check: resource.TestCheckResourceAttr(rn, "dm_permission", "true")},
			{Config: modern, PlanOnly: true},
			{Config: both, Check: resource.TestCheckResourceAttr(rn, "dm_permission", "false")},
			{Config: legacy, Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "id", "8"), resource.TestCheckResourceAttr(rn, "dm_permission", "false"), resource.TestCheckResourceAttr(rn, "contexts.#", "1"))},
			{Config: legacy, PlanOnly: true},
		},
	})
	server.Close()
	if writes != 1 {
		t.Errorf("expected one legacy PATCH, got %d", writes)
	}
}

func TestAccApplicationCommandLocalizationOwnership(t *testing.T) {
	const rn = "discord_application_command.test"
	var mu sync.Mutex
	var command map[string]any
	var patches []map[string]any
	server := mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST /applications/7/commands":
			command = decodeObject(r)
			command["id"] = "8"
			command["version"] = "1"
		case "GET /applications/7/commands/8":
			if command == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
		case "PATCH /applications/7/commands/8":
			body := decodeObject(r)
			patches = append(patches, body)
			maps.Copy(command, body)
		case "DELETE /applications/7/commands/8":
			if !reflect.DeepEqual(command["description_localizations"], map[string]string{"de": "Extern"}) || command["name_localizations"] != nil {
				t.Errorf("incorrect remaining translations: %v", command)
			}
			command = nil
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, command)
	})
	external := func() {
		mu.Lock()
		defer mu.Unlock()
		command["description_localizations"] = map[string]string{"de": "Extern"}
		command["name_localizations"] = map[string]string{"de": "extern"}
	}
	config := func(description, extra string) string {
		return fmt.Sprintf(`
resource "discord_application_command" "test" {
 application_id = "7"
 name = "ping"
 description = %q
 %s
}
`, description, extra)
	}
	first := config("Ping", "")
	second := config("Updated", "")
	managed := config("Updated", `name_localizations = {de="ruf"}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: first},
			{PreConfig: external, Config: first, PlanOnly: true},
			{Config: second},
			{Config: managed, Check: resource.TestCheckResourceAttr(rn, "name_localizations.de", "ruf")},
			{PreConfig: external, Config: managed, Check: resource.TestCheckResourceAttr(rn, "name_localizations.de", "ruf")},
			{Config: second, Check: resource.TestCheckNoResourceAttr(rn, "name_localizations")},
			{Config: second, PlanOnly: true},
		},
	})
	server.Close()
	set := map[string]any{"name_localizations": map[string]any{"de": "ruf"}}
	want := []map[string]any{{"description": "Updated"}, set, set, {"name_localizations": nil}}
	if !reflect.DeepEqual(patches, want) {
		t.Fatalf("wrong localization patches: got %v, want %v", patches, want)
	}
}

package provider

import (
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Exercise an implementation that both replaces the map and returns defaults
// for a newly enabled context. Neither behavior is guaranteed by the API.
func TestAccApplicationIntegrationDefaults(t *testing.T) {
	const name = "discord_application.test"
	defaults := map[string]any{"oauth2_install_params": map[string]any{"permissions": "0", "scopes": []any{"applications.commands"}}}
	app := map[string]any{"id": "7", "name": "Example", "description": "Example", "flags": 64, "flags_new": "4294967360"}
	app["install_params"] = map[string]any{"scopes": []string{"bot"}, "permissions": "2048"}
	writes := 0
	server := mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /applications/@me":
		case "PATCH /applications/@me":
			writes++
			body := decodeObject(r)
			contexts, _ := body["integration_types_config"].(map[string]any)
			switch writes {
			case 1:
				if len(contexts) != 2 || !reflect.DeepEqual(contexts["1"], map[string]any{}) {
					t.Errorf("expected empty user settings: %v", body)
				}
				if contexts != nil {
					contexts["1"] = defaults
				}
			case 2:
				if !reflect.DeepEqual(body, map[string]any{"description": "Edited"}) {
					t.Errorf("computed install defaults triggered a PATCH: %v", body)
				}
			case 3:
				guild := map[string]any{"oauth2_install_params": map[string]any{"permissions": "9007199254740993", "scopes": []any{"bot"}}}
				if len(body) != 1 || !reflect.DeepEqual(contexts, map[string]any{"0": guild, "1": defaults}) {
					t.Errorf("wrong context change or dropped OAuth2 defaults: %v", body)
				}
			case 4:
				if len(body) != 1 || len(contexts) != 1 || contexts["0"] == nil {
					t.Errorf("expected complete guild-only map: %v", body)
				}
			case 5:
				if !reflect.DeepEqual(body, map[string]any{"description": "Final"}) {
					t.Errorf("unmanaged map should be untouched: %v", body)
				}
			default:
				t.Errorf("unexpected PATCH %v", body)
			}
			maps.Copy(app, body)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, app)
	})
	config := func(description, permissions string, userInstall bool) string {
		settings := ""
		if permissions != "" {
			user := ""
			if userInstall {
				user = `"1" = {}`
			}
			settings = fmt.Sprintf(`
  integration_types_config = {
    "0" = { oauth2_install_params = {scopes = ["bot"], permissions = %q} }
    %s
  }`, permissions, user)
		}
		return fmt.Sprintf(`
resource "discord_application" "test" {
 description = %q
 %s
}
`, description, settings)
	}
	first := config("Example", "0", true)
	second := config("Edited", "0", true)
	third := config("Edited", "9007199254740993", true)
	fourth := config("Edited", "9007199254740993", false)
	fifth := config("Final", "", false)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: first, Check: resource.TestCheckResourceAttr(name, "integration_types_config.1.oauth2_install_params.permissions", "0")},
			{Config: first, PlanOnly: true},
			{Config: second, Check: resource.TestCheckResourceAttr(name, "description", "Edited")},
			{Config: third, Check: resource.TestCheckResourceAttr(name, "integration_types_config.0.oauth2_install_params.permissions", "9007199254740993")},
			{Config: third, PlanOnly: true},
			{Config: fourth, Check: resource.TestCheckResourceAttr(name, "integration_types_config.%", "1")},
			{Config: fifth, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(name, "integration_types_config.0.oauth2_install_params.permissions", "9007199254740993"),
				resource.TestCheckResourceAttr(name, "install_params.permissions", "2048"),
			)},
			{Config: fifth, PlanOnly: true},
		},
	})
	server.Close()
	if writes != 5 {
		t.Fatalf("expected 5 profile writes, got %d", writes)
	}
}

func TestApplicationInstallContextOmission(t *testing.T) {
	r := NewApplicationResource()
	mockResource(t, r, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/applications/@me" {
			t.Errorf("wrong path %s", req.URL)
		}
		switch req.Method {
		case "GET":
			_, _ = fmt.Fprint(w, `{"id":"7","name":"Test","integration_types_config":{"0":{},"1":{}}}`)
		case "PATCH":
			if !reflect.DeepEqual(decodeObject(req), map[string]any{"integration_types_config": map[string]any{"0": map[string]any{}}}) {
				t.Error("wrong complete context request")
			}
			_, _ = fmt.Fprint(w, `{"id":"7","name":"Test","integration_types_config":{"0":{}}}`)
		default:
			t.Errorf("wrong method %s", req.Method)
		}
	})
	config := resourceState(t, r, `{"integration_types_config":{"0":{}}}`)
	resp := fwresource.CreateResponse{State: config}
	r.Create(t.Context(), fwresource.CreateRequest{Config: tfsdk.Config(config)}, &resp)
	if resp.Diagnostics.HasError() || len(resp.Diagnostics.Warnings()) != 1 || resp.Diagnostics.Warnings()[0].Summary() != "Installation context omitted" {
		t.Fatalf("missing warning for omitted user installations: %v", resp.Diagnostics)
	}
}

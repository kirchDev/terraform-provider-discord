package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestGuildTemplateLookups(t *testing.T) {
	const object = `{"code":"abc","name":"Server","creator_id":"4","creator":{"username":"owner"},"source_guild_id":"3","is_dirty":true,"serialized_source_guild":{"channels":[{"id":2,"template":"layout","theme_color":42,"default_tag_setting":"match_some"}]}}`
	single := readDataSource(t, NewGuildTemplateDataSource(), `{"code":"abc"}`, lookupResponse(t, "/guilds/templates/abc", object), "")
	list := readDataSource(t, NewGuildTemplatesDataSource(), `{"server_id":"3"}`, lookupResponse(t, "/guilds/3/templates", "["+object+"]"), "")
	row := lookupRow(t, list, "templates", 0)
	for key, v := range row {
		if !single[key].Equal(v) {
			t.Errorf("different %s: %v vs %v", key, single[key], v)
		}
	}
	if !single["is_dirty"].Equal(types.BoolValue(true)) || !single["serialized_source_guild_json"].Equal(types.StringValue(`{"channels":[{"id":2,"template":"layout","theme_color":42,"default_tag_setting":"match_some"}]}`)) {
		t.Fatal(single)
	}
	assertResourceValidation(t, "guild_template", `{"server_id":"3","name":"ok","description":"`+strings.Repeat("x", 121)+`"}`, "Template description too long")
	assertReadStatus(t, NewGuildTemplateResource, `{"server_id":"3","code":"abc"}`, "/guilds/templates/abc")
}

func TestAccGuildTemplateSync(t *testing.T) {
	var tmpl map[string]any
	patches, syncs := 0, 0
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "POST /guilds/3/templates":
			tmpl = decodeObject(q)
			if len(tmpl) != 2 {
				t.Error("unexpected template POST")
			}
			tmpl["code"] = "abc"
			tmpl["source_guild_id"] = "3"
			tmpl["creator_id"] = "4"
			tmpl["is_dirty"] = false
			writeJSON(w, 200, tmpl)
		case "GET /guilds/templates/abc":
			if tmpl == nil {
				w.WriteHeader(404)
				return
			}
			writeJSON(w, 200, tmpl)
		case "PATCH /guilds/3/templates/abc":
			patches++
			body := decodeObject(q)
			if v, ok := body["description"]; !ok || v != nil || len(body) != 1 {
				t.Errorf("unexpected template PATCH: %v", body)
			}
			tmpl["description"] = nil
			writeJSON(w, 200, tmpl)
		case "PUT /guilds/3/templates/abc":
			if q.ContentLength > 0 {
				t.Error("sync must not include a payload")
			}
			syncs++
			tmpl["updated_at"] = "2026-02-01T00:00:00Z"
			writeJSON(w, 200, tmpl)
		case "DELETE /guilds/3/templates/abc":
			tmpl = nil
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	config := func(description, revision string) string {
		return fmt.Sprintf(`
resource "discord_guild_template" "main" {
 server_id = "3"
 name = "Server"
 description = %q
 %s
}
`, description, revision)
	}
	const rn = "discord_guild_template.main"
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: config("first", ""), Check: resource.TestCheckResourceAttr(rn, "creator_id", "4")},
		{ResourceName: rn, ImportState: true, ImportStateId: "3/abc", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "code"},
		{Config: config("", "")},
		{Config: config("", `sync_revision = "A"`), Check: resource.TestCheckResourceAttr(rn, "updated_at", "2026-02-01T00:00:00Z")},
		{Config: config("", `sync_revision = "A"`), PlanOnly: true},
		{Config: config("", "")},
	}})
	if patches != 1 || syncs != 1 {
		t.Fatalf("expected one metadata update and one sync, got %d and %d", patches, syncs)
	}
}

package provider

import (
	"fmt"
	"net/http"
	"sync"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestApplicationFilterAndParticipantsReadOnly(t *testing.T) {
	for _, config := range []string{
		`{"explicit_content_filter":0}`, `{"max_participants":-1}`, `{"eligible_oauth2_scopes":["bot"]}`,
	} {
		assertResourceValidation(t, "application", config, "read-only")
	}
}

func TestApplicationFilterAndParticipantsRead(t *testing.T) {
	for _, tc := range []struct {
		reply         string
		filter, limit types.Int64
		scopes        types.Set
	}{
		{`{"id":"7"}`, types.Int64Null(), types.Int64Null(), types.SetNull(types.StringType)},
		{`{"id":"7","explicit_content_filter":null,"max_participants":null,"eligible_oauth2_scopes":[]}`, types.Int64Null(), types.Int64Null(), stringSetValue(nil)},
		{`{"id":"7","explicit_content_filter":0,"max_participants":0,"eligible_oauth2_scopes":["bot","applications.commands","bot"]}`, types.Int64Value(0), types.Int64Value(0), stringSetValue([]string{"applications.commands", "bot"})},
		{`{"id":"7","explicit_content_filter":1,"max_participants":-1,"eligible_oauth2_scopes":null}`, types.Int64Value(1), types.Int64Value(-1), types.SetNull(types.StringType)},
		{`{"id":"7","explicit_content_filter":5,"max_participants":500,"eligible_oauth2_scopes":["future.scope"]}`, types.Int64Value(5), types.Int64Value(500), stringSetValue([]string{"future.scope"})},
	} {
		get := lookupResponse(t, "/applications/@me", tc.reply)
		data := readDataSource(t, NewApplicationDataSource(), "{}", get, "")
		if !data["explicit_content_filter"].Equal(tc.filter) || !data["max_participants"].Equal(tc.limit) || !data["eligible_oauth2_scopes"].Equal(tc.scopes) {
			t.Errorf("unexpected application data for %s", tc.reply)
		}
		r := NewApplicationResource()
		mockResource(t, r, get)
		prior := resourceState(t, r, `{"id":"7","explicit_content_filter":1,"max_participants":9,"eligible_oauth2_scopes":["identify"]}`)
		read := fwresource.ReadResponse{State: prior}
		r.Read(t.Context(), fwresource.ReadRequest{State: prior}, &read)
		if read.Diagnostics.HasError() {
			t.Fatal(read.Diagnostics)
		}
		var m applicationResourceModel
		if d := read.State.Get(t.Context(), &m); d.HasError() {
			t.Fatal(d)
		}
		if !m.ExplicitContentFilter.Equal(tc.filter) || !m.MaxParticipants.Equal(tc.limit) || !m.EligibleOAuth2Scopes.Equal(tc.scopes) {
			t.Errorf("stale application settings after %s", tc.reply)
		}
	}
}

func TestAccApplicationFilterAndParticipants(t *testing.T) {
	const rn = "discord_application.test"
	const lookup = "data.discord_application.current"
	var mu sync.Mutex
	app := map[string]any{"id": "7", "name": "Board game", "explicit_content_filter": 0, "max_participants": -1, "eligible_oauth2_scopes": []string{"applications.commands", "bot"}}
	writes := 0
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch q.Method + " " + q.URL.RequestURI() {
		case "GET /applications/@me":
		case "PATCH /applications/@me":
			writes++
			body := decodeObject(q)
			if writes != 1 || len(body) != 1 || body["description"] != "New description" {
				t.Errorf("unexpected application PATCH %v", body)
			}
			app["description"] = body["description"]
		default:
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(400)
			return
		}
		writeJSON(w, 200, app)
	})
	config := func(settings string) string {
		return fmt.Sprintf(`
resource "discord_application" "test" {
  %s
}
data "discord_application" "current" {
  depends_on = [discord_application.test]
}
`, settings)
	}
	check := func(filter, limit, scopes string, expected int) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(rn, "explicit_content_filter", filter),
			resource.TestCheckResourceAttr(rn, "max_participants", limit),
			resource.TestCheckResourceAttr(rn, "eligible_oauth2_scopes.#", scopes),
			resource.TestCheckResourceAttr(lookup, "explicit_content_filter", filter),
			resource.TestCheckResourceAttr(lookup, "max_participants", limit),
			resource.TestCheckResourceAttr(lookup, "eligible_oauth2_scopes.#", scopes),
			func(*terraform.State) error {
				mu.Lock()
				defer mu.Unlock()
				if writes != expected {
					return fmt.Errorf("expected %d PATCHes, got %d", expected, writes)
				}
				return nil
			},
		)
	}
	start := config("")
	changed := config(`description = "New description"`)
	drift := func() {
		mu.Lock()
		defer mu.Unlock()
		app["explicit_content_filter"] = 1
		app["max_participants"] = 0
		app["eligible_oauth2_scopes"] = []string{}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: start, Check: resource.ComposeAggregateTestCheckFunc(check("0", "-1", "2", 0), resource.TestCheckTypeSetElemAttr(lookup, "eligible_oauth2_scopes.*", "bot"))},
			{Config: start, PlanOnly: true},
			{ResourceName: rn, ImportState: true, ImportStateId: "7", ImportStateVerify: true},
			{Config: start, PreConfig: drift, PlanOnly: true},
			{Config: changed, Check: check("1", "0", "0", 1)},
			{Config: changed, PlanOnly: true},
		},
	})
}

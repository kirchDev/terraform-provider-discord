package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tftest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const (
	grantResource = "discord_test_entitlement"
	grantConfig   = `{"application_id":"30","sku_id":"7","owner_id":"2","owner_type":2}`
	grantState    = `{"id":"52","application_id":"30","sku_id":"7","owner_id":"2","owner_type":2,"type":8}`
	grantResponse = `{"id":"52","application_id":"30","sku_id":"7","user_id":"2","type":8,"deleted":false}`
	grantSKU      = `[{"id":"7","application_id":"30","type":5,"flags":260}]`
	grantRoute    = "/applications/30/entitlements/52"
)

func grantApply(t *testing.T, server tfprotov6.ProviderServer, prior, plan string, private []byte, want string) *tfprotov6.ApplyResourceChangeResponse {
	t.Helper()
	resp, err := server.ApplyResourceChange(t.Context(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: grantResource, PriorState: protocolValue(prior), Config: protocolValue(plan), PlannedState: protocolValue(plan), PlannedPrivate: private,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertProtocolErrors(t, resp.Diagnostics, want)
	return resp
}

func grantModel(t *testing.T, state *tfprotov6.DynamicValue) testEntitlementModel {
	t.Helper()
	if state == nil {
		t.Fatal("missing response state")
	}
	current := resourceState(t, NewTestEntitlementResource(), grantState)
	raw, err := state.Unmarshal(current.Schema.Type().TerraformType(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	if raw.IsNull() {
		return testEntitlementModel{}
	}
	current.Raw = raw
	var model testEntitlementModel
	if d := current.Get(t.Context(), &model); d.HasError() {
		t.Fatal(d)
	}
	return model
}

func TestSubscriptionTestGrantCreate(t *testing.T) {
	for _, tc := range []struct {
		name, app, sku  string
		status          int
		post, get, want string
		saveID          bool
	}{
		{"normal", "", "", 200, grantResponse, grantResponse, "", true},
		{"partial", "", "", 201, `{"id":"52"}`, grantResponse, "", true},
		{"null fields", "", "", 200, `{"id":"52","type":8,"subscription_id":null,"starts_at":null,"ends_at":null}`, grantResponse, "", true},
		{"wrong application", "31", "", 0, "", "", "Cannot verify test application", false},
		{"unknown SKU", "", "[]", 0, "", "", "does not belong", false},
		{"SKU of different application", "", strings.Replace(grantSKU, "30", "31", 1), 0, "", "", "unexpected SKU identity", false},
		{"one time", "", `[{"id":"7","application_id":"30","type":2,"flags":256}]`, 0, "", "", "type 5", false},
		{"group", "", strings.Replace(grantSKU, "5", "6", 1), 0, "", "", "type 5", false},
		{"guild SKU", "", strings.Replace(grantSKU, "260", "128", 1), 0, "", "", "owner type", false},
		{"duplicate", "", "", 400, `{"code":40074}`, "", "cannot be adopted", false},
		{"ambiguous failure", "", "", 503, `{}`, "", "Verify whether Discord granted", false},
		{"missing ID", "", "", 200, `{}`, "", "Missing test entitlement ID", false},
		{"invalid target", "", "", 200, strings.Replace(grantResponse, `"7"`, `"8"`, 1), "", "Unexpected test grant response", true},
		{"purchase", "", "", 200, `{"id":"52","type":4}`, "", "refusing to manage a purchase", true},
		{"expired grant", "", "", 200, grantResponse, strings.Replace(grantResponse, "false", "true", 1), "Deleted test entitlement", true},
		{"verification denied", "", "", 200, grantResponse, "403", "Cannot confirm", true},
		{"missing after POST", "", "", 200, grantResponse, "404", "still unconfirmed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts, gets atomic.Int32
			server := providerProtocol(t, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.RequestURI() {
				case "GET /applications/@me":
					id := tc.app
					if id == "" {
						id = "30"
					}
					fmt.Fprintf(w, `{"id":%q}`, id)
				case "GET /applications/30/skus":
					if tc.app != "" {
						t.Error("wrong application accessed")
					}
					if tc.sku != "" {
						fmt.Fprint(w, tc.sku)
					} else {
						fmt.Fprint(w, grantSKU)
					}
				case "POST /applications/30/entitlements":
					if posts.Add(1) != 1 || tc.status == 0 {
						t.Error("unexpected grant")
						w.WriteHeader(400)
						return
					}
					var body map[string]any
					if err := json.NewDecoder(q.Body).Decode(&body); err != nil || len(body) != 3 || body["owner_type"] != float64(2) || body["sku_id"] != "7" || body["owner_id"] != "2" {
						t.Errorf("grant body %v", body)
					}
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.post)
				case "GET " + grantRoute:
					gets.Add(1)
					switch tc.get {
					case "":
						t.Error("unexpected GET")
						w.WriteHeader(400)
					case "403":
						w.WriteHeader(403)
					case "404":
						http.Error(w, `{"code":10029}`, 404)
					default:
						fmt.Fprint(w, tc.get)
					}
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			result := grantApply(t, server, "null", grantConfig, nil, tc.want)
			if tc.saveID && !grantModel(t, result.NewState).ID.Equal(types.StringValue("52")) {
				t.Error("POST ID was lost")
			}
			if tc.want == "" && (!grantModel(t, result.NewState).Type.Equal(types.Int64Value(8)) || len(result.Private) == 0) {
				t.Error("type or private grant identity missing")
			}
			if tc.status != 0 && posts.Load() != 1 || tc.status == 0 && posts.Load() != 0 || tc.get == "404" && gets.Load() != 3 {
				t.Errorf("%d POSTs and %d GETs", posts.Load(), gets.Load())
			}
		})
	}
}

func TestSubscriptionTestGrantOrigin(t *testing.T) {
	if _, ok := NewTestEntitlementResource().(resource.ResourceWithImportState); ok {
		t.Error("test grants must not allow import")
	}
	assertResourceValidation(t, "test_entitlement", grantConfig, "")
	assertResourceValidation(t, "test_entitlement", strings.Replace(grantConfig, "type\":2", "type\":3", 1), "Invalid")
	server := providerProtocol(t, func(w http.ResponseWriter, q *http.Request) {
		t.Errorf("unverified request %s %s", q.Method, q.URL)
		w.WriteHeader(400)
	})
	for _, state := range []string{grantState, strings.Replace(grantState, `"52"`, `"99"`, 1)} {
		grantApply(t, server, state, "null", nil, "Unverified test entitlement")
	}
	for _, field := range []string{`"application_id":"30"`, `"sku_id":"7"`, `"owner_id":"2"`, `"owner_type":2`} {
		changed := strings.Replace(grantConfig, field, strings.NewReplacer(`:"30"`, `:"31"`, `:"7"`, `:"8"`, `:"2"`, `:"3"`, ":2", ":1").Replace(field), 1)
		plan, err := server.PlanResourceChange(t.Context(), &tfprotov6.PlanResourceChangeRequest{TypeName: grantResource, PriorState: protocolValue(grantState), ProposedNewState: protocolValue(changed), Config: protocolValue(changed)})
		if err != nil {
			t.Fatal(err)
		}
		assertProtocolErrors(t, plan.Diagnostics, "")
		if len(plan.RequiresReplace) != 1 {
			t.Errorf("change to %s must replace: %v", field, plan.RequiresReplace)
		}
	}
}

func TestAccTestEntitlement(t *testing.T) {
	var posts, deletes atomic.Int32
	var active, delayed bool
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		const guild = `{"id":"52","application_id":"30","sku_id":"7","guild_id":"2","user_id":"30","type":99,"deleted":false,"starts_at":null,"ends_at":null,"promotion_id":"extra"}`
		switch q.Method + " " + q.URL.RequestURI() {
		case "GET /applications/@me":
			fmt.Fprint(w, `{"id":"30"}`)
		case "GET /applications/30/skus":
			fmt.Fprint(w, `[{"id":"7","application_id":"30","flags":128,"type":5}]`)
		case "POST /applications/30/entitlements":
			var body map[string]any
			if err := json.NewDecoder(q.Body).Decode(&body); err != nil || len(body) != 3 || body["owner_type"] != float64(1) || body["sku_id"] != "7" || body["owner_id"] != "2" {
				t.Errorf("guild grant body %v", body)
			}
			if posts.Add(1) != 1 || active {
				t.Error("grant repeated")
			}
			active, delayed = true, true
			fmt.Fprint(w, `{"id":"52"}`)
		case "GET " + grantRoute:
			if delayed || !active {
				delayed = false
				http.Error(w, `{"code":10029}`, 404)
				return
			}
			fmt.Fprint(w, guild)
		case "DELETE " + grantRoute:
			if deletes.Add(1) != 1 || !active {
				t.Error("unexpected DELETE")
			}
			active = false
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	const cfg = `
resource "discord_test_entitlement" "example" {
 application_id = "30"
 sku_id = "7"
 owner_type = 1
 owner_id = "2"
}`
	tftest.Test(t, tftest.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []tftest.TestStep{
		{Config: cfg, Check: tftest.ComposeTestCheckFunc(tftest.TestCheckResourceAttr(grantResource+".example", "id", "52"), tftest.TestCheckResourceAttr(grantResource+".example", "type", "99"))},
		{Config: cfg, PlanOnly: true},
	}})
	if posts.Load() != 1 || deletes.Load() != 1 {
		t.Errorf("%d grants, %d deletions", posts.Load(), deletes.Load())
	}
}

func TestSubscriptionTestGrantReadAndDelete(t *testing.T) {
	extra := func(v string) string { return strings.TrimSuffix(grantResponse, "}") + "," + v + "}" }
	for _, tc := range []struct {
		name        string
		getCode     int
		get         string
		readError   string
		missing     bool
		deleteCode  int
		deleteError string
		deletes     int32
	}{
		{"identity checked", 200, grantResponse, "", false, 204, "", 1},
		{"other app", 200, strings.Replace(grantResponse, `"30"`, `"31"`, 1), "does not match", false, 0, "does not match", 0},
		{"other id", 200, strings.Replace(grantResponse, `"52"`, `"53"`, 1), "does not match", false, 0, "does not match", 0},
		{"other sku", 200, strings.Replace(grantResponse, `"7"`, `"5"`, 1), "does not match", false, 0, "does not match", 0},
		{"other user", 200, strings.Replace(grantResponse, `"2"`, `"3"`, 1), "owner does not match", false, 0, "owner does not match", 0},
		{"other bot", 200, grantResponse, "Cannot verify test application", false, 0, "Cannot verify test application", 0},
		{"wrong scope", 200, extra(`"guild_id":"2"`), "unexpected guild", false, 0, "unexpected guild", 0},
		{"other type", 200, strings.Replace(grantResponse, "type\":8", "type\":99", 1), "type differs", false, 0, "type differs", 0},
		{"test mode purchase", 200, strings.Replace(grantResponse, "type\":8", "type\":4", 1), "purchase", false, 0, "purchase", 0},
		{"subscription", 200, extra(`"subscription_id":"82"`), "purchase", false, 0, "purchase", 0},
		{"start date", 200, extra(`"starts_at":"2026-03-01T10:00:00Z"`), "purchase", false, 0, "purchase", 0},
		{"end date", 200, extra(`"ends_at":"2026-03-01T10:00:00Z"`), "purchase", false, 0, "purchase", 0},
		{"consumed", 200, extra(`"consumed":true`), "consumed", false, 0, "consumed", 0},
		{"missing deleted", 200, strings.Replace(grantResponse, `,"deleted":false`, "", 1), "incomplete", false, 0, "incomplete", 0},
		{"deleted", 200, strings.Replace(grantResponse, "false", "true", 1), "", true, 0, "", 0},
		{"missing", 404, `{"code":10029}`, "", true, 0, "", 0},
		{"route not found", 404, `{}`, "status 404", false, 0, "status 404", 0},
		{"wrong application", 404, `{"code":10002}`, "10002", false, 0, "10002", 0},
		{"wrong status", 403, `{"code":10029}`, "status 403", false, 0, "status 403", 0},
		{"forbidden", 403, `{"code":50013}`, "50013", false, 0, "50013", 0},
		{"unauthorized", 401, `{}`, "status 401", false, 0, "status 401", 0},
		{"damaged state", 200, grantResponse, "Unverified test entitlement", false, 0, "Unverified test entitlement", 0},
		{"not sandbox", 200, grantResponse, "", false, 400, "40019", 1},
		{"already removed", 200, grantResponse, "", false, 404, "", 1},
		{"rate limited", 200, grantResponse, "", false, 429, "", 2},
		{"DELETE denied", 200, grantResponse, "", false, 403, "status 403", 1},
		{"DELETE unauthorized", 200, grantResponse, "", false, 401, "status 401", 1},
		{"server error then denied", 200, grantResponse, "", false, 503, "status 403", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var created atomic.Bool
			var requests, deletes atomic.Int32
			server := providerProtocol(t, func(w http.ResponseWriter, q *http.Request) {
				if created.Load() {
					requests.Add(1)
				}
				switch q.Method + " " + q.URL.RequestURI() {
				case "GET /applications/@me":
					if created.Load() && tc.name == "other bot" {
						fmt.Fprint(w, `{"id":"31"}`)
						return
					}
					fmt.Fprint(w, `{"id":"30"}`)
				case "GET /applications/30/skus":
					if created.Load() {
						t.Error("verified SKU twice")
					}
					fmt.Fprint(w, grantSKU)
				case "POST /applications/30/entitlements":
					if created.Load() {
						t.Error("created grant twice")
					}
					fmt.Fprint(w, grantResponse)
				case "GET " + grantRoute:
					if !created.Load() {
						fmt.Fprint(w, grantResponse)
						return
					}
					w.WriteHeader(tc.getCode)
					fmt.Fprint(w, tc.get)
				case "DELETE " + grantRoute:
					n := deletes.Add(1)
					if n > tc.deletes || !created.Load() {
						t.Error("unexpected DELETE")
						w.WriteHeader(400)
						return
					}
					switch tc.deleteCode {
					case 400:
						http.Error(w, `{"code":40019}`, 400)
					case 404:
						http.Error(w, `{"code":10029}`, 404)
					case 429:
						if n == 1 {
							http.Error(w, `{"retry_after":0.001}`, http.StatusTooManyRequests)
						} else {
							w.WriteHeader(204)
						}
					case 503:
						if n == 1 {
							w.WriteHeader(503)
						} else {
							w.WriteHeader(403)
						}
					default:
						w.WriteHeader(tc.deleteCode)
					}
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			result := grantApply(t, server, "null", grantConfig, nil, "")
			created.Store(true)
			prior := grantState
			if tc.name == "damaged state" {
				prior = strings.Replace(prior, `"52"`, `"22"`, 1)
			}
			read, err := server.ReadResource(t.Context(), &tfprotov6.ReadResourceRequest{TypeName: grantResource, CurrentState: protocolValue(prior), Private: result.Private})
			if err != nil {
				t.Fatal(err)
			}
			assertProtocolErrors(t, read.Diagnostics, tc.readError)
			if read.NewState == nil || grantModel(t, read.NewState).ID.IsNull() != tc.missing {
				t.Fatalf("unexpected state after read: %v", read)
			}
			removed := grantApply(t, server, prior, "null", result.Private, tc.deleteError)
			if tc.deleteError != "" && grantModel(t, removed.NewState).ID.IsNull() {
				t.Fatal("failed deletion lost state")
			}
			if deletes.Load() != tc.deletes || tc.name == "damaged state" && requests.Load() != 0 {
				t.Errorf("%d requests, %d deletions", requests.Load(), deletes.Load())
			}
		})
	}
}

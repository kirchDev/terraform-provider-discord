package provider

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tftest "github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

const (
	identityUserPath      = "/users/11/application-identities/22"
	identityReversePath   = "/applications/22/application-identities/NONE/a%2Fb%3F%23%20%C3%B6"
	identityProfilePath   = "/applications/22/users/11/identities/a%2Fb%3F%23%20%C3%B6/profile"
	identityUserConfig    = `{"application_id":"22","user_id":"11"}`
	identityReverseConfig = `{"application_id":"22","provider_type":"NONE","provider_issued_user_id":"a/b?# ö"}`
	identityProfileConfig = `{"application_id":"22","user_id":"11","provider_issued_user_id":"a/b?# ö"}`
	identityOne           = `{"user_id":"11","provider_type":"NONE","provider_issued_user_id":"a/b?# ö"}`
	identityTwo           = `{"user_id":"11","provider_type":"EXT","provider_issued_user_id":"private-account","provider_id":"a b+c"}`
	identityList          = `{"identities":[` + identityOne + `,` + identityTwo + `]}`
	profileValuesFixture  = `{"username":"private-name","metadata":{"private":"private-metadata","count":999999999999999999},"data":{"primary":{"rank_name":"bronze","total_wins":9007199254740993,"season":"private-season"},"dynamic":[{"type":1,"name":"private-stat","value":"private-value"},{"type":2,"name":"score","value":12.345},{"type":3,"name":"icon","value":{"url":"https://example.com/image.jpg"}}]}}`
)

func identityAPI(t *testing.T, routes map[string]string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, q *http.Request) {
		p := q.URL.RequestURI()
		payload, ok := routes[p]
		if !ok && p == "/applications/@me" {
			payload = `{"id":"22"}`
			ok = true
		}
		if !ok || q.Method != "GET" {
			t.Errorf("unexpected request %s %s", q.Method, p)
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, payload)
	}
}

func TestApplicationIdentities(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ctor      func() datasource.DataSource
		cfg, path string
		count     int
		firstID   string
	}{
		{"by user", NewApplicationIdentitiesDataSource, identityUserConfig, identityUserPath, 2, ""},
		{"external ids opt-in", NewApplicationIdentitiesDataSource, `{"application_id":"22","user_id":"11","include_external_ids":true}`, identityUserPath, 2, "a/b?# ö"},
		{"by external", NewApplicationIdentitiesByExternalIDDataSource, identityReverseConfig, identityReversePath, 1, ""},
		{"disambiguation", NewApplicationIdentitiesByExternalIDDataSource, `{"application_id":"22","provider_type":"EXT","provider_issued_user_id":"private-account","provider_id":"a b+c","include_external_ids":true}`, "/applications/22/application-identities/EXT/private-account?provider_id=a+b%2Bc", 1, "private-account"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := readDataSource(t, tc.ctor(), tc.cfg, identityAPI(t, map[string]string{tc.path: identityList}), "")
			row := lookupRow(t, got, "identities", 0)
			if len(got["identities"].(types.List).Elements()) != tc.count || row["provider_issued_user_id"].(types.String).ValueString() != tc.firstID || !row["user_id"].Equal(types.StringValue("11")) {
				t.Fatal(got)
			}
			if tc.firstID == "private-account" {
				if !row["provider_id"].Equal(types.StringValue("a b+c")) {
					t.Fatal(row)
				}
			} else if !row["provider_id"].IsNull() {
				t.Fatal(row)
			}
			if tc.firstID == "" && strings.Contains(got["identities"].String(), "private-account") {
				t.Fatal("unselected external ID retained")
			}
		})
	}
	got := readDataSource(t, NewApplicationIdentitiesByExternalIDDataSource(), identityReverseConfig, identityAPI(t, map[string]string{identityReversePath: `{"identities":[]}`}), "")
	if ids := got["identities"].(types.List); ids.IsNull() || len(ids.Elements()) != 0 {
		t.Fatal(ids)
	}
}

func TestApplicationIdentityGuards(t *testing.T) {
	readDataSource(t, NewApplicationIdentitiesDataSource(), identityUserConfig, identityAPI(t, map[string]string{"/applications/@me": `{"id":"99"}`}), "cannot verify the bot application")
	for _, row := range []struct{ payload, problem string }{
		{`{}`, "missing identities"},
		{`{"identities":[{}]}`, "incomplete"},
		{strings.Replace(identityList, `"11"`, `"12"`, 1), "inconsistent"},
		{`{"identities":[{"user_id":"11","provider_type":"NONE"}]}`, "incomplete"},
	} {
		readDataSource(t, NewApplicationIdentitiesDataSource(), identityUserConfig, identityAPI(t, map[string]string{identityUserPath: row.payload}), row.problem)
	}
	readDataSource(t, NewApplicationIdentitiesByExternalIDDataSource(), identityReverseConfig, identityAPI(t, map[string]string{identityReversePath: `{"identities":[` + identityTwo + `]}`}), "no matching external identity")
	readDataSource(t, NewApplicationIdentitiesByExternalIDDataSource(), identityReverseConfig, identityAPI(t, map[string]string{identityReversePath: `{"identities":[` + identityOne + `,` + identityOne + `]}`}), "ambiguous external account")
	unexpected := func(w http.ResponseWriter, q *http.Request) { t.Error("unexpected request"); w.WriteHeader(400) }
	for _, id := range []string{"", ".", "..", "a\nb"} {
		cfg := fmt.Sprintf(`{"application_id":"22","user_id":"11","provider_issued_user_id":%q}`, id)
		readDataSource(t, NewApplicationIdentityProfileDataSource(), cfg, unexpected, "invalid identity profile selector")
	}
	for _, ids := range []string{`{"identities":[]}`, `{"identities":[` + identityOne + `,` + identityOne + `]}`} {
		readDataSource(t, NewApplicationIdentityProfileDataSource(), identityProfileConfig, identityAPI(t, map[string]string{identityUserPath: ids}), "exactly one identity")
	}
	for _, status := range []int{401, 403, 404} {
		readDataSource(t, NewApplicationIdentityProfileDataSource(), identityProfileConfig, func(w http.ResponseWriter, q *http.Request) {
			if q.URL.RequestURI() == identityProfilePath {
				w.WriteHeader(status)
				fmt.Fprint(w, `{"code":20012,"message":"private-account"}`)
				return
			}
			identityAPI(t, map[string]string{identityUserPath: identityList})(w, q)
		}, fmt.Sprintf("HTTP %d (Discord code 20012)", status))
	}
	for _, err := range []error{
		&client.APIError{StatusCode: 403, Path: "/private-account", Body: "private-response"},
		&url.Error{Op: "Get", URL: "https://example.invalid/private-account", Err: fmt.Errorf("private-response")},
	} {
		if strings.Contains(identityError(err).Error(), "private-") {
			t.Error("personal data in diagnostic")
		}
	}
}

func TestApplicationIdentityProfileFields(t *testing.T) {
	api := identityAPI(t, map[string]string{identityUserPath: identityList, identityProfilePath: profileValuesFixture})
	got := readDataSource(t, NewApplicationIdentityProfileDataSource(), identityProfileConfig, api, "")
	if !got["has_username"].Equal(types.BoolValue(true)) || !got["has_data"].Equal(types.BoolValue(true)) || !got["has_metadata"].Equal(types.BoolValue(true)) || !got["username"].IsNull() || strings.Contains(fmt.Sprint(got), "private-") {
		t.Fatal(got)
	}
	for _, field := range []string{"primary_json", "dynamic_json", "metadata_json"} {
		if len(got[field].(types.Map).Elements()) != 0 {
			t.Fatal("unselected player data retained")
		}
	}
	config := `{"application_id":"22","user_id":"11","provider_issued_user_id":"a/b?# ö","primary_fields":["rank_name","total_wins","missing"],"dynamic_fields":["score","icon"],"metadata_keys":["count"],"include_username":true}`
	got = readDataSource(t, NewApplicationIdentityProfileDataSource(), config, api, "")
	if !got["username"].Equal(types.StringValue("private-name")) {
		t.Fatal(got)
	}
	for field, values := range map[string]map[string]string{
		"primary_json":  {"rank_name": `"bronze"`, "total_wins": "9007199254740993"},
		"dynamic_json":  {"score": `{"type":2,"value":12.345}`, "icon": `{"type":3,"value":{"url":"https://example.com/image.jpg"}}`},
		"metadata_json": {"count": "999999999999999999"},
	} {
		fields := got[field].(types.Map).Elements()
		if len(fields) != len(values) {
			t.Fatal(fields)
		}
		for key, want := range values {
			if fields[key] == nil || !fields[key].Equal(types.StringValue(want)) {
				t.Fatalf("%s[%s] %v", field, key, fields[key])
			}
		}
	}
	got = readDataSource(t, NewApplicationIdentityProfileDataSource(), config, identityAPI(t, map[string]string{identityUserPath: identityList, identityProfilePath: `{"username":null,"data":null,"metadata":null}`}), "")
	if !got["username"].IsNull() || got["has_data"].(types.Bool).ValueBool() || got["has_metadata"].(types.Bool).ValueBool() {
		t.Fatal(got)
	}
	for _, bad := range []string{`{}`, `{"data":false}`, `{"metadata":"wrong"}`, `{"username":[]}`} {
		readDataSource(t, NewApplicationIdentityProfileDataSource(), config, identityAPI(t, map[string]string{identityUserPath: identityList, identityProfilePath: bad}), "invalid application")
	}
}

func TestAccApplicationIdentityLookups(t *testing.T) {
	mockProviderAPI(t, identityAPI(t, map[string]string{identityUserPath: identityList, identityReversePath: identityList, identityProfilePath: profileValuesFixture}))
	const cfg = `
data "discord_application_identities" "player" {
 application_id = "22"
 user_id = "11"
}
data "discord_application_identities_by_external_id" "account" {
 application_id = "22"
 provider_type = "NONE"
 provider_issued_user_id = "a/b?# ö"
}
data "discord_application_identity_profile" "profile" {
 application_id = "22"
 user_id = "11"
 provider_issued_user_id = "a/b?# ö"
 primary_fields = ["total_wins"]
}`
	tftest.Test(t, tftest.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []tftest.TestStep{
		{Config: cfg, Check: tftest.ComposeTestCheckFunc(
			tftest.TestCheckResourceAttr("data.discord_application_identities.player", "identities.#", "2"),
			tftest.TestCheckNoResourceAttr("data.discord_application_identities.player", "identities.0.provider_issued_user_id"),
			tftest.TestCheckResourceAttr("data.discord_application_identities_by_external_id.account", "identities.0.user_id", "11"),
			tftest.TestCheckResourceAttr("data.discord_application_identity_profile.profile", "primary_json.total_wins", "9007199254740993"),
			tftest.TestCheckNoResourceAttr("data.discord_application_identity_profile.profile", "username"),
		)},
		{Config: cfg, PlanOnly: true},
	}})
}

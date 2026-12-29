package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func TestApplicationResourceReadFailures(t *testing.T) {
	for _, tc := range []struct {
		makeResource func() resource.Resource
		state, route string
	}{
		{NewApplicationResource, `{"id":"7"}`, "/applications/@me"},
		{NewApplicationBotResource, `{"id":"7"}`, "/users/@me"},
		{NewApplicationCommandResource, `{"application_id":"7","id":"8"}`, "/applications/7/commands/8"},
		{NewApplicationEmojiResource, `{"application_id":"7","id":"9"}`, "/applications/7/emojis/9"},
		{NewApplicationRoleConnectionMetadataResource, `{"application_id":"7","id":"7"}`, "/applications/7/role-connections/metadata"},
	} {
		for _, status := range []int{http.StatusNotFound, http.StatusForbidden} {
			t.Run(fmt.Sprintf("%s/%d", tc.route, status), func(t *testing.T) {
				ctx := t.Context()
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != "GET" || r.URL.Path != tc.route {
						t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					}
					http.Error(w, `{"message":"test error","code":10002}`, status)
				}))
				defer server.Close()
				r := tc.makeResource()
				var sr resource.SchemaResponse
				r.Schema(ctx, resource.SchemaRequest{}, &sr)
				raw, err := (&tfprotov6.DynamicValue{JSON: []byte(tc.state)}).Unmarshal(sr.Schema.Type().TerraformType(ctx))
				if err != nil {
					t.Fatal(err)
				}
				var cr resource.ConfigureResponse
				r.(resource.ResourceWithConfigure).Configure(ctx, resource.ConfigureRequest{ProviderData: client.New(server.URL, "test", "")}, &cr)
				if cr.Diagnostics.HasError() {
					t.Fatal(cr.Diagnostics)
				}
				state := tfsdk.State{Schema: sr.Schema, Raw: raw}
				resp := resource.ReadResponse{State: state}
				r.Read(ctx, resource.ReadRequest{State: state}, &resp)
				if status == http.StatusNotFound {
					if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
						t.Fatalf("404 did not drop state: %v", resp.Diagnostics)
					}
				} else if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(raw) || !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), "403") {
					t.Fatalf("403 must preserve state and report the API error, got %v", resp.Diagnostics)
				}
			})
		}
	}
}

func TestApplicationResourceInvalidImport(t *testing.T) {
	for _, tc := range []struct {
		makeResource func() resource.Resource
		ids          []string
	}{
		{NewApplicationResource, []string{"", "7/8", "abc"}},
		{NewApplicationBotResource, []string{"0", "@me"}},
		{NewApplicationRoleConnectionMetadataResource, []string{"1/2", "01"}},
		{NewApplicationEmojiResource, []string{"1/", "1/2/3", "bad/2"}},
		{NewApplicationCommandResource, []string{"1", "1//3", "/2", "1/2/", "1/2/3/4"}},
	} {
		for _, id := range tc.ids {
			r := tc.makeResource().(resource.ResourceWithImportState)
			var resp resource.ImportStateResponse
			r.ImportState(t.Context(), resource.ImportStateRequest{ID: id}, &resp)
			if !resp.Diagnostics.HasError() {
				t.Errorf("%T accepted invalid import %q", r, id)
			}
		}
	}
}

func TestApplicationCommandOptionValidation(t *testing.T) {
	const attachment = `{"type":11,"name":"file","description":"File","file_types":["image",".pdf"]}`
	const subcommand = `{"type":1,"name":"attach","description":"Attach","options":[` + attachment + `]}`
	const group = `{"type":2,"name":"uploads","description":"Uploads","options":[` + subcommand + `]}`
	for _, valid := range []string{"[]", "[" + group + "]", "[" + subcommand + "]", "[" + attachment + "]"} {
		if _, err := applicationCommandOptions(valid); err != nil {
			t.Errorf("%s: %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"null", "{}", "[null]",
		"[" + attachment + "," + subcommand + "]",
		"[" + strings.Replace(attachment, `"image"`, `".PDF"`, 1) + "]",
		`[{"type":3,"name":"first","description":"Optional"},{"type":4,"name":"second","description":"Mandatory","required":true}]`,
		"[" + strings.Replace(group, subcommand, attachment, 1) + "]", "[" + attachment + "," + attachment + "]",
		"[" + strings.Replace(attachment, `"image"`, `"text"`, 1) + "]",
		"[" + strings.Replace(attachment, `"image"`, `".pdf"`, 1) + "]",
		"[" + strings.Replace(attachment, `"type":11`, `"type":3`, 1) + "]",
		`[{"type":3,"name":"test","description":"Value","choices":[{}],"autocomplete":true}]`,
		"[" + strings.Repeat(attachment+",", 25) + attachment + "]",
	} {
		if _, err := applicationCommandOptions(invalid); err == nil {
			t.Errorf("accepted invalid options: %s", invalid)
		}
	}
}

func TestApplicationCommandRefreshAndCompatibility(t *testing.T) {
	ctx := t.Context()
	m := applicationCommandResourceModel{ApplicationID: types.StringValue("7")}
	m.Name = types.StringValue("ping")
	m.Type = types.Int64Value(1)
	m.OptionsJSON = types.StringValue("[ ]")
	m.DMPermission = types.BoolValue(false)
	r := &applicationCommandResource{}
	legacy, err := r.body(ctx, &m)
	if err != nil || legacy["dm_permission"] != false {
		t.Fatalf("legacy global command: %v %v", legacy, err)
	}
	var diags diag.Diagnostics
	m.refresh(ctx, applicationCommandWire{Type: 1, Name: "ping", Version: "33", NameLocalizations: map[string]string{"de": "ruf"}}, &diags)
	if diags.HasError() || m.OptionsJSON.ValueString() != "[ ]" || !m.NameLocalizations.Elements()["de"].Equal(types.StringValue("ruf")) {
		t.Fatalf("invalid refresh: %v, %v", m, diags)
	}
	m.refresh(ctx, applicationCommandWire{Type: 1, Name: "ping", Version: "34"}, &diags)
	if !m.NameLocalizations.IsNull() || m.Version.ValueString() != "34" {
		t.Fatalf("drift was missed: %v", m)
	}
}

func TestApplicationPatchMissingFlags(t *testing.T) {
	var config applicationResourceModel
	config.GatewayMessageContentLimited = types.BoolValue(true)
	var diags diag.Diagnostics
	body := config.patch(t.Context(), applicationResourceModel{}, applicationWire{}, &diags)
	if _, ok := body["flags"]; ok || !diags.HasError() {
		t.Fatalf("cannot preserve unknown flags: %v, %v", body, diags)
	}
}

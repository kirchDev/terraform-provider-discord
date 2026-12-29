package provider

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// Drive the framework data source with a real config and state, using only
// the local HTTP handler. This also catches schema/model type mismatches.
func readDataSource(t *testing.T, d datasource.DataSource, config string, handler http.HandlerFunc, wantError string) map[string]attr.Value {
	t.Helper()
	ctx := t.Context()
	server := httptest.NewServer(handler)
	defer server.Close()
	var sr datasource.SchemaResponse
	d.Schema(ctx, datasource.SchemaRequest{}, &sr)
	if sr.Diagnostics.HasError() {
		t.Fatal(sr.Diagnostics)
	}
	data := tfprotov6.DynamicValue{JSON: []byte(config)}
	raw, err := data.Unmarshal(sr.Schema.Type().TerraformType(ctx))
	if err != nil {
		t.Fatal(err)
	}
	var cr datasource.ConfigureResponse
	d.(datasource.DataSourceWithConfigure).Configure(ctx, datasource.ConfigureRequest{ProviderData: client.New(server.URL, "test", "")}, &cr)
	if cr.Diagnostics.HasError() {
		t.Fatal(cr.Diagnostics)
	}
	req := datasource.ReadRequest{Config: tfsdk.Config{Raw: raw, Schema: sr.Schema}}
	resp := datasource.ReadResponse{State: tfsdk.State{Raw: raw, Schema: sr.Schema}}
	d.Read(ctx, req, &resp)
	if wantError != "" {
		if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), wantError) {
			t.Fatalf("expected %q, got %v", wantError, resp.Diagnostics.Errors())
		}
		return nil
	}
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics.Errors())
	}
	var obj types.Object
	if diags := resp.State.Get(ctx, &obj); diags.HasError() {
		t.Fatal(diags.Errors())
	}
	return obj.Attributes()
}

func lookupResponse(t *testing.T, route, payload string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RequestURI() != route {
			t.Errorf("wrong request: %s %s, expected GET %s", r.Method, r.URL.RequestURI(), route)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, payload)
	}
}

func TestEffectivePermissions(t *testing.T) {
	for _, tc := range []struct {
		data          datasource.DataSource
		config, route string
	}{
		{NewGuildMemberPermissionsDataSource(), `{"server_id":"12","user_id":"34"}`, "/guilds/12/permissions/member/34"},
		{NewGuildRolePermissionsDataSource(), `{"server_id":"12","role_id":"34"}`, "/guilds/12/permissions/role/34"},
		{NewChannelMemberPermissionsDataSource(), `{"channel_id":"12","user_id":"34","implicit":false}`, "/channels/12/permissions/member/34?implicit=false"},
		{NewChannelRolePermissionsDataSource(), `{"channel_id":"12","role_id":"34","implicit":true}`, "/channels/12/permissions/role/34?implicit=true"},
		{NewChannelRolePermissionsDataSource(), `{"channel_id":"12","role_id":"34"}`, "/channels/12/permissions/role/34"},
	} {
		t.Run(tc.route, func(t *testing.T) {
			const bitfield = "9223372036854776832"
			result := readDataSource(t, tc.data, tc.config, lookupResponse(t, tc.route, `{"permissions":"`+bitfield+`"}`), "")
			keys := types.SetValueMust(types.StringType, []attr.Value{types.StringValue("unknown_63"), types.StringValue("view_channel")})
			if !result["keys"].Equal(keys) || !result["permissions"].Equal(types.StringValue(bitfield)) {
				t.Fatalf("unexpected permissions: %v", result)
			}
		})
	}
	for payload, want := range map[string]string{
		`{}`: "omitted the permissions", `{"permissions":"02"}`: "canonical unsigned", `{"permissions":"18446744073709551616"}`: "canonical unsigned",
	} {
		readDataSource(t, NewGuildRolePermissionsDataSource(), `{"server_id":"12","role_id":"34"}`, lookupResponse(t, "/guilds/12/permissions/role/34", payload), want)
	}
}

func TestRoleMemberCounts(t *testing.T) {
	result := readDataSource(t, NewRoleMemberCountsDataSource(), `{"server_id":"12"}`, lookupResponse(t, "/guilds/12/roles/member-counts", `{"9007199254740993":5}`), "")
	if !result["counts"].(types.Map).Elements()["9007199254740993"].Equal(types.Int64Value(5)) {
		t.Fatal(result)
	}
}

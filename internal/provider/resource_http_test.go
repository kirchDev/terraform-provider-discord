package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// Drive the real resource methods against a loopback handler without a CLI.
// Decode JSON against the live protocol schema, including omitted old fields.
func mockResource(t *testing.T, r resource.Resource, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	var response resource.ConfigureResponse
	r.(resource.ResourceWithConfigure).Configure(t.Context(), resource.ConfigureRequest{ProviderData: client.New(srv.URL, "test", "")}, &response)
	if response.Diagnostics.HasError() {
		t.Fatal(response.Diagnostics)
	}
}

func resourceState(t *testing.T, r resource.Resource, input string) tfsdk.State {
	t.Helper()
	var sr resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
	if sr.Diagnostics.HasError() {
		t.Fatal(sr.Diagnostics)
	}
	raw, err := (&tfprotov6.DynamicValue{JSON: []byte(input)}).Unmarshal(sr.Schema.Type().TerraformType(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	return tfsdk.State{Schema: sr.Schema, Raw: raw}
}

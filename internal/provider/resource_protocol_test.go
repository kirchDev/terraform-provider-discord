package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// The protocol initializes framework-owned private state just as Terraform
// does. These checks do not run a CLI or contact a remote API.
func providerProtocol(t *testing.T, handler http.HandlerFunc) tfprotov6.ProviderServer {
	t.Helper()
	srv := mockProviderAPI(t, handler)
	provider, err := testAccProtoV6ProviderFactories()["discord"]()
	if err != nil {
		t.Fatal(err)
	}
	configured, err := provider.ConfigureProvider(t.Context(), &tfprotov6.ConfigureProviderRequest{
		TerraformVersion: "1.10.0", Config: protocolValue(fmt.Sprintf(`{"token":"test","endpoint":%q,"audit_log_reason":""}`, srv.URL)),
	})
	if err != nil {
		t.Fatal(err)
	}
	assertProtocolErrors(t, configured.Diagnostics, "")
	return provider
}

func protocolValue(raw string) *tfprotov6.DynamicValue {
	return &tfprotov6.DynamicValue{JSON: []byte(raw)}
}

func assertProtocolErrors(t *testing.T, diags []*tfprotov6.Diagnostic, want string) {
	t.Helper()
	var problems []string
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			problems = append(problems, d.Summary+" "+d.Detail)
		}
	}
	if want == "" && len(problems) != 0 || want != "" && !strings.Contains(strings.Join(problems, "\n"), want) {
		t.Fatalf("expected protocol error %q, got %v", want, problems)
	}
}

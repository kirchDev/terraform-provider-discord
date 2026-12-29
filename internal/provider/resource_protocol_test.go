package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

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

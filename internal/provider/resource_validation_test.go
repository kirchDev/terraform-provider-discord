package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// Exercise the actual protocol schema and validators without installing a CLI
// or configuring a client. Keep OpenTofu plan tests in the acceptance suite.
func assertResourceValidation(t *testing.T, name, config, want string, warnings ...string) {
	t.Helper()
	server, err := testAccProtoV6ProviderFactories()["discord"]()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.ValidateResourceConfig(t.Context(), &tfprotov6.ValidateResourceConfigRequest{
		TypeName: "discord_" + name, Config: &tfprotov6.DynamicValue{JSON: []byte(config)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var problems, notices []string
	for _, d := range resp.Diagnostics {
		switch d.Severity {
		case tfprotov6.DiagnosticSeverityError:
			problems = append(problems, d.Summary+" "+d.Detail)
		case tfprotov6.DiagnosticSeverityWarning:
			notices = append(notices, d.Summary+" "+d.Detail)
		}
	}
	for _, warning := range warnings {
		if !strings.Contains(strings.Join(notices, "\n"), warning) {
			t.Errorf("validating %s: missing warning %q in %v", name, warning, notices)
		}
	}
	got := strings.Join(problems, "\n")
	if want == "" && got != "" || want != "" && !strings.Contains(got, want) {
		t.Fatalf("validating %s: got %q, want %q", name, got, want)
	}
}

func TestChannelPermissionsProtocolValidation(t *testing.T) {
	for _, kind := range []string{"text", "voice", "news", "stage", "forum", "media"} {
		t.Run(kind, func(t *testing.T) {
			assertResourceValidation(t, kind+"_channel", `{"server_id":"999","name":"private","sync_perms_with_category":true,"permissions":{"role_overwrites":{"1":{"allow":["view_channel"]}}}}`, "Conflicting attributes")
		})
	}
	for _, tc := range []struct{ entry, want string }{
		{`"allow":["view_channel"],"allow_bits":"2048"`, "same permissions"},
		{`"allow_bits":"1","deny":["view_channel"],"deny_bits":"2048"`, "same permissions"},
		{`"allow":[]`, "Empty permission overwrite"},
		{`"allow_bits":"0","deny_bits":"0"`, "Empty permission overwrite"},
		{`"allow":["view_channel"],"deny_bits":"1024"`, "Conflicting permission overwrite"},
		{`"allow":["nope"]`, "unrecognized"},
		{`"allow":["unknown_64"]`, "canonical decimal"},
		{`"allow":["unknown_047"]`, "canonical decimal"},
		{`"allow_bits":"01024"`, "Invalid permission bitfield"},
		{`"allow_bits":"18446744073709551616"`, "Invalid permission bitfield"},
		{`"allow_bits":"1024","allow":["view_channel"]`, ""},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			assertResourceValidation(t, "text_channel", `{"server_id":"999","name":"private","permissions":{"role_overwrites":{"1":{`+tc.entry+`}}}}`, tc.want)
		})
	}
}

package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

func TestAuditReasonLimitsAndPrecedence(t *testing.T) {
	server, err := testAccProtoV6ProviderFactories()["discord"]()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{0, 1, 512, 513} {
		reason := strings.Repeat("ü", n)
		expected := ""
		if n > 512 {
			expected = "Invalid string length"
		}
		config := protocolValue(fmt.Sprintf(`{"token":"test","audit_log_reason":%q}`, reason))
		valid, err := server.ValidateProviderConfig(t.Context(), &tfprotov6.ValidateProviderConfigRequest{Config: config})
		if err != nil {
			t.Fatal(err)
		}
		assertProtocolErrors(t, valid.Diagnostics, expected)
		assertResourceValidation(t, "guild_ban", fmt.Sprintf(`{"server_id":"3","user_id":"2","reason":%q}`, reason), expected)
		t.Setenv("DISCORD_AUDIT_LOG_REASON", reason)
		response, err := server.ConfigureProvider(t.Context(), &tfprotov6.ConfigureProviderRequest{Config: protocolValue(`{"token":"test"}`)})
		if err != nil {
			t.Fatal(err)
		}
		assertProtocolErrors(t, response.Diagnostics, expected)
		response, err = server.ConfigureProvider(t.Context(), &tfprotov6.ConfigureProviderRequest{Config: protocolValue(`{"token":"test","audit_log_reason":""}`)})
		if err != nil {
			t.Fatal(err)
		}
		assertProtocolErrors(t, response.Diagnostics, "")
	}
	assertResourceValidation(t, "guild_ban", `{"server_id":"3","user_id":"2","delete_message_seconds":604801}`, "must be between")
	assertResourceValidation(t, "guild_ban", `{"server_id":"3","user_id":"@me"}`, "Invalid Discord ID")
}

func TestUnknownProviderSettingsDoNotFallBack(t *testing.T) {
	ctx := t.Context()
	p := New("test")()
	var sr provider.SchemaResponse
	p.Schema(ctx, provider.SchemaRequest{}, &sr)
	for _, key := range []string{"token", "endpoint", "audit_log_reason"} {
		values := map[string]attr.Value{"token": types.StringValue("test"), "endpoint": types.StringNull(), "audit_log_reason": types.StringNull()}
		values[key] = types.StringUnknown()
		raw, err := types.ObjectValueMust(sr.Schema.Type().(types.ObjectType).AttrTypes, values).ToTerraformValue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var response provider.ConfigureResponse
		p.Configure(ctx, provider.ConfigureRequest{Config: tfsdk.Config{Raw: raw, Schema: sr.Schema}}, &response)
		if !response.Diagnostics.HasError() || response.ResourceData != nil || response.DataSourceData != nil {
			t.Errorf("%s unexpectedly configured a client: %v", key, response.Diagnostics)
		}
	}
}

func TestEmojiUploadMediaTypes(t *testing.T) {
	for _, media := range []string{"image/jpeg", "image/png", "image/gif", "image/webp", "image/avif"} {
		upload := fmt.Sprintf(`"name":"wave","image_data_uri":"data:%s;base64,QQ=="}`, media)
		assertResourceValidation(t, "emoji", `{"server_id":"3",`+upload, "")
		assertResourceValidation(t, "application_emoji", `{"application_id":"30",`+upload, "")
	}
	for _, bad := range []string{"data:image/png;notbase64,QQ==", "data:image/png;base64;text,QQ==", "data:image/png\r\nextra;base64,QQ==", "data:;base64,QQ=="} {
		if _, _, err := decodeDataURI(bad); err == nil {
			t.Errorf("accepted malformed data URI %q", bad)
		}
	}
}

package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func lookupRow(t *testing.T, data map[string]attr.Value, field string, index int) map[string]attr.Value {
	t.Helper()
	l, ok := data[field].(types.List)
	if !ok || len(l.Elements()) <= index {
		t.Fatalf("missing %s[%d] in %v", field, index, data)
	}
	return l.Elements()[index].(types.Object).Attributes()
}

func TestGuildSettingsLookups(t *testing.T) {
	const config = `{"server_id":"3"}`
	t.Run("welcome", func(t *testing.T) {
		for _, tc := range []struct {
			features string
			enabled  bool
			problem  string
		}{
			{`{"features":["WELCOME_SCREEN_ENABLED"]}`, true, ""},
			{`{"features":[]}`, false, ""},
			{`{}`, false, "omitted the feature list"},
		} {
			data := readDataSource(t, NewWelcomeScreenDataSource(), config, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/guilds/3" {
					lookupResponse(t, "/guilds/3", tc.features)(w, r)
					return
				}
				lookupResponse(t, "/guilds/3/welcome-screen", `{"description":"Hello","welcome_channels":[{"channel_id":"55","description":"Start","emoji_name":"🚀"}]}`)(w, r)
			}, tc.problem)
			if tc.problem != "" {
				continue
			}
			ch := lookupRow(t, data, "welcome_channels", 0)
			if !data["enabled"].Equal(types.BoolValue(tc.enabled)) || !ch["channel_id"].Equal(types.StringValue("55")) || !ch["emoji_id"].IsNull() {
				t.Fatal(data)
			}
		}
	})
	t.Run("onboarding", func(t *testing.T) {
		data := readDataSource(t, NewServerOnboardingDataSource(), config, lookupResponse(t, "/guilds/3/onboarding", `{
   "enabled":true,"mode":1,"default_channel_ids":["4"],"prompts":[{"id":"5","type":1,"title":"Pick","in_onboarding":true,
    "options":[{"id":"6","title":"Yes","emoji":{"id":"7","name":"wave","animated":true},"channel_ids":["4"],"role_ids":["8"]},
    {"id":"9","title":"Later","channel_ids":[],"role_ids":[]}]}]}`), "")
		prompt := lookupRow(t, data, "prompts", 0)
		first := lookupRow(t, prompt, "options", 0)
		last := lookupRow(t, prompt, "options", 1)
		if !prompt["in_onboarding"].Equal(types.BoolValue(true)) || !first["emoji_animated"].Equal(types.BoolValue(true)) || !first["role_ids"].Equal(stringSetValue([]string{"8"})) || !last["emoji_id"].IsNull() || len(last["role_ids"].(types.Set).Elements()) != 0 {
			t.Fatal(prompt)
		}
	})
	t.Run("integrations", func(t *testing.T) {
		data := readDataSource(t, NewGuildIntegrationsDataSource(), config, lookupResponse(t, "/guilds/3/integrations", `[
  {"id":"5","type":"discord","name":"app","account":{"id":"external","name":"a"},"application":{"id":"6","name":"Service","secret":"should-not-appear"},"user":{"id":"7"},"scopes":["bot"]},
  {"id":"8","subscriber_count":0,"revoked":false}]`), "")
		a := lookupRow(t, data, "integrations", 0)
		b := lookupRow(t, data, "integrations", 1)
		if !a["application_id"].Equal(types.StringValue("6")) || !a["account_id"].Equal(types.StringValue("external")) || !a["subscriber_count"].IsNull() || !b["subscriber_count"].Equal(types.Int64Value(0)) || !b["application_id"].IsNull() || strings.Contains(fmt.Sprint(data), "should-not-appear") {
			t.Fatal(data)
		}
	})
}

func TestLocalImageFormats(t *testing.T) {
	for _, ext := range []string{"webp", "avif"} {
		mime := mimeForFile("asset." + strings.ToUpper(ext))
		if mime != "image/"+ext || extForMime(mime) != ext {
			t.Fatalf("unrecognized extension %s: %s", ext, mime)
		}
	}
}

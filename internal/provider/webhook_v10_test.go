package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func TestWebhookLookups(t *testing.T) {
	const incoming = `{"id":"7","type":1,"channel_id":"3","guild_id":"4","name":"News","avatar":"icon","application_id":"10","user":{"id":"11"},"token":"fixture-only"}`
	const follower = `{"id":"8","type":2,"channel_id":"3","guild_id":"4","source_channel":{"name":"Releases","id":"5"},"source_guild":{"id":"6","name":"Project","icon":"logo"}}`
	hook := readDataSource(t, NewWebhookDataSource(), `{"webhook_id":"7"}`, lookupResponse(t, "/webhooks/7", incoming), "")
	if !hook["url"].Equal(types.StringValue("https://discord.com/api/webhooks/7/fixture-only")) || !hook["application_id"].Equal(types.StringValue("10")) {
		t.Fatal("missing webhook details")
	}
	var rs fwresource.SchemaResponse
	NewWebhookResource().Schema(t.Context(), fwresource.SchemaRequest{}, &rs)
	var ds datasource.SchemaResponse
	NewWebhookDataSource().Schema(t.Context(), datasource.SchemaRequest{}, &ds)
	if !rs.Schema.Attributes["token"].IsSensitive() || !rs.Schema.Attributes["url"].IsSensitive() || !ds.Schema.Attributes["url"].IsSensitive() {
		t.Fatal("webhook credentials must be sensitive")
	}
	for _, tc := range []struct {
		source        datasource.DataSource
		config, route string
	}{
		{NewGuildWebhooksDataSource(), `{"server_id":"4"}`, "/guilds/4/webhooks"}, {NewChannelWebhooksDataSource(), `{"channel_id":"3"}`, "/channels/3/webhooks"},
	} {
		data := readDataSource(t, tc.source, tc.config, lookupResponse(t, tc.route, "["+incoming+","+follower+"]"), "")
		first := lookupRow(t, data, "webhooks", 0)
		next := lookupRow(t, data, "webhooks", 1)
		if first["url"] != nil || first["token"] != nil || strings.Contains(fmt.Sprint(data), "fixture-only") || !next["source_channel_id"].Equal(types.StringValue("5")) || !next["source_guild_icon"].Equal(types.StringValue("logo")) {
			t.Fatal("unexpected webhook lookup")
		}
	}
}

func TestChannelFollowGuards(t *testing.T) {
	for _, tc := range []struct{ response, source, problem string }{
		{`{"id":"7","type":1,"channel_id":"3"}`, "4", "not the expected channel follower"},
		{`{"id":"7","type":2,"channel_id":"3","source_channel":{"id":"8"}}`, "4", "different source"},
		{`{"id":"7","type":2,"channel_id":"3"}`, "", "source not visible"},
		{`{"id":"7","type":2,"channel_id":"3"}`, "4", ""},
	} {
		s := httptest.NewServer(lookupResponse(t, "/webhooks/7", tc.response))
		r := channelFollowResource{resourceClient{client.New(s.URL, "test", "")}}
		m := channelFollowModel{ID: types.StringValue("7"), ChannelID: nullIfEmpty(&tc.source)}
		err := r.refresh(t.Context(), &m)
		s.Close()
		if tc.problem != "" {
			if err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("expected %q, got %v", tc.problem, err)
			}
		} else if err != nil || m.SourceVisible.ValueBool() || m.ChannelID.ValueString() != "4" {
			t.Fatalf("unexpected hidden source state %v, %v", m, err)
		}
	}
}

func TestAccChannelFollow(t *testing.T) {
	exists := false
	mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /channels/4/followers":
			body := decodeObject(r)
			if len(body) != 1 || body["webhook_channel_id"] != "3" {
				t.Error("wrong target channel")
			}
			exists = true
			fmt.Fprint(w, `{"channel_id":"4","webhook_id":"7"}`)
		case "GET /webhooks/7":
			if !exists {
				w.WriteHeader(404)
				return
			}
			fmt.Fprint(w, `{"id":"7","type":2,"channel_id":"3","source_channel":{"id":"4"}}`)
		case "DELETE /webhooks/7":
			exists = false
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected follow %s %s", r.Method, r.URL)
			w.WriteHeader(400)
		}
	})
	const cfg = `
resource "discord_channel_follow" "news" {
 channel_id = "4"
 webhook_channel_id = "3"
}`
	const rn = "discord_channel_follow.news"
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "id", "7"), resource.TestCheckResourceAttr(rn, "source_visible", "true"))},
		{Config: cfg, PlanOnly: true},
		{ResourceName: rn, ImportState: true, ImportStateId: "7", ImportStateVerify: true},
	}})
	if exists {
		t.Error("expected follower to be removed")
	}
}

func TestAccWebhookV10(t *testing.T) {
	var webhook map[string]any
	mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /channels/3/webhooks":
			body := decodeObject(r)
			if body["name"] != "News" || body["avatar"] == nil {
				t.Error("unexpected webhook POST")
			}
			webhook = map[string]any{"id": "7", "guild_id": "4", "channel_id": "3", "type": 1, "name": body["name"], "avatar": "hash", "token": "fixture", "application_id": "8", "user": map[string]string{"id": "9"}}
			writeJSON(w, 200, webhook)
		case "GET /webhooks/7":
			if webhook == nil {
				w.WriteHeader(404)
				return
			}
			writeJSON(w, 200, webhook)
		case "PATCH /webhooks/7":
			body := decodeObject(r)
			if avatar, ok := body["avatar"]; !ok || avatar != nil || body["channel_id"] != "5" {
				t.Error("expected avatar reset and channel move")
			}
			webhook["avatar"] = nil
			webhook["channel_id"] = "5"
			webhook["name"] = body["name"]
			writeJSON(w, 200, webhook)
		case "DELETE /webhooks/7":
			webhook = nil
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected webhook operation %s %s", r.Method, r.URL)
			w.WriteHeader(400)
		}
	})
	cfg := func(id, image string) string {
		return fmt.Sprintf(`resource "discord_webhook" "test" {
 channel_id = %q
 name = "News"
 avatar_data_uri = %q
}`, id, image)
	}
	const rn = "discord_webhook.test"
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: cfg("3", "data:image/png;base64,QQ=="), Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(rn, "avatar_hash", "hash"), resource.TestCheckResourceAttr(rn, "user_id", "9"), resource.TestCheckResourceAttr(rn, "application_id", "8"),
		)},
		{ResourceName: rn, ImportState: true, ImportStateId: "7", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"avatar_data_uri"}},
		{Config: cfg("5", ""), Check: resource.TestCheckNoResourceAttr(rn, "avatar_hash")},
		{Config: cfg("5", ""), PlanOnly: true},
	}})
}

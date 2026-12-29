package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func TestManagedServerPatchOwnership(t *testing.T) {
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			if r.URL.Path == "/guilds/2" {
				_, _ = io.WriteString(w, `{"id":"2","owner_id":"8"}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"1","owner_id":"8","features":["NEW_CAPABILITY","BANNER","COMMUNITY","RAID_ALERTS_DISABLED"]}`)
		case "PATCH":
			writes.Add(1)
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			want := map[string]any{
				"features":       []any{"NEW_CAPABILITY", "BANNER", "COMMUNITY", "INVITES_DISABLED"},
				"afk_channel_id": nil,
				"home_header":    nil,
			}
			if !reflect.DeepEqual(body, want) {
				t.Errorf("guild PATCH = %+v, want %+v", body, want)
			}
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected method %s", r.Method)
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	r := managedServerResource{client: client.New(srv.URL, "test", "")}
	cfg := managedServerResourceModel{
		ServerID: types.StringValue("1"), OwnerID: types.StringValue("8"), InvitesDisabled: types.BoolValue(true),
		RaidAlertsDisabled: types.BoolValue(false), AfkChannelID: types.StringValue(""), HomeHeaderDataURI: types.StringValue(""),
	}
	if err := r.apply(t.Context(), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.OwnerID = types.StringValue("9")
	if err := r.apply(t.Context(), &cfg); err == nil {
		t.Fatal("attempted an unsupported ownership transfer")
	}
	cfg.OwnerID = types.StringNull()
	cfg.ServerID = types.StringValue("2")
	if err := r.apply(t.Context(), &cfg); err == nil {
		t.Fatal("overwrote a missing features array")
	}
	if err := r.apply(t.Context(), &managedServerResourceModel{ServerID: types.StringValue("1"), Community: types.BoolValue(true)}); err != nil {
		t.Fatal(err)
	}
	if writes.Load() != 1 {
		t.Fatalf("%d writes", writes.Load())
	}
}

func TestAccManagedServerFeatures(t *testing.T) {
	newMockDiscord(t)
	const rn = "discord_managed_server.features"
	const config = `
resource "discord_managed_server" "features" {
  server_id = "123"
  owner_id = "111111111111111111"
  invites_disabled = true
  raid_alerts_disabled = false
  afk_channel_id = ""
}
`
	const update = `
resource "discord_managed_server" "features" {
  server_id = "123"
  invites_disabled = false
  raid_alerts_disabled = true
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "invites_disabled", "true"),
				resource.TestCheckResourceAttr(rn, "raid_alerts_disabled", "false"),
				resource.TestCheckTypeSetElemAttr(rn, "features.*", "FUTURE_FEATURE"),
				resource.TestCheckTypeSetElemAttr(rn, "features.*", "BANNER"),
				resource.TestCheckTypeSetElemAttr(rn, "features.*", "INVITES_DISABLED"),
				resource.TestCheckResourceAttr(rn, "afk_channel_id", ""),
			)},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: update, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "invites_disabled", "false"),
				resource.TestCheckTypeSetElemAttr(rn, "features.*", "RAID_ALERTS_DISABLED"),
				resource.TestCheckTypeSetElemAttr(rn, "features.*", "FUTURE_FEATURE"),
			)},
			{ResourceName: rn, ImportState: true, ImportStateId: "123", ImportStateVerify: true},
		},
	})
}

func TestGuildLookups(t *testing.T) {
	const guild = `{"id":"11","name":"Server","owner_id":"9","features":["COMMUNITY"],"roles":[{"id":"30"}],"stickers":[{"id":"31"}],"emojis":[{"id":"32"}],"approximate_member_count":501,"approximate_presence_count":31,"incidents_data":{"raid_detected_at":"2026-01-02T03:04:05Z"},"widget_enabled":false,"premium_tier":2,"home_header":"image"}`
	const cfg = `{"server_id":"11"}`
	got := readDataSource(t, NewServerDataSource(), cfg, lookupResponse(t, "/guilds/11?with_counts=true", guild), "")
	if !got["role_ids"].Equal(stringSetValue([]string{"30"})) || !got["raid_detected_at"].Equal(types.StringValue("2026-01-02T03:04:05Z")) || !got["widget_enabled"].Equal(types.BoolValue(false)) || !got["home_header_hash"].Equal(types.StringValue("image")) || !got["premium_tier"].Equal(types.Int64Value(2)) {
		t.Fatal(got)
	}
	got = readDataSource(t, NewGuildPreviewDataSource(), cfg, lookupResponse(t, "/guilds/11/preview", guild), "")
	if !got["approximate_member_count"].Equal(types.Int64Value(501)) || !got["emoji_ids"].Equal(stringSetValue([]string{"32"})) {
		t.Fatal(got)
	}
	got = readDataSource(t, NewGuildWidgetDataSource(), cfg, lookupResponse(t, "/guilds/11/widget", `{"enabled":true,"channel_id":null}`), "")
	if !got["enabled"].Equal(types.BoolValue(true)) || !got["channel_id"].IsNull() {
		t.Fatal(got)
	}
	got = readDataSource(t, NewGuildVanityURLDataSource(), cfg, lookupResponse(t, "/guilds/11/vanity-url", `{"code":null,"uses":0}`), "")
	if !got["code"].IsNull() || !got["uses"].Equal(types.Int64Value(0)) {
		t.Fatal(got)
	}
	got = readDataSource(t, NewServersDataSource(), `{"shard":0,"with_counts":true}`, lookupResponse(t, "/users/@me/guilds?after=0&limit=200&shard=0&with_counts=true", "["+guild+"]"), "")
	if len(got["servers"].(types.List).Elements()) != 1 {
		t.Fatal(got)
	}
	for config, route := range map[string]string{cfg: "/guilds/11/regions", "{}": "/voice/regions"} {
		got = readDataSource(t, NewVoiceRegionsDataSource(), config, lookupResponse(t, route, `[{"id":"europe","name":"Europe","optimal":true}]`), "")
		if !got["regions"].(types.List).Elements()[0].(types.Object).Attributes()["optimal"].Equal(types.BoolValue(true)) {
			t.Fatal(got)
		}
	}
}

package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func TestGuildCollectionPagination(t *testing.T) {
	const base = uint64(9007199254740993)
	for name, d := range map[string]datasource.DataSource{"bans": NewBansDataSource(), "members": NewMembersDataSource()} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			h := func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/guilds/11/"+name || r.URL.Query().Get("limit") != "1000" {
					t.Errorf("wrong request %s %s", r.Method, r.URL)
				}
				after := r.URL.Query().Get("after")
				switch calls.Add(1) {
				case 1:
					if after != "" {
						t.Errorf("first page has cursor %q", after)
					}
					rows := make([]string, 1000)
					for i := range rows {
						rows[i] = fmt.Sprintf(`{"user":{"id":"%d","username":"u"},"roles":[]}`, base+uint64(i))
					}
					_, _ = io.WriteString(w, "["+strings.Join(rows, ",")+"]")
				case 2:
					if after != strconv.FormatUint(base+999, 10) {
						t.Errorf("bad after cursor %q", after)
					}
					_, _ = fmt.Fprintf(w, `[{"user":{"id":"%d","username":"end"},"reason":null,"roles":[]}]`, base+1000)
				default:
					t.Error("unexpected extra page")
					w.WriteHeader(400)
				}
			}
			result := readDataSource(t, d, `{"server_id":"11"}`, h, "")
			rows := result[name].(types.List).Elements()
			if len(rows) != 1001 || calls.Load() != 2 {
				t.Fatalf("got %d rows in %d calls", len(rows), calls.Load())
			}
			last := rows[1000].(types.Object).Attributes()
			if !last["user_id"].Equal(types.StringValue(strconv.FormatUint(base+1000, 10))) || !last["username"].Equal(types.StringValue("end")) {
				t.Fatal(last)
			}
		})
	}
}

func TestListAfterRejectsPartialResults(t *testing.T) {
	for _, second := range []string{`["99","100"]`, `["invalid"]`, `["101","101"]`, `null`, "error"} {
		t.Run(second, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch calls.Add(1) {
				case 1:
					// The largest snowflake need not be last.
					_, _ = io.WriteString(w, `["100","99"]`)
				case 2:
					if r.URL.Query().Get("after") != "100" || r.URL.Query().Get("query") != "x" {
						t.Errorf("incorrect query %v", r.URL)
					}
					if second == "error" {
						w.WriteHeader(403)
						return
					}
					_, _ = io.WriteString(w, second)
				default:
					w.WriteHeader(400)
				}
			}))
			defer srv.Close()
			values, err := listAfter(t.Context(), client.New(srv.URL, "test", ""), "/items?query=x", 2, func(s string) string { return s })
			if err == nil || values != nil || calls.Load() != 2 {
				t.Fatalf("got %q, %v in %d requests", values, err, calls.Load())
			}
		})
	}
}

func TestMemberAndUserProfiles(t *testing.T) {
	const user = `{"id":"20","username":"test","avatar":"global","accent_color":0,"public_flags":64,"primary_guild":{"identity_guild_id":"11","identity_enabled":false,"tag":"ABC"},"collectibles":{"nameplate":{"sku_id":"9007199254740993","palette":"teal"}}}`
	const member = `{"user":` + user + `,"roles":["3"],"avatar":"guild","mute":true,"flags":4,"pending":false,"avatar_decoration_data":{"asset":"art","sku_id":"123"},"communication_disabled_until":"2026-04-04T00:00:00Z"}`
	got := readDataSource(t, NewUserDataSource(), `{"user_id":"20"}`, lookupResponse(t, "/users/20", user), "")
	if !got["primary_guild_enabled"].Equal(types.BoolValue(false)) || !got["nameplate_sku_id"].Equal(types.StringValue("9007199254740993")) || !got["accent_color"].Equal(types.Int64Value(0)) || !got["avatar_hash"].Equal(types.StringValue("global")) {
		t.Fatal(got)
	}
	got = readDataSource(t, NewMemberDataSource(), `{"server_id":"11","user_id":"20"}`, lookupResponse(t, "/guilds/11/members/20", member), "")
	if !got["avatar_hash"].Equal(types.StringValue("guild")) || !got["pending"].Equal(types.BoolValue(false)) || !got["flags"].Equal(types.Int64Value(4)) || !got["avatar_decoration_asset"].Equal(types.StringValue("art")) || got["communication_disabled_until"].IsNull() {
		t.Fatal(got)
	}
	got = readDataSource(t, NewMembersDataSource(), `{"server_id":"11","query":"Test & Co"}`, lookupResponse(t, "/guilds/11/members/search?limit=1000&query=Test+%26+Co", "["+member+"]"), "")
	if len(got["members"].(types.List).Elements()) != 1 {
		t.Fatal(got)
	}
	got = readDataSource(t, NewGuildBanDataSource(), `{"server_id":"11","user_id":"20"}`, lookupResponse(t, "/guilds/11/bans/20", `{"user":`+user+`,"reason":"audit reason"}`), "")
	if !got["reason"].Equal(types.StringValue("audit reason")) {
		t.Fatal(got)
	}
}

func TestAccGuildBanAuditReason(t *testing.T) {
	newMockDiscord(t)
	var exists atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/guilds/11/bans/20" {
			t.Errorf("wrong request %v", r.URL)
			w.WriteHeader(400)
			return
		}
		switch r.Method {
		case http.MethodPut:
			if r.Header.Get("X-Audit-Log-Reason") != "policy%20%2B%20%C3%A4%3F" {
				t.Errorf("incorrect ban reason %q", r.Header.Get("X-Audit-Log-Reason"))
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) != 1 || body["delete_message_seconds"] != float64(30) {
				t.Errorf("ban payload: %+v, %v", body, err)
			}
			exists.Store(true)
			w.WriteHeader(204)
		case http.MethodGet:
			if !exists.Load() {
				w.WriteHeader(404)
				return
			}
			_, _ = io.WriteString(w, `{"user":{"id":"20"},"reason":"policy + ä?"}`)
		case http.MethodDelete:
			if r.Header.Get("X-Audit-Log-Reason") != "Default%20reason" {
				t.Error("per-ban reason leaked into deletion")
			}
			exists.Store(false)
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected method %s", r.Method)
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	t.Setenv("DISCORD_ENDPOINT", server.URL)
	t.Setenv("DISCORD_AUDIT_LOG_REASON", "Default reason")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: `resource "discord_guild_ban" "test" {
                server_id = "11"
                user_id = "20"
                reason = "policy + ä?"
                delete_message_seconds = 30
            }`},
			{ResourceName: "discord_guild_ban.test", ImportState: true, ImportStateId: "11/20", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "user_id", ImportStateVerifyIgnore: []string{"reason", "delete_message_seconds"}},
		},
	})
	if exists.Load() {
		t.Fatal("ban not removed")
	}
}

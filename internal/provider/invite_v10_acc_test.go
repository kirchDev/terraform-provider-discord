package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Keep the shared mock for role and channel lookups. The extra routes exercise
// Discord's CSV and metadata responses through the same provider factory.
func newInviteV10API(t *testing.T) *http.ServeMux {
	t.Helper()
	m := newMockDiscord(t)
	seedInviteGuild(m)
	mux := http.NewServeMux()
	mux.Handle("/", m)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("DISCORD_ENDPOINT", srv.URL)
	return mux
}

func TestAccInviteV10TargetList(t *testing.T) {
	mux := newInviteV10API(t)
	var mu sync.Mutex
	var writes []string
	var users []string
	metadata := `{"code":"club","max_age":86400,"max_uses":0,"temporary":false,"created_at":"2026-09-18T10:00:00Z"}`
	endpoint := "/channels/" + inviteChannelID + "/invites"
	mux.HandleFunc("POST "+endpoint, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		writes = append(writes, "create")
		var body struct {
			Unique     bool     `json:"unique"`
			TargetType int      `json:"target_type"`
			TargetUser string   `json:"target_user_id"`
			Users      []string `json:"target_user_ids"`
			Roles      []string `json:"role_ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		users = body.Users
		slices.Sort(users)
		if !body.Unique || body.TargetType != 1 || body.TargetUser != "555" || !slices.Equal(body.Roles, []string{inviteMinecraft}) || !slices.Equal(users, []string{"111", "222"}) {
			t.Errorf("unexpected create body %+v", body)
		}
		fmt.Fprint(w, metadata)
	})
	mux.HandleFunc("GET "+endpoint, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "["+metadata+"]")
	})
	mux.HandleFunc("GET /invites/club", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"code":"club","guild_id":%q,"channel":{"id":%q},"inviter":{"id":"888"},"flags":1,
			"expires_at":"2026-09-19T10:00:00Z","target_type":1,"target_user":{"id":"555"},"roles":[{"id":%q}]}`,
			inviteGuildID, inviteChannelID, inviteMinecraft)
	})
	mux.HandleFunc("DELETE /invites/club", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		writes = append(writes, "destroy")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /invites/club/target-users", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if len(users) == 0 {
			http.Error(w, `{"code":10129}`, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/csv")
		fmt.Fprint(w, "user_id\n"+strings.Join(users, "\n"))
	})
	mux.HandleFunc("POST /invites/club/target-users/{action}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var body struct {
			Users []string `json:"user_ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Users) == 0 || len(body.Users) > 1000 {
			t.Errorf("bulk payload %v, %v", body, err)
		}
		action := r.PathValue("action")
		writes = append(writes, action+" "+strings.Join(body.Users, ","))
		switch action {
		case "bulk-add":
			users = append(users, body.Users...)
		case "bulk-delete":
			users = slices.DeleteFunc(users, func(id string) bool { return slices.Contains(body.Users, id) })
		default:
			t.Errorf("unexpected bulk action %q", action)
		}
		w.WriteHeader(http.StatusNoContent)
	})

	const rn = "discord_invite.club"
	cfg := func(targets string) string {
		return fmt.Sprintf(`
resource "discord_invite" "club" {
  channel_id     = %q
  role_ids       = [%q]
  target_type    = 1
  target_user_id = "555"
  %s
}
`, inviteChannelID, inviteMinecraft, targets)
	}
	first := cfg(`target_user_ids = ["222", "111"]`)
	second := cfg(`target_user_ids = ["222", "333"]`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: first,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "code", "club"),
					resource.TestCheckResourceAttr(rn, "target_user_ids.#", "2"),
					resource.TestCheckResourceAttr(rn, "guild_id", inviteGuildID),
					resource.TestCheckResourceAttr(rn, "inviter_id", "888"),
					resource.TestCheckResourceAttr(rn, "flags", "1"),
					resource.TestCheckResourceAttr(rn, "created_at", "2026-09-18T10:00:00Z"),
					resource.TestCheckResourceAttr(rn, "expires_at", "2026-09-19T10:00:00Z"),
				),
			},
			{
				ResourceName: rn, ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIdentifierAttribute: "code", ImportStateIdFunc: importIDFunc(rn, "code"),
			},
			{
				Config: second,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "code", "club"),
					resource.TestCheckResourceAttr(rn, "target_user_ids.#", "2"),
					resource.TestCheckTypeSetElemAttr(rn, "target_user_ids.*", "333"),
				),
			},
			{
				PreConfig: func() { mu.Lock(); users = []string{"222", "444"}; mu.Unlock() },
				Config:    second, PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: second},
			{Config: cfg(""), Check: resource.TestCheckNoResourceAttr(rn, "target_user_ids.#")},
			{Config: second},
			{
				PreConfig: func() { mu.Lock(); users = nil; mu.Unlock() },
				Config:    second, Check: resource.TestCheckResourceAttr(rn, "target_user_ids.#", "2"),
			},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	want := []string{"create", "bulk-add 333", "bulk-delete 111", "bulk-add 333", "bulk-delete 444", "bulk-add 222,333", "destroy"}
	if !slices.Equal(writes, want) || !slices.Equal(users, []string{"222", "333"}) {
		t.Fatalf("writes = %v, want %v, users = %v", writes, want, users)
	}
}

func TestAccInviteV10SingleTarget(t *testing.T) {
	mux := newInviteV10API(t)
	var mu sync.Mutex
	var writes []string
	var assigned bool
	mux.HandleFunc("GET /invites/existing/target-users", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprint(w, "user_id\n111\n")
		if assigned {
			fmt.Fprintln(w, "222")
		}
	})
	mux.HandleFunc("/invites/existing/target-users/222", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.ContentLength != 0 {
			t.Errorf("unexpected request body for %s", r.Method)
		}
		writes = append(writes, r.Method)
		assigned = r.Method == "PUT"
		w.WriteHeader(http.StatusNoContent)
	})
	const rn = "discord_invite_target_user.test"
	const cfg = `
resource "discord_invite_target_user" "test" {
  code    = "existing"
  user_id = "222"
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.TestCheckResourceAttr(rn, "user_id", "222")},
			{
				ResourceName: rn, ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIdentifierAttribute: "user_id", ImportStateIdFunc: importIDFunc(rn, "code", "user_id"),
			},
			{
				PreConfig: func() { mu.Lock(); assigned = false; mu.Unlock() },
				Config:    cfg, PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(writes, []string{"PUT", "PUT", "DELETE"}) || assigned {
		t.Fatalf("writes = %v, assigned=%v", writes, assigned)
	}
}

func TestAccInviteV10Validation(t *testing.T) {
	m := newMockDiscord(t)
	for _, tc := range []struct{ config, message string }{
		{`target_type = 1`, "Invalid stream target"},
		{`target_type = 2`, "Invalid application target"},
		{`target_type = 3`, "must be one of"},
		{`target_user_ids = ["not-an-id"]`, "Invalid invite ID"},
		{`target_user_ids = []`, "Empty invite target list"},
		{`target_user_ids = ["111"]
  unique = false`, "Targeted invites require a unique code"},
		{`max_age = -1`, "must be between"},
		{`max_age = 604801`, "must be between"},
		{`max_uses = 101`, "must be between"},
	} {
		t.Run(tc.config, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
				Steps: []resource.TestStep{{
					Config:      fmt.Sprintf("resource \"discord_invite\" \"test\" {\n channel_id = %q\n %s\n}\n", inviteChannelID, tc.config),
					ExpectError: regexp.MustCompile(tc.message),
				}},
			})
		})
	}
	if m.invitePostCount() != 0 {
		t.Fatal("invalid configuration reached Discord")
	}
}

func TestAccInviteV10MaximumLifetime(t *testing.T) {
	m := newMockDiscord(t)
	seedInviteGuild(m)
	cfg := fmt.Sprintf(`
resource "discord_invite" "test" {
  channel_id = %q
  max_age    = 604800
}
`, inviteChannelID)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.TestCheckResourceAttr("discord_invite.test", "max_age", "604800")},
			{Config: cfg, PlanOnly: true},
		},
	})
	if m.invitePostCount() != 1 {
		t.Fatal("expected a single invite request")
	}
}

// An existing long-lived code survives refresh, planning and destroy. A
// replacement must satisfy the current documented limit before any write.
func TestAccInviteV10LegacyLifetime(t *testing.T) {
	mux := newInviteV10API(t)
	var mu sync.Mutex
	deletes := 0
	mux.HandleFunc("GET /invites/legacy", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":"legacy","channel":{"id":"123"},"max_age":2592000,"max_uses":0,"temporary":false,"created_at":"2026-09-18T10:00:00Z","roles":[]}`)
	})
	mux.HandleFunc("GET /invites/legacy/target-users", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"code":10129}`, http.StatusNotFound)
	})
	mux.HandleFunc("DELETE /invites/legacy", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		deletes++
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /channels/123/invites", func(w http.ResponseWriter, r *http.Request) {
		t.Error("attempted to replace a legacy invite")
		http.Error(w, "unexpected create", http.StatusBadRequest)
	})
	const rn = "discord_invite.legacy"
	const cfg = `
resource "discord_invite" "legacy" {
  channel_id = "123"
  max_age    = 2592000
}
`
	const omitted = `resource "discord_invite" "legacy" { channel_id = "123" }`
	invalid := regexp.MustCompile("Invalid Discord invite lifetime")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: cfg, ResourceName: rn, ImportState: true, ImportStatePersist: true,
				ImportStateId: "legacy", ImportStateVerifyIdentifierAttribute: "code",
			},
			{Config: cfg, PlanOnly: true},
			{Config: omitted, PlanOnly: true},
			{Config: strings.Replace(cfg, "2592000", "604801", 1), ExpectError: invalid},
			{Config: strings.Replace(cfg, "2592000", "2592000\n  max_uses = 3", 1), ExpectError: invalid},
			{Config: cfg, Check: resource.TestCheckResourceAttr(rn, "max_age", "2592000")},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if deletes != 1 {
		t.Fatalf("got %d revocations, want only the final destroy", deletes)
	}
}

func TestAccInviteV10ImportWithoutMetadata(t *testing.T) {
	mux := newInviteV10API(t)
	var canInspect atomic.Bool
	mux.HandleFunc("GET /invites/existing", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":"existing","channel":{"id":"123"},"guild_id":"456"}`)
	})
	for _, endpoint := range []string{"/channels/123/invites", "/guilds/456/invites", "/invites/existing/target-users"} {
		mux.HandleFunc("GET "+endpoint, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/guilds/456/invites" && canInspect.Load() {
				fmt.Fprint(w, `[{"code":"existing","max_age":86400,"max_uses":25,"temporary":false}]`)
				return
			}
			http.Error(w, `{"code":50013}`, http.StatusForbidden)
		})
	}
	mux.HandleFunc("DELETE /invites/existing", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /channels/123/invites", func(w http.ResponseWriter, r *http.Request) {
		t.Error("attempted to replace an invite with unavailable metadata")
		http.Error(w, "unexpected create", http.StatusBadRequest)
	})
	const rn = "discord_invite.existing"
	const cfg = `resource "discord_invite" "existing" { channel_id = "123" }`
	const bind = `
resource "discord_invite" "existing" {
  channel_id = "123"
  unique     = true
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: cfg, ResourceName: rn, ImportState: true, ImportStatePersist: true,
				ImportStateId: "existing", ImportStateVerifyIdentifierAttribute: "code",
			},
			{Config: cfg, PlanOnly: true},
			{
				Config:      strings.Replace(bind, "unique     = true", "temporary = false", 1),
				ExpectError: regexp.MustCompile("Cannot verify Discord invite settings"),
			},
			{Config: bind, Check: resource.TestCheckResourceAttr(rn, "code", "existing")},
			{Config: bind, PlanOnly: true},
			// Restoring the bot's permissions makes the metadata available
			// on refresh without replacing or re-importing the original link.
			{
				PreConfig:    func() { canInspect.Store(true) },
				RefreshState: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "code", "existing"),
					resource.TestCheckResourceAttr(rn, "max_age", "86400"),
					resource.TestCheckResourceAttr(rn, "max_uses", "25"),
					resource.TestCheckResourceAttr(rn, "temporary", "false"),
				),
			},
			{
				Config:   strings.Replace(bind, "unique     = true", "unique = true\n  temporary = false\n  max_age = 86400\n  max_uses = 25", 1),
				PlanOnly: true,
			},
		},
	})
}

func TestAccInviteV10DataSources(t *testing.T) {
	mux := newInviteV10API(t)
	mux.HandleFunc("GET /invites/club", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("with_counts") != "true" || q.Get("guild_scheduled_event_id") != "1234" {
			t.Errorf("unexpected query %v", q)
		}
		fmt.Fprint(w, `{"code":"club","type":0,"guild":{"id":"888"},"channel":{"id":"777"},"inviter":{"id":"666"},
			"target_type":2,"target_application":{"id":"555"},"flags":1,"roles":[{"id":"444"}],
			"approximate_member_count":80,"approximate_presence_count":31,"expires_at":"2026-09-19T10:00:00Z",
			"guild_scheduled_event":{"id":"1234","name":"Board games"}}`)
	})
	mux.HandleFunc("GET /invites/light", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("with_counts") != "false" {
			t.Errorf("unexpected query %v", r.URL.Query())
		}
		fmt.Fprint(w, `{"code":"light","type":2,"channel":null}`)
	})
	mux.HandleFunc("GET /channels/777/invites", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"code":"club","type":0,"guild_id":"888","uses":17,"max_uses":0,"max_age":86400,"temporary":false,
			"created_at":"2026-09-18T10:00:00Z","target_type":2,"target_application":{"id":"555"},"roles":[{"id":"444"}]}]`)
	})
	mux.HandleFunc("GET /guilds/888/invites", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"code":"zulu","target_type":3,"channel":null},null,{"code":"club","type":0,"channel":{"id":"777"},"roles":[]}]`)
	})
	mux.HandleFunc("GET /guilds/999/invites", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("GET /invites/club/target-users", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "user_id\r\n111111111111111111\r\n222222222222222222\r\n")
	})
	mux.HandleFunc("GET /invites/club/target-users/job-status", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":2,"total_users":2,"processed_users":2,"created_at":"2026-09-18T10:00:00Z","completed_at":"2026-09-18T10:01:00Z","error_message":null}`)
	})
	mux.HandleFunc("GET /invites/broken/target-users/job-status", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":3,"total_users":2,"processed_users":0,"error_message":"bad CSV"}`)
	})
	mux.HandleFunc("GET /invites/broken/target-users", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"code":40115,"message":"Target users file has not been processed"}`, http.StatusBadRequest)
	})
	mux.HandleFunc("GET /invites/public/target-users", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"code":10129}`, http.StatusNotFound)
	})
	mux.HandleFunc("GET /invites/public/target-users/job-status", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"code":10124}`, http.StatusNotFound)
	})
	const single = "data.discord_invite.club"
	const light = "data.discord_invite.light"
	const channel = "data.discord_channel_invites.test"
	const guild = "data.discord_guild_invites.test"
	const targets = "data.discord_invite_target_users.test"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{{
			Config: `
data "discord_invite" "club" {
  code                     = "club"
  guild_scheduled_event_id = "1234"
  with_metadata            = true
}
data "discord_invite" "light" {
  code        = "light"
  with_counts = false
}
data "discord_channel_invites" "test" { channel_id = "777" }
data "discord_guild_invites" "test" { server_id = "888" }
data "discord_guild_invites" "empty" { server_id = "999" }
data "discord_invite_target_users" "test" {
  code               = "club"
  include_job_status = true
}
data "discord_invite_target_users" "failed" {
  code               = "broken"
  include_job_status = true
}
data "discord_invite_target_users" "public" {
  code               = "public"
  include_job_status = true
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(single, "guild_id", "888"),
				resource.TestCheckResourceAttr(single, "inviter_id", "666"),
				resource.TestCheckResourceAttr(single, "uses", "17"),
				resource.TestCheckResourceAttr(single, "metadata_available", "true"),
				resource.TestCheckResourceAttr(single, "approximate_member_count", "80"),
				resource.TestCheckResourceAttr(single, "approximate_presence_count", "31"),
				resource.TestCheckResourceAttr(single, "guild_scheduled_event_name", "Board games"),
				resource.TestCheckResourceAttr(single, "target_application_id", "555"),
				resource.TestCheckResourceAttr(single, "flags", "1"),
				resource.TestCheckResourceAttr(light, "uses", "0"),
				resource.TestCheckResourceAttr(light, "metadata_available", "false"),
				resource.TestCheckNoResourceAttr(light, "channel_id"),
				resource.TestCheckNoResourceAttr(light, "approximate_member_count"),
				resource.TestCheckResourceAttr(guild, "invites.#", "2"),
				resource.TestCheckResourceAttr(guild, "invites.0.code", "club"),
				resource.TestCheckResourceAttr(guild, "invites.0.guild_id", "888"),
				resource.TestCheckResourceAttr(guild, "invites.1.code", "zulu"),
				resource.TestCheckResourceAttr(guild, "invites.1.target_type", "3"),
				resource.TestCheckNoResourceAttr(guild, "invites.0.uses"),
				resource.TestCheckNoResourceAttr(guild, "invites.1.channel_id"),
				resource.TestCheckResourceAttr("data.discord_guild_invites.empty", "invites.#", "0"),
				resource.TestCheckResourceAttr(channel, "invites.0.uses", "17"),
				resource.TestCheckResourceAttr(channel, "invites.0.max_uses", "0"),
				resource.TestCheckResourceAttr(channel, "invites.0.temporary", "false"),
				resource.TestCheckResourceAttr(channel, "invites.0.channel_id", "777"),
				resource.TestCheckResourceAttr(channel, "invites.0.url", "https://discord.gg/club"),
				resource.TestCheckTypeSetElemAttr(channel, "invites.0.role_ids.*", "444"),
				resource.TestCheckResourceAttr(targets, "user_ids.#", "2"),
				resource.TestCheckTypeSetElemAttr(targets, "user_ids.*", "222222222222222222"),
				resource.TestCheckResourceAttr(targets, "job_status", "2"),
				resource.TestCheckResourceAttr(targets, "job_total_users", "2"),
				resource.TestCheckResourceAttr(targets, "job_processed_users", "2"),
				resource.TestCheckResourceAttr(targets, "job_completed_at", "2026-09-18T10:01:00Z"),
				resource.TestCheckNoResourceAttr(targets, "job_error_message"),
				resource.TestCheckResourceAttr("data.discord_invite_target_users.failed", "job_status", "3"),
				resource.TestCheckResourceAttr("data.discord_invite_target_users.failed", "job_error_message", "bad CSV"),
				resource.TestCheckNoResourceAttr("data.discord_invite_target_users.failed", "user_ids.#"),
				resource.TestCheckResourceAttr("data.discord_invite_target_users.public", "user_ids.#", "0"),
				resource.TestCheckNoResourceAttr("data.discord_invite_target_users.public", "job_status"),
			),
		}},
	})
}

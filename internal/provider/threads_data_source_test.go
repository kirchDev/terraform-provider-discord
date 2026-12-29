package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func TestChannelLookups(t *testing.T) {
	const media = `{"id":"11","name":"media","guild_id":"7","type":16,"parent_id":"5","flags":2129936,
 "default_sort_order":1,"default_thread_rate_limit_per_user":5,"default_auto_archive_duration":10080,
 "available_tags":[{"id":"91","name":"Photos","moderated":true,"emoji_name":"📷"}],
 "default_reaction_emoji":{"emoji_id":"123"},"last_message_id":"9007199254740993"}`
	data := readDataSource(t, NewChannelDataSource(), `{"channel_id":"11"}`, lookupResponse(t, "/channels/11", media), "")
	if !data["category"].Equal(data["parent_id"]) || !data["default_reaction_emoji_id"].Equal(types.StringValue("123")) || !data["default_forum_layout"].IsNull() || !data["last_message_id"].Equal(types.StringValue("9007199254740993")) {
		t.Fatal(data)
	}
	channels := readDataSource(t, NewChannelsDataSource(), `{"server_id":"7"}`, lookupResponse(t, "/guilds/7/channels", "["+media+`,{"id":"12","type":2,"bitrate":8000,"rtc_region":"us-west","video_quality_mode":1,"user_limit":5}]`), "")
	row := lookupRow(t, channels, "channels", 0)
	for k, v := range row {
		if !v.Equal(data[k]) {
			t.Errorf("%s differs: %v vs %v", k, v, data[k])
		}
	}
	for _, flag := range []string{"is_spoiler_channel", "require_tag", "hide_media_download_options"} {
		if !row[flag].Equal(types.BoolValue(true)) {
			t.Errorf("missing flag %s", flag)
		}
	}
	if !lookupRow(t, row, "available_tags", 0)["id"].Equal(types.StringValue("91")) {
		t.Fatal(row)
	}
	voice := lookupRow(t, channels, "channels", 1)
	if !voice["bitrate"].Equal(types.Int64Value(8000)) || !voice["server_id"].Equal(types.StringValue("7")) || !voice["default_thread_rate_limit_per_user"].IsNull() {
		t.Fatal(voice)
	}
	readDataSource(t, NewChannelsDataSource(), `{"server_id":"7"}`, lookupResponse(t, "/guilds/7/channels", "null"), "expected a list")
}

func TestChannelLookupType(t *testing.T) {
	for _, tc := range []struct {
		name, kind, problem string
		want                int64
	}{
		{"text", `,"type":0`, "", 0},
		{"unknown", `,"type":99`, "", 99},
		{"missing", "", "missing or invalid channel type", 0},
		{"null", `,"type":null`, "missing or invalid channel type", 0},
		{"negative", `,"type":-2`, "missing or invalid channel type", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := `{"id":"7","guild_id":"3","name":"general","position":0,"flags":0` + tc.kind + "}"
			data := readDataSource(t, NewChannelDataSource(), `{"channel_id":"7"}`, lookupResponse(t, "/channels/7", reply), tc.problem)
			if tc.problem == "" && !data["type"].Equal(types.Int64Value(tc.want)) {
				t.Fatalf("got channel type %v, want %d", data["type"], tc.want)
			}
		})
	}
}

func TestActiveThreads(t *testing.T) {
	const response = `{"threads":[{"id":"9","parent_id":"3","owner_id":"42","flags":2,"type":11,"guild_id":"1",
 "applied_tags":["6"],"message_count":3,"total_message_sent":5,"member_count":50,
 "thread_metadata":{"archived":false,"locked":true,"auto_archive_duration":60,"create_timestamp":"2026-03-03T00:00:00Z"}},
 {"id":"8","type":12,"thread_metadata":{"invitable":true}}],
 "members":[{"id":"8","user_id":"1","join_timestamp":"2026-03-04T00:00:00Z","flags":64}]}`
	data := readDataSource(t, NewActiveThreadsDataSource(), `{"server_id":"1"}`, lookupResponse(t, "/guilds/1/threads/active", response), "")
	post := lookupRow(t, data, "threads", 0)
	member := lookupRow(t, data, "threads", 1)
	if !post["locked"].Equal(types.BoolValue(true)) || !post["pinned"].Equal(types.BoolValue(true)) || !post["bot_member_flags"].IsNull() || !post["invitable"].IsNull() || !post["applied_tags"].Equal(stringSetValue([]string{"6"})) || !member["bot_member_flags"].Equal(types.Int64Value(64)) || !member["invitable"].Equal(types.BoolValue(true)) {
		t.Fatal(data)
	}
}

func TestArchivedThreads(t *testing.T) {
	const timestamp = "2026-06-03T00:00:00.123+00:00"
	for _, tc := range []struct{ visibility, path, before string }{
		{"public", "/channels/3/threads/archived/public", timestamp},
		{"private", "/channels/3/threads/archived/private", timestamp},
		{"joined_private", "/channels/3/users/@me/threads/archived/private", "9007199254740995"},
	} {
		t.Run(tc.visibility, func(t *testing.T) {
			calls := 0
			data := readDataSource(t, NewArchivedThreadsDataSource(), fmt.Sprintf(`{"channel_id":"3","visibility":%q}`, tc.visibility), func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "GET" || r.URL.Path != tc.path || r.URL.Query().Get("limit") != "100" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				switch r.URL.Query().Get("before") {
				case "":
					fmt.Fprintf(w, `{"threads":[{"id":"9007199254740995","thread_metadata":{"archive_timestamp":%q}}],"members":[],"has_more":true}`, timestamp)
				case tc.before:
					fmt.Fprint(w, `{"threads":[{"id":"9007199254740994","thread_metadata":{"archive_timestamp":"2026-06-02T00:00:00Z"}}],"members":[],"has_more":false}`)
				default:
					t.Errorf("unexpected cursor %s", r.URL)
					w.WriteHeader(400)
				}
			}, "")
			if calls != 2 || !lookupRow(t, data, "threads", 1)["id"].Equal(types.StringValue("9007199254740994")) {
				t.Fatal(data)
			}
		})
	}
	for _, tc := range []struct{ page, want string }{
		{`{"threads":[],"has_more":true}`, "incomplete page"}, {`{"threads":[]}`, "incomplete page"},
		{`{"threads":[{"id":"4"}],"has_more":true}`, "timestamp"},
		{`{"threads":[{"id":"4","thread_metadata":{"archive_timestamp":"2026-01-01T00:00:00Z"}}],"has_more":true}`, "duplicate ID"},
	} {
		readDataSource(t, NewArchivedThreadsDataSource(), `{"channel_id":"3"}`, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, tc.page) }, tc.want)
	}
}

func TestThreadMembers(t *testing.T) {
	row := func(i int) string {
		return fmt.Sprintf(`{"id":"3","user_id":"%d","flags":64,"join_timestamp":"2026-06-01T00:00:00Z","member":{"user":{"id":"%d","username":"member"},"nick":"M","flags":8}}`, i, i)
	}
	data := readDataSource(t, NewThreadMemberDataSource(), `{"thread_id":"3","user_id":"7"}`, lookupResponse(t, "/channels/3/thread-members/7?with_member=true", row(7)), "")
	if !data["member_flags"].Equal(types.Int64Value(8)) || !data["flags"].Equal(types.Int64Value(64)) || !data["nick"].Equal(types.StringValue("M")) {
		t.Fatal(data)
	}
	rows := make([]string, 100)
	for i := range rows {
		rows[i] = row(i + 1)
	}
	list := readDataSource(t, NewThreadMembersDataSource(), `{"thread_id":"3"}`, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("after") {
			lookupResponse(t, "/channels/3/thread-members?after=100&limit=100&with_member=true", "["+row(101)+"]")(w, r)
			return
		}
		lookupResponse(t, "/channels/3/thread-members?limit=100&with_member=true", "["+strings.Join(rows, ",")+"]")(w, r)
	}, "")
	if !lookupRow(t, list, "members", 100)["user_id"].Equal(types.StringValue("101")) {
		t.Fatal("missing second page")
	}
	readDataSource(t, NewThreadMemberDataSource(), `{"thread_id":"3","user_id":"7"}`, lookupResponse(t, "/channels/3/thread-members/7?with_member=true", row(9)), "different user")
}

func TestThreadMemberBotSwitch(t *testing.T) {
	s := httptest.NewServer(lookupResponse(t, "/users/@me", `{"id":"5"}`))
	defer s.Close()
	r := threadMemberResource{resourceClient{client.New(s.URL, "test", "")}}
	m := threadMemberModel{ThreadID: types.StringValue("3"), UserID: types.StringValue("@me"), ResolvedUserID: types.StringValue("4")}
	if err := r.resolve(t.Context(), &m); err == nil || !strings.Contains(err.Error(), "configured bot token") {
		t.Fatalf("expected identity error: %v", err)
	}
	assertResourceValidation(t, "thread_member", `{"thread_id":"4","user_id":"@other"}`, "Invalid Discord ID")
}

func TestAccThreadMember(t *testing.T) {
	for _, user := range []string{"7", "@me"} {
		t.Run(user, func(t *testing.T) {
			joined := false
			mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /users/@me":
					fmt.Fprint(w, `{"id":"7"}`)
				case "PUT /channels/3/thread-members/" + user:
					joined = true
					w.WriteHeader(204)
				case "GET /channels/3/thread-members/7":
					if !joined {
						w.WriteHeader(404)
						return
					}
					fmt.Fprint(w, `{"id":"3","user_id":"7","flags":32,"join_timestamp":"2026-01-01T00:00:00Z"}`)
				case "DELETE /channels/3/thread-members/" + user:
					joined = false
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL)
					w.WriteHeader(400)
				}
			})
			cfg := fmt.Sprintf(`
resource "discord_thread_member" "test" {
 thread_id = "3"
 user_id = %q
}
`, user)
			const rn = "discord_thread_member.test"
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
				{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "resolved_user_id", "7"), resource.TestCheckResourceAttr(rn, "flags", "32"))},
				{Config: cfg, PlanOnly: true},
				{ResourceName: rn, ImportState: true, ImportStateId: "3/" + user, ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "user_id"},
			}})
			if joined {
				t.Fatal("membership not removed")
			}
		})
	}
}

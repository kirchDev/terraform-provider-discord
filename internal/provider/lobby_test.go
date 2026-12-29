package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tftest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestLobbyValidation(t *testing.T) {
	for _, n := range []int{4, 5, 604800, 604801} {
		want := ""
		if n < 5 || n > 604800 {
			want = "must be between"
		}
		assertResourceValidation(t, "lobby", fmt.Sprintf(`{"application_id":"30","idle_timeout_seconds":%d}`, n), want)
	}
	for _, n := range []int{999, 1000} {
		want := ""
		if n == 1000 {
			want = "metadata too large"
		}
		assertResourceValidation(t, "lobby", fmt.Sprintf(`{"application_id":"30","metadata":{"k":%q}}`, strings.Repeat("ü", n)), want)
	}
	assertResourceValidation(t, "lobby_member", `{"lobby_id":"7","user_id":"2","metadata":{"name":null}}`, "Invalid lobby metadata")
	assertResourceValidation(t, "lobby_member", fmt.Sprintf(`{"lobby_id":"7","user_id":"2","additional_name":%q}`, strings.Repeat("x", 81)), "Invalid string length")
}

const lobbyFixture = `{"id":"7","application_id":"30","metadata":{"game":"secret"},"linked_channel":{"id":"9"},"members":[{"id":"2","flags":1,"additional_name":"secret","metadata":{"team":"green"}}]}`

func TestLobbyDataSource(t *testing.T) {
	data := readDataSource(t, NewLobbyDataSource(), `{"lobby_id":"7"}`, func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/applications/@me" {
			fmt.Fprint(w, `{"id":"30"}`)
			return
		}
		lookupResponse(t, "/lobbies/7", lobbyFixture)(w, q)
	}, "")
	if !data["members"].IsNull() || !data["metadata"].IsNull() {
		t.Fatal("members or metadata stored without opt-in")
	}
	for _, include := range []bool{false, true} {
		data := readDataSource(t, NewLobbyDataSource(), fmt.Sprintf(`{"lobby_id":"7","include_members":true,"include_metadata":%t}`, include), func(w http.ResponseWriter, q *http.Request) {
			if q.URL.Path == "/applications/@me" {
				fmt.Fprint(w, `{"id":"30"}`)
				return
			}
			lookupResponse(t, "/lobbies/7", lobbyFixture)(w, q)
		}, "")
		row := lookupRow(t, data, "members", 0)
		if !row["can_link_lobby"].Equal(types.BoolValue(true)) || !data["linked_channel_id"].Equal(types.StringValue("9")) || strings.Contains(fmt.Sprint(data), "secret") != include || row["metadata"].IsNull() == include {
			t.Errorf("lobby projection %v", data)
		}
	}
}

func TestLobbyReadSafety(t *testing.T) {
	for _, tc := range []struct {
		name               string
		botCode, lobbyCode int
		data               string
		missing, problem   bool
	}{
		{"expired", 200, 404, `{"code":10031}`, true, false},
		{"ambiguous 404", 200, 404, `{}`, false, true},
		{"different 404", 200, 404, `{"code":10002}`, false, true},
		{"wrong status", 200, 403, `{"code":10031}`, false, true},
		{"user removed", 200, 200, `{"id":"7","application_id":"30","members":[]}`, true, false},
		{"access lost", 200, 403, `{}`, false, true},
		{"wrong lobby", 200, 200, strings.Replace(lobbyFixture, `"7"`, `"8"`, 1), false, true},
		{"wrong app", 200, 200, strings.Replace(lobbyFixture, `"30"`, `"31"`, 1), false, true},
		{"bot lookup missing", 404, 200, lobbyFixture, false, true},
		{"incomplete", 200, 200, `{"id":"7","application_id":"30"}`, false, true},
		{"present", 200, 200, lobbyFixture, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewLobbyMemberResource()
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "GET /applications/@me":
					w.WriteHeader(tc.botCode)
					fmt.Fprint(w, `{"id":"30"}`)
				case "GET /lobbies/7":
					w.WriteHeader(tc.lobbyCode)
					fmt.Fprint(w, tc.data)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			state := resourceState(t, r, `{"id":"7/2","lobby_id":"7","application_id":"30","user_id":"2"}`)
			resp := resource.ReadResponse{State: state}
			r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
			if resp.Diagnostics.HasError() != tc.problem || resp.State.Raw.IsNull() != tc.missing || tc.problem && !resp.State.Raw.Equal(state.Raw) {
				t.Fatalf("read: %v, %v", resp.State.Raw, resp.Diagnostics)
			}
			if tc.problem || tc.missing {
				deleted := resource.DeleteResponse{State: state}
				r.Delete(t.Context(), resource.DeleteRequest{State: state}, &deleted)
				if deleted.Diagnostics.HasError() != tc.problem {
					t.Errorf("delete: %v", deleted.Diagnostics)
				}
			}
		})
	}
}

func TestLobbyMemberPreservesFlags(t *testing.T) {
	const ok = `{"id":"2","flags":0,"metadata":{"team":"green"},"additional_name":"new"}`
	for _, tc := range []struct {
		name, flags, response string
		wantPuts              int32
		wantErr               string
	}{
		{"zero", "0", ok, 1, ""},
		{"missing", "null", "", 0, "cannot safely edit"},
		{"elevated", "1", "", 0, "cannot safely edit"},
		{"unknown", "2", "", 0, "cannot safely edit"},
		{"combined", "3", "", 0, "cannot safely edit"},
		{"unexpected privilege", "0", strings.Replace(ok, `"flags":0`, `"flags":1`, 1), 1, "unexpected lobby member flags"},
		{"missing after update", "0", strings.Replace(ok, `"flags":0,`, "", 1), 1, "unexpected lobby member flags"},
		{"metadata lost", "0", strings.Replace(ok, `"metadata":{"team":"green"},`, "", 1), 1, "unexpected lobby member metadata"},
		{"name lost", "0", strings.Replace(ok, `"new"`, `null`, 1), 1, "unexpected lobby member metadata"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var puts atomic.Int32
			r := NewLobbyMemberResource().(*lobbyMemberResource)
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "GET /applications/@me":
					fmt.Fprint(w, `{"id":"30"}`)
				case "GET /lobbies/7":
					fmt.Fprint(w, strings.Replace(lobbyFixture, `"flags":1`, `"flags":`+tc.flags, 1))
				case "PUT /lobbies/7/members/2":
					puts.Add(1)
					var body map[string]any
					if err := json.NewDecoder(q.Body).Decode(&body); err != nil || len(body) != 2 || body["additional_name"] != "new" || fmt.Sprint(body["metadata"]) != "map[team:green]" {
						t.Errorf("member request %v", body)
					}
					fmt.Fprint(w, tc.response)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			// A no-op adoption must be possible even with missing flags.
			m := lobbyMemberModel{LobbyID: types.StringValue("7"), ApplicationID: types.StringValue("30"), UserID: types.StringValue("2"), Name: types.StringValue("secret"), Metadata: types.MapNull(types.StringType)}
			if err := r.put(t.Context(), &m, nil); err != nil || puts.Load() != 0 || m.Flags.IsNull() != (tc.flags == "null") || m.CanLink.ValueBool() != (tc.flags == "1" || tc.flags == "3") {
				t.Fatalf("adoption %v / %v", m, err)
			}
			// Stale state must never grant or revoke a privilege.
			prior := m
			m.Name = types.StringValue("new")
			m.Metadata = types.MapNull(types.StringType)
			m.Flags = types.Int64Value(1)
			err := r.put(t.Context(), &m, &prior)
			if (tc.wantErr == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.wantErr) || puts.Load() != tc.wantPuts {
				t.Errorf("flags %s: %v (PUTs %d)", tc.flags, err, puts.Load())
			}
		})
	}
}

func TestLobbyMissing(t *testing.T) {
	for _, tc := range []struct {
		status      int
		discordCode int
		missing     bool
	}{{404, 10031, true}, {404, 0, false}, {404, 10002, false}, {403, 10031, false}} {
		r := NewLobbyResource()
		mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
			if q.URL.Path == "/applications/@me" {
				fmt.Fprint(w, `{"id":"30"}`)
				return
			}
			if q.Method != "GET" || q.URL.Path != "/lobbies/7" {
				t.Errorf("unexpected request %s %s", q.Method, q.URL)
			}
			w.WriteHeader(tc.status)
			fmt.Fprintf(w, `{"code":%d}`, tc.discordCode)
		})
		state := resourceState(t, r, `{"id":"7","application_id":"30"}`)
		read := resource.ReadResponse{State: state}
		r.Read(t.Context(), resource.ReadRequest{State: state}, &read)
		del := resource.DeleteResponse{State: state}
		r.Delete(t.Context(), resource.DeleteRequest{State: state}, &del)
		if read.Diagnostics.HasError() == tc.missing || read.State.Raw.IsNull() != tc.missing || del.Diagnostics.HasError() == tc.missing {
			t.Errorf("%d/%d: %v, %v", tc.status, tc.discordCode, read.Diagnostics, del.Diagnostics)
		}
	}
}

func TestAccLobbyAndMember(t *testing.T) {
	var posts, patches, puts, removals, deletes atomic.Int32
	var lobby map[string]any
	external := map[string]any{"id": "88", "flags": 1}
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		jsonBody := func() map[string]any {
			var body map[string]any
			if err := json.NewDecoder(q.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			return body
		}
		switch q.Method + " " + q.URL.Path {
		case "GET /applications/@me":
			fmt.Fprint(w, `{"id":"30"}`)
			return
		case "POST /lobbies":
			body := jsonBody()
			if posts.Add(1) != 1 || len(body) != 2 || body["idle_timeout_seconds"] != float64(604800) || body["metadata"] == nil {
				t.Errorf("unexpected create %v", body)
			}
			lobby = map[string]any{"id": "7", "application_id": "30", "members": []any{external}, "metadata": body["metadata"]}
		case "GET /lobbies/7":
			if lobby == nil {
				w.WriteHeader(404)
				fmt.Fprint(w, `{"code":10031}`)
				return
			}
		case "PATCH /lobbies/7":
			body := jsonBody()
			_, hasMetadata := body["metadata"]
			if patches.Add(1) != 1 || len(body) != 2 || !hasMetadata || body["metadata"] != nil || body["idle_timeout_seconds"] != float64(3600) {
				t.Errorf("unexpected lobby update %v", body)
			}
			lobby["metadata"] = nil
		case "PUT /lobbies/7/members/2":
			body := jsonBody()
			n := puts.Add(1)
			name, changed := body["additional_name"]
			if !changed || len(body) != 2 || n == 1 && name != "Explorer" || n == 2 && name != nil || n > 2 {
				t.Errorf("member request %v", body)
			}
			body["id"] = "2"
			body["flags"] = 0
			lobby["members"] = []any{external, body}
			_ = json.NewEncoder(w).Encode(body)
			return
		case "DELETE /lobbies/7/members/2":
			removals.Add(1)
			lobby["members"] = []any{external}
			w.WriteHeader(204)
			return
		case "DELETE /lobbies/7":
			if removals.Load() != 1 || len(lobby["members"].([]any)) != 1 {
				t.Error("membership ordering or ownership error")
			}
			deletes.Add(1)
			lobby = nil
			w.WriteHeader(204)
			return
		default:
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(lobby)
	})
	const first = `
resource "discord_lobby" "world" {
 application_id = "30"
 metadata = { topic = "World" }
 idle_timeout_seconds = 604800
}
resource "discord_lobby_member" "player" {
 lobby_id = discord_lobby.world.id
 user_id = "2"
 additional_name = "Explorer"
 metadata = { team = "green" }
}`
	updated := strings.NewReplacer(`{ topic = "World" }`, "{}", "604800", "3600", `"Explorer"`, `""`, `{ team = "green" }`, "{}").Replace(first)
	const l = "discord_lobby.world"
	const person = "discord_lobby_member.player"
	tftest.Test(t, tftest.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []tftest.TestStep{
		{Config: first, Check: tftest.ComposeTestCheckFunc(tftest.TestCheckResourceAttr(l, "id", "7"), tftest.TestCheckResourceAttr(person, "id", "7/2"))},
		{Config: first, PlanOnly: true},
		{ResourceName: l, ImportState: true, ImportStateId: "7", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"idle_timeout_seconds"}},
		{ResourceName: person, ImportState: true, ImportStateId: "7/2", ImportStateVerify: true},
		{Config: updated, Check: tftest.ComposeTestCheckFunc(tftest.TestCheckResourceAttr(l, "metadata.%", "0"), tftest.TestCheckResourceAttr(person, "additional_name", ""))},
		{Config: updated, PlanOnly: true},
	}})
	if posts.Load() != 1 || patches.Load() != 1 || puts.Load() != 2 || deletes.Load() != 1 || removals.Load() != 1 {
		t.Errorf("calls %d %d %d %d %d", posts.Load(), patches.Load(), puts.Load(), deletes.Load(), removals.Load())
	}
}

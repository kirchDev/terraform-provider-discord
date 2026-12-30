package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestGuildBotProfileIdentity(t *testing.T) {
	r := NewGuildBotProfileResource()
	mockResource(t, r, lookupResponse(t, "/users/@me", `{"id":"7"}`))
	prior := resourceState(t, r, `{"server_id":"3","user_id":"6"}`)
	cfg := resourceState(t, r, `{"server_id":"3","bio":"new"}`)
	resp := fwresource.UpdateResponse{State: prior}
	r.Update(t.Context(), fwresource.UpdateRequest{State: prior, Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg)}, &resp)
	if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) || !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), "configured bot token") {
		t.Fatalf("expected identity error: %v", resp.Diagnostics)
	}
	assertResourceValidation(t, "guild_bot_profile", `{"server_id":"3","bio":"`+strings.Repeat("X", 301)+`"}`, "Invalid string length")
	assertResourceValidation(t, "guild_bot_profile", `{"server_id":"3","avatar_data_uri":"bad"}`, "Invalid application image")
}

func TestVoiceState(t *testing.T) {
	const reply = `{"guild_id":"3","user_id":"7","channel_id":"4","session_id":"fixture-only","self_mute":true,"self_deaf":false,"suppress":true,"request_to_speak_timestamp":"2026-03-01T10:00:00Z"}`
	for _, user := range []string{"7", "@me"} {
		data := readDataSource(t, NewVoiceStateDataSource(), fmt.Sprintf(`{"server_id":"3","user_id":%q}`, user), lookupResponse(t, "/guilds/3/voice-states/"+user, reply), "")
		if strings.Contains(fmt.Sprint(data), "fixture-only") || !data["self_mute"].Equal(types.BoolValue(true)) || !data["self_stream"].IsNull() || !data["resolved_user_id"].Equal(types.StringValue("7")) {
			t.Fatal("unexpected voice state")
		}
	}
	readDataSource(t, NewVoiceStateDataSource(), `{"server_id":"3","user_id":"8"}`, lookupResponse(t, "/guilds/3/voice-states/8", reply), "unexpected voice state identity")
}

func TestAccGuildBotProfile(t *testing.T) {
	member := map[string]any{"user": map[string]string{"id": "7"}, "avatar": "before", "banner": "keep", "nick": "Stay"}
	writes := 0
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /users/@me":
			fmt.Fprint(w, `{"id":"7"}`)
		case "GET /guilds/3/members/7":
			writeJSON(w, 200, member)
		case "PATCH /guilds/3/members/@me":
			writes++
			body := decodeObject(q)
			switch writes {
			case 1:
				if len(body) != 2 || body["avatar"] != "data:image/png;base64,QQ==" || body["bio"] != "Hello" {
					t.Errorf("unexpected profile PATCH %v", body)
				}
				member["avatar"] = "new"
			case 2:
				if _, ok := body["avatar"]; !ok || len(body) != 1 || body["avatar"] != nil {
					t.Errorf("expected explicit avatar reset %v", body)
				}
				member["avatar"] = nil
			default:
				t.Error("unexpected profile write")
			}
			writeJSON(w, 200, member)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	config := func(avatar string) string {
		return fmt.Sprintf(`resource "discord_guild_bot_profile" "bot" {
 server_id = "3"
 bio = "Hello"
 avatar_data_uri = %q
}`, avatar)
	}
	const rn = "discord_guild_bot_profile.bot"
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: config("data:image/png;base64,QQ=="), Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "user_id", "7"), resource.TestCheckResourceAttr(rn, "avatar_hash", "new"), resource.TestCheckResourceAttr(rn, "banner_hash", "keep"))},
		{ResourceName: rn, ImportState: true, ImportStateId: "3", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "server_id", ImportStateVerifyIgnore: []string{"avatar_data_uri", "bio"}},
		{Config: config(""), Check: resource.TestCheckNoResourceAttr(rn, "avatar_hash")},
		{Config: config(""), PlanOnly: true},
	}})
	if writes != 2 {
		t.Errorf("unexpected profile writes %d", writes)
	}
}

func TestAccGuildMemberFlags(t *testing.T) {
	const other = 1<<20 | 2
	flags := other
	writes := 0
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path != "/guilds/3/members/7" {
			t.Errorf("wrong member path %s", q.URL)
			w.WriteHeader(400)
			return
		}
		switch q.Method {
		case "GET":
		case "PATCH":
			writes++
			body := decodeObject(q)
			if len(body) != 1 || body["flags"] == nil {
				t.Errorf("unexpected member patch %v", body)
				w.WriteHeader(400)
				return
			}
			flags = int(body["flags"].(float64))
			if flags&other != other {
				t.Errorf("lost another flag: %d", flags)
			}
		default:
			t.Errorf("unexpected member method %s", q.Method)
			w.WriteHeader(400)
			return
		}
		fmt.Fprintf(w, `{"user":{"id":"7"},"flags":%d}`, flags)
	})
	config := func(exempt bool) string {
		return fmt.Sprintf(`resource "discord_member_flags" "member" {
 server_id = "3"
 user_id = "7"
 bypasses_verification = %t
}`, exempt)
	}
	const rn = "discord_member_flags.member"
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: config(false), Check: resource.TestCheckResourceAttr(rn, "flags", fmt.Sprint(other))},
		{Config: config(true), Check: resource.TestCheckResourceAttr(rn, "flags", fmt.Sprint(other|4))},
		{ResourceName: rn, ImportState: true, ImportStateId: "3/7", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "user_id"},
		{Config: config(true), PlanOnly: true},
	}})
	if writes != 2 || flags != other {
		t.Errorf("destroy left flags %d after %d writes", flags, writes)
	}
}

func TestMemberFlagsMissing(t *testing.T) {
	assertReadStatus(t, NewMemberFlagsResource, `{"server_id":"3","user_id":"7"}`, "/guilds/3/members/7")
	r := NewMemberFlagsResource()
	mockResource(t, r, lookupResponse(t, "/guilds/3/members/7", `{"user":{"id":"7"}}`))
	plan := resourceState(t, r, `{"server_id":"3","user_id":"7","bypasses_verification":true}`)
	resp := fwresource.CreateResponse{State: resourceState(t, r, "null")}
	r.Create(t.Context(), fwresource.CreateRequest{Plan: tfsdk.Plan(plan)}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("missing flags must prevent overwriting unobserved values")
	}
}

func TestMemberNicknameRouting(t *testing.T) {
	for _, tc := range []struct{ id, endpoint string }{{"7", "@me"}, {"8", "8"}} {
		r := NewMemberNicknameResource().(*memberNicknameResource)
		mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
			if q.URL.Path == "/users/@me" {
				fmt.Fprint(w, `{"id":"7"}`)
				return
			}
			if q.URL.Path != "/guilds/3/members/"+tc.endpoint || q.Method != "PATCH" {
				t.Errorf("unexpected route %s %s", q.Method, q.URL)
				w.WriteHeader(400)
				return
			}
			if v, ok := decodeObject(q)["nick"]; !ok || v != nil {
				t.Error("empty nickname must be cleared")
			}
			w.WriteHeader(200)
		})
		m := memberNicknameResourceModel{ServerID: types.StringValue("3"), UserID: types.StringValue(tc.id), Nick: types.StringValue("")}
		if err := r.apply(t.Context(), &m); err != nil {
			t.Fatal(err)
		}
	}
}

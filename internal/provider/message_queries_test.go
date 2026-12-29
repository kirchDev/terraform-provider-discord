package provider

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestMessageLookups(t *testing.T) {
	const fixture = `{"id":"7","channel_id":"3","author":{"id":"4"},"type":19,"flags":4096,"pinned":true,"content":"private fixture","embeds":[{"title":"private fixture"}],"components":[{"type":10,"content":"private fixture"}],"attachments":[{"id":"42","filename":"private fixture","flags":8,"url":"https://example.org/signed-link"}],"reactions":[{"emoji":{"name":"⭐"},"me":true,"count":3,"count_details":{"normal":2,"burst":1}}],"message_reference":{"type":0,"message_id":"9","channel_id":"3"},"poll":{"question":{"text":"private fixture"}}}`
	reply := lookupResponse(t, "/channels/3/messages/7", fixture)
	result := readDataSource(t, NewMessageDataSource(), `{"channel_id":"3","message_id":"7"}`, reply, "")
	if strings.Contains(fmt.Sprint(result), "private fixture") || !result["embeds_json"].IsNull() || !result["content"].IsNull() || !result["attachments"].IsNull() || !result["reference_message_id"].Equal(types.StringValue("9")) || !lookupRow(t, result, "reactions", 0)["burst"].Equal(types.Int64Value(1)) {
		t.Fatal("unexpected message metadata")
	}
	result = readDataSource(t, NewMessageDataSource(), `{"channel_id":"3","message_id":"7","include_content":true}`, reply, "")
	if strings.Contains(fmt.Sprint(result), "signed-link") || !lookupRow(t, result, "attachments", 0)["is_spoiler"].Equal(types.BoolValue(true)) {
		t.Error("wrong attachment data")
	}
	for _, key := range []string{"content", "components_json", "embeds_json", "poll_json"} {
		if !strings.Contains(result[key].(types.String).ValueString(), "private fixture") {
			t.Errorf("missing %s", key)
		}
	}
	window := readDataSource(t, NewMessagesDataSource(), `{"channel_id":"3","before":"8","limit":1}`, lookupResponse(t, "/channels/3/messages?before=8&limit=1", "["+fixture+"]"), "")
	if strings.Contains(fmt.Sprint(window), "private fixture") || !lookupRow(t, window, "messages", 0)["suppress_notifications"].Equal(types.BoolValue(true)) {
		t.Error("unexpected message window")
	}
	readDataSource(t, NewMessagesDataSource(), `{"channel_id":"3","before":"8","around":"9"}`, lookupResponse(t, "/never", ""), "use only one")
	readDataSource(t, NewMessagesDataSource(), `{"channel_id":"3"}`, lookupResponse(t, "/channels/3/messages", `[{"id":"3","channel_id":"5"}]`), "unexpected message")
}

func TestMessageUserPagination(t *testing.T) {
	for _, test := range []struct {
		name, cfg, route string
		source           datasource.DataSource
	}{
		{"users", `{"channel_id":"3","message_id":"7","emoji":"wave:4","type":1}`, "/channels/3/messages/7/reactions/wave%3A4", NewMessageReactionUsersDataSource()},
		{"voters", `{"channel_id":"3","message_id":"7","answer_id":1}`, "/channels/3/polls/7/answers/1", NewPollAnswerVotersDataSource()},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			result := readDataSource(t, test.source, test.cfg, func(w http.ResponseWriter, q *http.Request) {
				calls++
				if q.URL.EscapedPath() != test.route || q.URL.Query().Get("limit") != "100" || test.name == "users" && q.URL.Query().Get("type") != "1" {
					t.Errorf("unexpected request %s", q.URL)
				}
				users := make([]map[string]string, 0)
				switch q.URL.Query().Get("after") {
				case "":
					for i := 1; i <= 100; i++ {
						users = append(users, map[string]string{"id": fmt.Sprint(i), "username": "not retained"})
					}
				case "100":
					users = append(users, map[string]string{"id": "101"})
				default:
					t.Errorf("bad page %s", q.URL)
					w.WriteHeader(400)
					return
				}
				if test.name == "voters" {
					writeJSON(w, 200, map[string]any{"users": users})
				} else {
					writeJSON(w, 200, users)
				}
			}, "")
			if calls != 2 || len(result["user_ids"].(types.Set).Elements()) != 101 || strings.Contains(fmt.Sprint(result), "not retained") {
				t.Fatalf("bad page count or user projection, calls %d", calls)
			}
		})
	}
}

func TestMessageReactionIdentity(t *testing.T) {
	assertResourceValidation(t, "message_reaction", `{"channel_id":"3","message_id":"7","emoji":"bad/name"}`, "Invalid reaction emoji")
	assertResourceValidation(t, "message_reaction", `{"channel_id":"3","message_id":"7","emoji":"wave:88"}`, "")
	for _, user := range []string{"2", "6"} {
		r := NewMessageReactionResource()
		mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
			switch q.Method + " " + q.URL.Path {
			case "GET /users/@me":
				fmt.Fprint(w, `{"id":"2"}`)
			case "GET /channels/3/messages/7":
				fmt.Fprint(w, `{"id":"7","channel_id":"3","reactions":[{"emoji":{"name":"⭐"},"me":false,"me_burst":true}]}`)
			default:
				t.Errorf("unexpected %s %s", q.Method, q.URL)
				w.WriteHeader(400)
			}
		})
		state := resourceState(t, r, fmt.Sprintf(`{"channel_id":"3","message_id":"7","emoji":"⭐","bot_user_id":%q}`, user))
		resp := fwresource.ReadResponse{State: state}
		r.Read(t.Context(), fwresource.ReadRequest{State: state}, &resp)
		if user == "2" {
			if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
				t.Fatal("super reaction counted as normal")
			}
		} else {
			if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(state.Raw) {
				t.Fatal("expected bot identity error")
			}
			del := fwresource.DeleteResponse{State: state}
			r.Delete(t.Context(), fwresource.DeleteRequest{State: state}, &del)
			if !del.Diagnostics.HasError() {
				t.Fatal("other bot could remove a reaction")
			}
		}
	}
}

func TestAccMessageReaction(t *testing.T) {
	for _, test := range []struct{ emoji, encoded, remote string }{
		{"wave:42", "wave%3A42", `{"id":"42","name":"renamed"}`},
		{"⭐️", "%E2%AD%90%EF%B8%8F", `{"name":"⭐","id":null}`},
	} {
		t.Run(test.encoded, func(t *testing.T) {
			var writes []string
			path := "/channels/3/messages/7/reactions/" + test.encoded + "/@me"
			mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.RequestURI() {
				case "GET /users/@me":
					fmt.Fprint(w, `{"id":"2"}`)
				case "GET /channels/3/messages/7":
					fmt.Fprintf(w, `{"id":"7","channel_id":"3","reactions":[{"emoji":%s,"me":true,"count":4}]}`, test.remote)
				case "PUT " + path, "DELETE " + path:
					writes = append(writes, q.Method)
					if q.ContentLength > 0 {
						t.Error("reaction endpoint received a request body")
					}
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			const rn = "discord_message_reaction.example"
			cfg := fmt.Sprintf(`resource "discord_message_reaction" "example" {
 channel_id = "3"
 message_id = "7"
 emoji = %q
}`, test.emoji)
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
				{Config: cfg, Check: resource.TestCheckResourceAttr(rn, "bot_user_id", "2")},
				{Config: cfg, ResourceName: rn, ImportState: true, ImportStateId: "3/7/" + test.emoji, ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "emoji"},
				{Config: cfg, PlanOnly: true},
			}})
			if !slices.Equal(writes, []string{"PUT", "DELETE"}) {
				t.Fatal(writes)
			}
		})
	}
}

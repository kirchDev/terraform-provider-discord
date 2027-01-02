package provider

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccForumPostMessageLifecycle(t *testing.T) {
	const protected = 1 << 18
	var thread, message map[string]any
	var writes []string
	meta := map[string]any{"archived": false, "locked": false, "auto_archive_duration": 1440}
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /users/@me":
			fmt.Fprint(w, `{"id":"2"}`)
		case "GET /channels/3":
			fmt.Fprint(w, `{"id":"3","type":16}`)
		case "POST /channels/3/threads":
			writes = append(writes, "post")
			body := decodeObject(q)
			msg, ok := body["message"].(map[string]any)
			if !ok || msg["content"] != "@everyone" || body["name"] != "Rules" || !reflect.DeepEqual(body["applied_tags"], []any{"4"}) {
				t.Errorf("bad forum create %v", body)
			}
			expectNoMentions(t, msg)
			thread = map[string]any{"id": "7", "parent_id": "3", "type": 11, "name": "Rules", "flags": protected, "applied_tags": body["applied_tags"], "thread_metadata": meta}
			message = map[string]any{"id": "7", "channel_id": "7", "author": map[string]string{"id": "2"}, "content": msg["content"], "embeds": msg["embeds"], "flags": protected}
			writeJSON(w, 201, thread)
		case "GET /channels/7":
			writeJSON(w, 200, thread)
		case "GET /channels/7/messages/7":
			writeJSON(w, 200, message)
		case "PATCH /channels/7":
			body := decodeObject(q)
			switch len(writes) {
			case 1:
				writes = append(writes, "pin")
				if !reflect.DeepEqual(body, map[string]any{"flags": float64(protected | 2)}) {
					t.Errorf("pin overwrote flags %v", body)
				}
			case 2:
				writes = append(writes, "rename")
				if !reflect.DeepEqual(body, map[string]any{"name": "Guidelines", "applied_tags": []any{}}) {
					t.Errorf("rename changed unrelated settings %v", body)
				}
			case 4:
				writes = append(writes, "archive")
				if !reflect.DeepEqual(body, map[string]any{"archived": true, "flags": float64(protected)}) {
					t.Errorf("bad archive or unpin %v", body)
				}
			case 5:
				writes = append(writes, "open")
				if !reflect.DeepEqual(body, map[string]any{"archived": false}) {
					t.Errorf("wrong reopen %v", body)
				}
			default:
				t.Errorf("unexpected thread change %v", body)
			}
			for key, value := range body {
				if key == "archived" || key == "locked" {
					meta[key] = value
				} else {
					thread[key] = value
				}
			}
			writeJSON(w, 200, thread)
		case "PATCH /channels/7/messages/7":
			body := decodeObject(q)
			expectNoMentions(t, body)
			if meta["archived"] == true {
				t.Error("tried to edit an archived post")
			}
			if len(writes) == 3 {
				writes = append(writes, "text")
				if len(body) != 2 || body["content"] != "Updated" {
					t.Errorf("extra payload in message change %v", body)
				}
			} else if len(writes) == 6 {
				writes = append(writes, "components")
				if content, present := body["content"]; !present || content != nil || body["flags"] != float64(protected|messageComponentsV2) || !reflect.DeepEqual(body["embeds"], []any{}) {
					t.Errorf("wrong V2 conversion %v", body)
				}
			} else {
				t.Errorf("unexpected starter edit %v", body)
			}
			maps.Copy(message, body)
			writeJSON(w, 200, message)
		case "DELETE /channels/7":
			writes = append(writes, "delete")
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	const rn = "discord_forum_post.rules"
	const post = `resource "discord_forum_post" "rules" {
 channel_id = "3"
 name = "Rules"
 content = "@everyone"
 tags = ["4"]
 embeds = [{title="Notice"}]
 pinned = true
}`
	rename := strings.NewReplacer(`"Rules"`, `"Guidelines"`, `["4"]`, "[]").Replace(post)
	archive := strings.NewReplacer("@everyone", "Updated", "pinned = true", "pinned = false\n archived = true").Replace(rename)
	const reopen = `resource "discord_forum_post" "rules" {
 channel_id = "3"
 name = "Guidelines"
 archived = false
 is_components_v2 = true
 components_json = jsonencode([{type=10,content="Start here"}])
}`
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: post, Check: resource.TestCheckResourceAttr(rn, "pinned", "true")},
		{Config: post, ResourceName: rn, ImportState: true, ImportStateId: "7", ImportStateVerify: true},
		{Config: rename, Check: resource.TestCheckResourceAttr(rn, "tags.#", "0")},
		{Config: archive, Check: resource.TestCheckResourceAttr(rn, "archived", "true")},
		{Config: reopen, Check: resource.TestCheckResourceAttr(rn, "is_components_v2", "true")},
		{Config: reopen, PlanOnly: true},
	}})
	if !slices.Equal(writes, []string{"post", "pin", "rename", "text", "archive", "open", "components", "delete"}) {
		t.Fatal(writes)
	}
}

func TestForumPostRejectsWrongParent(t *testing.T) {
	r := NewForumPostResource()
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /channels/7":
			fmt.Fprint(w, `{"id":"7","parent_id":"3","type":11,"thread_metadata":{}}`)
		case "GET /channels/3":
			fmt.Fprint(w, `{"id":"3","type":0}`)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	state := resourceState(t, r, `{"id":"7"}`)
	resp := fwresource.ReadResponse{State: state}
	r.Read(t.Context(), fwresource.ReadRequest{State: state}, &resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), "forum or media channel") {
		t.Fatalf("expected a parent channel diagnostic %v", resp.Diagnostics)
	}
}

func TestAccForumPostAdoptArchived(t *testing.T) {
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /users/@me":
			fmt.Fprint(w, `{"id":"2"}`)
		case "GET /channels/7":
			fmt.Fprint(w, `{"id":"7","name":"Rules","parent_id":"3","type":11,"flags":2,"thread_metadata":{"archived":true,"locked":true,"auto_archive_duration":60}}`)
		case "GET /channels/3":
			fmt.Fprint(w, `{"id":"3","type":15}`)
		case "GET /channels/7/messages/7":
			fmt.Fprint(w, `{"id":"7","channel_id":"7","author":{"id":"2"},"content":"Unmanaged","embeds":[{"title":"Info","fields":[{"name":"A","value":"B"}]}]}`)
		case "DELETE /channels/7":
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	const rn = "discord_forum_post.post"
	const cfg = `resource "discord_forum_post" "post" {
 channel_id = "3"
 name = "Rules"
}`
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: cfg, ResourceName: rn, ImportState: true, ImportStateId: "7", ImportStatePersist: true},
		{Config: cfg, PlanOnly: true, Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "archived", "true"), resource.TestCheckResourceAttr(rn, "locked", "true"), resource.TestCheckResourceAttr(rn, "pinned", "true"))},
	}})
}

func TestForumPostMissingStarterOwnership(t *testing.T) {
	const post = `{"id":"7","parent_id":"3","owner_id":"2","type":11,"thread_metadata":{}}`
	const state = `{"channel_id":"3","id":"7","name":"Rules","content":"Rules","author_id":"2"}`
	for _, tc := range []struct {
		name, thread, parent, bot, prior string
		status, code                     int
		verified                         bool
	}{
		{name: "verified", verified: true},
		{name: "legacy state", prior: `{"channel_id":"3","id":"7","name":"Rules","content":"Rules"}`, parent: `{"id":"3","type":16}`, verified: true},
		{name: "import", prior: `{"id":"7"}`},
		{name: "forbidden", status: 403},
		{name: "generic 404", code: -1},
		{name: "other Discord error", code: 10003},
		{name: "foreign owner", thread: strings.Replace(post, `"owner_id":"2"`, `"owner_id":"8"`, 1)},
		{name: "missing owner", thread: strings.Replace(post, `"owner_id":"2",`, "", 1)},
		{name: "wrong post", thread: strings.Replace(post, `"id":"7"`, `"id":"8"`, 1)},
		{name: "wrong parent", thread: strings.Replace(post, `"parent_id":"3"`, `"parent_id":"4"`, 1)},
		{name: "wrong type", thread: strings.Replace(post, `"type":11`, `"type":12`, 1)},
		{name: "parent is text", parent: `{"id":"3","type":0}`},
		{name: "wrong parent response", parent: `{"id":"4","type":15}`},
		{name: "parent unavailable", parent: "missing"},
		{name: "other bot", bot: `{"id":"6"}`},
		{name: "other author", prior: strings.Replace(state, `"author_id":"2"`, `"author_id":"8"`, 1)},
		{name: "unknown bot", bot: "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewForumPostResource()
			var deletes atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "GET /channels/7":
					fmt.Fprint(w, cmp.Or(tc.thread, post))
				case "GET /channels/7/messages/7":
					if tc.code < 0 {
						http.Error(w, "missing", 404)
						return
					}
					writeJSON(w, cmp.Or(tc.status, 404), map[string]int{"code": cmp.Or(tc.code, 10008)})
				case "GET /channels/3":
					if tc.parent == "missing" {
						http.Error(w, `{"code":10003}`, 404)
						return
					}
					fmt.Fprint(w, cmp.Or(tc.parent, `{"id":"3","type":15}`))
				case "GET /users/@me":
					if tc.bot == "missing" {
						http.Error(w, `{"code":10008}`, 404)
						return
					}
					fmt.Fprint(w, cmp.Or(tc.bot, `{"id":"2"}`))
				case "DELETE /channels/7":
					deletes.Add(1)
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			prior := resourceState(t, r, cmp.Or(tc.prior, state))
			read := fwresource.ReadResponse{State: prior}
			r.Read(t.Context(), fwresource.ReadRequest{State: prior}, &read)
			if read.Diagnostics.HasError() == tc.verified || !read.State.Raw.Equal(prior.Raw) {
				t.Fatalf("wrong refresh result %v", read.Diagnostics)
			}
			if tc.verified && !strings.Contains(fmt.Sprint(read.Diagnostics.Warnings()), "missing its starting message") {
				t.Fatalf("missing orphan warning %v", read.Diagnostics)
			}
			del := fwresource.DeleteResponse{State: prior}
			r.Delete(t.Context(), fwresource.DeleteRequest{State: prior}, &del)
			want := int32(0)
			if tc.verified {
				want = 1
			}
			if del.Diagnostics.HasError() == tc.verified || deletes.Load() != want {
				t.Fatalf("delete requests %d, diagnostics %v", deletes.Load(), del.Diagnostics)
			}
		})
	}
}

func TestForumPostRechecksOwnerBeforeDelete(t *testing.T) {
	r := NewForumPostResource()
	var me atomic.Int32
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /channels/7":
			fmt.Fprint(w, `{"id":"7","parent_id":"3","owner_id":"2","type":11,"thread_metadata":{}}`)
		case "GET /channels/3":
			fmt.Fprint(w, `{"id":"3","type":15}`)
		case "GET /channels/7/messages/7":
			http.Error(w, `{"code":10008}`, 404)
		case "GET /users/@me":
			fmt.Fprintf(w, `{"id":"%d"}`, 1+me.Add(1))
		default:
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	prior := resourceState(t, r, `{"channel_id":"3","id":"7","name":"Rules","content":"Rules","author_id":"2"}`)
	read := fwresource.ReadResponse{State: prior}
	r.Read(t.Context(), fwresource.ReadRequest{State: prior}, &read)
	if read.Diagnostics.HasError() || len(read.Diagnostics.Warnings()) != 1 {
		t.Fatal(read.Diagnostics)
	}
	del := fwresource.DeleteResponse{State: prior}
	r.Delete(t.Context(), fwresource.DeleteRequest{State: prior}, &del)
	if !del.Diagnostics.HasError() || me.Load() != 2 {
		t.Fatalf("expected a fresh ownership check: %v", del.Diagnostics)
	}
}

// Use an explicit destroy step: the testing framework's automatic cleanup
// disables refresh and would miss a failure during the real destroy plan.
func TestAccForumPostMissingStarter(t *testing.T) {
	const resourceName = "discord_forum_post.rules"
	const config = `resource "discord_forum_post" "rules" {
  channel_id = "3"
  name = "Rules"
  content = "Original"
}`
	const thread = `{"id":"7","parent_id":"3","owner_id":"2","type":11,"name":"Rules","thread_metadata":{"auto_archive_duration":1440}}`
	var phase, creates, deletes, planReads, destroyReads atomic.Int32
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "POST /channels/3/threads":
			if creates.Add(1) != 1 {
				t.Error("recreated post")
			}
			fmt.Fprint(w, thread)
		case "GET /channels/7":
			fmt.Fprint(w, thread)
		case "GET /channels/3":
			fmt.Fprint(w, `{"id":"3","type":15}`)
		case "GET /users/@me":
			fmt.Fprint(w, `{"id":"2"}`)
		case "GET /channels/7/messages/7":
			switch phase.Load() {
			case 0:
				fmt.Fprint(w, `{"id":"7","channel_id":"7","author":{"id":"2"},"content":"Original"}`)
				return
			case 1:
				planReads.Add(1)
			case 3:
				destroyReads.Add(1)
			}
			http.Error(w, `{"code":10008,"message":"Unknown Message"}`, 404)
		case "DELETE /channels/7":
			if phase.Load() != 3 || destroyReads.Load() < 2 {
				t.Error("unplanned delete or missing refreshed destroy plan")
			}
			deletes.Add(1)
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: config, Check: resource.TestCheckResourceAttr(resourceName, "author_id", "2")},
		{Config: config, PreConfig: func() { phase.Store(1) }, PlanOnly: true},
		{Config: config, PreConfig: func() { phase.Store(2) }, ResourceName: resourceName, ImportState: true, ImportStateId: "7", ExpectError: regexp.MustCompile("cannot verify the starting message")},
		{Config: strings.Replace(config, "Original", "Edited", 1), ExpectError: regexp.MustCompile("starting message is missing")},
		{Config: config, PreConfig: func() { phase.Store(3) }, Destroy: true},
	}})
	if creates.Load() != 1 || deletes.Load() != 1 || planReads.Load() == 0 || destroyReads.Load() < 2 {
		t.Fatalf("creates %d deletes %d plan reads %d destroy reads %d", creates.Load(), deletes.Load(), planReads.Load(), destroyReads.Load())
	}
}

// Discord strips surrounding whitespace from message content, so a heredoc body
// comes back without its final newline. The configured spelling has to survive
// create, refresh and edits, while a real change in Discord still shows as drift.
func TestAccForumPostContentKeepsSurroundingWhitespace(t *testing.T) {
	var message map[string]any
	edits := 0
	const thread = `{"id":"7","parent_id":"3","type":11,"name":"Rules","thread_metadata":{"auto_archive_duration":1440}}`
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /users/@me":
			fmt.Fprint(w, `{"id":"2"}`)
		case "GET /channels/3":
			fmt.Fprint(w, `{"id":"3","type":15}`)
		case "POST /channels/3/threads":
			msg := decodeObject(q)["message"].(map[string]any)
			message = map[string]any{"id": "7", "channel_id": "7", "author": map[string]string{"id": "2"}, "content": strings.TrimSpace(msg["content"].(string))}
			w.WriteHeader(201)
			fmt.Fprint(w, thread)
		case "GET /channels/7":
			fmt.Fprint(w, thread)
		case "GET /channels/7/messages/7":
			writeJSON(w, 200, message)
		case "PATCH /channels/7/messages/7":
			edits++
			message["content"] = strings.TrimSpace(decodeObject(q)["content"].(string))
			writeJSON(w, 200, message)
		case "DELETE /channels/7":
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	const rn = "discord_forum_post.rules"
	post := func(body string) string {
		return "resource \"discord_forum_post\" \"rules\" {\n channel_id = \"3\"\n name = \"Rules\"\n content = <<-EOT\n" + body + "\nEOT\n}"
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: post("Be kind."), Check: resource.TestCheckResourceAttr(rn, "content", "Be kind.\n")},
		{Config: post("Be kind."), PlanOnly: true},
		{Config: post("Be very kind."), Check: resource.TestCheckResourceAttr(rn, "content", "Be very kind.\n")},
		{Config: post("Be very kind."), PlanOnly: true},
		{PreConfig: func() { message["content"] = "Changed in Discord" }, Config: post("Be very kind."), PlanOnly: true, ExpectNonEmptyPlan: true},
	}})
	if edits != 1 {
		t.Errorf("expected one edit, got %d", edits)
	}
}

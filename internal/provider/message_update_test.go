package provider

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccMessagePlanEdits(t *testing.T) {
	for _, kind := range []string{"message", "forum_post"} {
		t.Run(kind, func(t *testing.T) {
			channel, create, extra, ignored := "3", "/channels/3/messages", "", ""
			if kind == "forum_post" {
				channel, create = "7", "/channels/3/threads"
				extra, ignored = `name = "Post"
 tags = ["8", "9"]`, ", tags"
			}
			edit := messageRoute(channel, "7")
			thread := map[string]any{"id": "7", "type": 11, "name": "Post", "parent_id": "3", "applied_tags": []string{"8", "9"}, "thread_metadata": map[string]any{}}
			var message map[string]any
			var edits atomic.Int32
			mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "GET /users/@me":
					fmt.Fprint(w, `{"id":"2"}`)
				case "POST " + create:
					body := parseMessageMultipart(t, q, "a.txt", "b.txt")
					if kind == "forum_post" {
						body = body["message"].(map[string]any)
					}
					message = map[string]any{"id": "7", "channel_id": channel, "author": map[string]string{"id": "2"}, "content": body["content"], "embeds": body["embeds"],
						"attachments": []any{map[string]any{"id": "21", "filename": "a.txt"}, map[string]any{"id": "22", "filename": "b.txt"}}}
					if kind == "forum_post" {
						writeJSON(w, 201, thread)
					} else {
						writeJSON(w, 200, message)
					}
				case "GET /channels/7":
					writeJSON(w, 200, thread)
				case "GET " + edit:
					writeJSON(w, 200, message)
				case "PATCH " + edit:
					body := decodeObject(q)
					policy := map[string]any{"parse": []any{}, "users": []any{"42"}, "replied_user": false}
					want := map[string]any{"allowed_mentions": policy}
					switch edits.Add(1) {
					case 1:
						want["content"] = "after"
						message["content"] = body["content"]
					case 2:
						fields := []any{map[string]any{"name": "n", "value": "v", "inline": true}}
						want["embeds"] = []any{map[string]any{"title": "Changed", "fields": fields}, map[string]any{"title": "B"}}
						message["embeds"] = body["embeds"]
					}
					if !reflect.DeepEqual(body, want) {
						t.Errorf("expected only the planned edit and mention policy %v, got %v", want, body)
					}
					writeJSON(w, 200, message)
				case "DELETE " + edit, "DELETE /channels/7":
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			start := fmt.Sprintf(`resource "discord_%s" "item" {
 channel_id = "3"
 %s
 content = "before"
 allowed_mentions = { users = ["42"] }
 embeds = [{title="A", fields=[{name="n", value="v", inline=true}]}, {title="B"}]
 files = [
   {filename="a.txt", data_uri="data:text/plain;base64,QQ=="},
   {filename="b.txt", data_uri="data:text/plain;base64,Qg=="}
 ]
}`, kind, extra)
			if kind == "forum_post" {
				extra = `name = "Post"
 tags = ["8"]`
			}
			change := fmt.Sprintf(`resource "discord_%s" "item" {
 channel_id = "93"
 %s
 content = "after"
 allowed_mentions = { parse = ["everyone"] }
 embeds = [{title="A"}]
 files = []
 lifecycle { ignore_changes = [channel_id, allowed_mentions, embeds, files%s] }
}`, kind, extra, ignored)
			title := fmt.Sprintf(`resource "discord_%s" "item" {
 channel_id = "3"
 %s
 content = "after"
 allowed_mentions = { users = ["42"] }
 embeds = [{title="Changed", fields=[]}, {title="B"}]
 lifecycle { ignore_changes = [embeds[0].fields, files%s] }
}`, kind, extra, ignored)
			omitFields := strings.NewReplacer(", fields=[]", "", "embeds[0].fields, ", "").Replace(title)
			rn := "discord_" + kind + ".item"
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
				{Config: start},
				{Config: change, Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "channel_id", "3"),
					resource.TestCheckResourceAttr(rn, "attachments.1.id", "22"),
					resource.TestCheckResourceAttr(rn, "embeds.1.title", "B"),
				)},
				{Config: title, Check: resource.TestCheckResourceAttr(rn, "embeds.0.fields.0.inline", "true")},
				{Config: omitFields, PlanOnly: true},
			}})
			if edits.Load() != 2 {
				t.Fatalf("got %d message edits", edits.Load())
			}
		})
	}
}

func TestMessageUpdatePreflight(t *testing.T) {
	for _, test := range []struct {
		name  string
		forum bool
	}{
		{"extra attachment", false},
		{"replaced attachment", true},
		{"edited field", false},
		{"changed tag", true},
		{"different author", false},
		{"different plan ID", true},
		{"different plan channel", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			r, channel := NewMessageResource(), "3"
			if test.forum {
				r, channel = NewForumPostResource(), "7"
			}
			var ready atomic.Bool
			var writes atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				if q.Method != "GET" {
					writes.Add(1)
					w.WriteHeader(403)
					return
				}
				switch q.URL.Path {
				case "/users/@me":
					if ready.Load() && test.name == "different author" {
						fmt.Fprint(w, `{"id":"12"}`)
						return
					}
					fmt.Fprint(w, `{"id":"2"}`)
				case "/channels/7":
					tags := `["8","9"]`
					if ready.Load() && test.name == "changed tag" {
						tags = `["8","9","10"]`
					}
					fmt.Fprintf(w, `{"id":"7","type":11,"parent_id":"3","thread_metadata":{},"name":"Post","applied_tags":%s}`, tags)
				case messageRoute(channel, "7"):
					attachments, field, author := `[{"id":"21"},{"id":"22"}]`, "before", "2"
					if ready.Load() {
						switch test.name {
						case "extra attachment":
							attachments = `[{"id":"21"},{"id":"22"},{"id":"23"}]`
						case "replaced attachment":
							attachments = `[{"id":"21"},{"id":"23"}]`
						case "edited field":
							field = "outside"
						case "different author":
							author = "12"
						}
					}
					fmt.Fprintf(w, `{"id":"7","channel_id":%q,"author":{"id":%q},"content":"before","attachments":%s,"embeds":[{"title":"t","fields":[{"name":"n","value":%q}]}]}`, channel, author, attachments, field)
				default:
					t.Errorf("unexpected GET %s", q.URL)
					w.WriteHeader(400)
				}
			})
			initial := resourceState(t, r, `{"channel_id":"3","id":"7","files":[{"id":"21"},{"id":"22"}]}`)
			read := fwresource.ReadResponse{State: initial}
			r.Read(t.Context(), fwresource.ReadRequest{State: initial}, &read)
			if read.Diagnostics.HasError() {
				t.Fatal(read.Diagnostics)
			}
			plan := tfsdk.Plan(read.State)
			set := func(key string, value any) {
				t.Helper()
				if d := plan.SetAttribute(t.Context(), path.Root(key), value); d.HasError() {
					t.Fatal(d)
				}
			}
			set("content", "after")
			if test.forum {
				set("name", "Renamed")
				set("tags", []string{"8"})
			}
			switch test.name {
			case "different plan ID":
				set("id", "77")
			case "different plan channel":
				set("channel_id", "33")
			case "extra attachment":
				set("files", []messageFile{})
			case "edited field":
				set("embeds", []embedModel{})
			}
			ready.Store(true)
			resp := fwresource.UpdateResponse{State: read.State}
			r.Update(t.Context(), fwresource.UpdateRequest{State: read.State, Plan: plan, Config: tfsdk.Config(plan)}, &resp)
			if !resp.Diagnostics.HasError() || writes.Load() != 0 {
				t.Fatalf("expected a conflict before any write, got %d writes and %v", writes.Load(), resp.Diagnostics)
			}
		})
	}
}

func TestMessageUpdateRetainsUploadIDs(t *testing.T) {
	const input = `{"files":[
 {"filename":"a.txt","data_uri":"data:text/plain;base64,QQ==","description":"first"},
 {"filename":"a.txt","data_uri":"data:text/plain;base64,QQ==","description":"second"},
 {"filename":"b.txt","data_uri":"data:text/plain;base64,Qg=="}]}`
	ctx := t.Context()
	var prior messageResourceModel
	if d := resourceState(t, NewMessageResource(), input).Get(ctx, &prior); d.HasError() {
		t.Fatal(d)
	}
	live := messageWire{Attachments: []messageAttachment{
		{ID: "21", Filename: "a.txt"}, {ID: "22", Filename: "a.txt"}, {ID: "23", Filename: "b.txt"},
	}}
	if err := prior.readAttachments(ctx, live.Attachments); err != nil {
		t.Fatal(err)
	}
	var files []messageFile
	if d := prior.Files.ElementsAs(ctx, &files, false); d.HasError() {
		t.Fatal(d)
	}
	changed := files[0]
	changed.Description = types.StringValue("new")
	for _, tc := range []struct {
		name string
		list []messageFile
		ids  []string
	}{
		{"remove and reorder", []messageFile{files[2], files[1]}, []string{"23", "22"}},
		{"metadata and reorder", []messageFile{changed, files[0]}, []string{"22", "21"}},
		{"reserve explicit IDs", []messageFile{changed, {ID: types.StringValue("21")}}, []string{"22", "21"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items, d := types.ListValueFrom(ctx, prior.Files.ElementType(ctx), tc.list)
			if d.HasError() {
				t.Fatal(d)
			}
			parts, metadata, err := messageUploads(ctx, items, &prior.messageFields, &live)
			if err != nil || len(parts) != 0 || len(metadata) != len(tc.ids) {
				t.Fatalf("expected only retained IDs, got %d uploads and %v, %v", len(parts), metadata, err)
			}
			for i, id := range tc.ids {
				if metadata[i]["id"] != id {
					t.Fatalf("expected %v, got %v", tc.ids, metadata)
				}
			}
		})
	}
	reordered := []messageAttachment{live.Attachments[2], {ID: "24", Filename: "foreign.txt"}, live.Attachments[0]}
	if err := prior.readAttachments(ctx, reordered); err != nil {
		t.Fatal(err)
	}
	var restored []messageFile
	if d := prior.Files.ElementsAs(ctx, &restored, false); d.HasError() {
		t.Fatal(d)
	}
	if len(restored) != 3 || !restored[0].DataURI.Equal(files[2].DataURI) || restored[1].ID.ValueString() != "24" || !restored[1].DataURI.IsNull() || !restored[2].DataURI.Equal(files[0].DataURI) {
		t.Fatal("refresh moved upload bytes to another attachment")
	}
}

func TestForumPostUpdatePartialEdit(t *testing.T) {
	for _, failure := range []string{"new tag", "missing upload", "replaced upload", "message error", "thread error"} {
		t.Run(failure, func(t *testing.T) {
			r := NewForumPostResource()
			var uploads, settings atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "GET /users/@me":
					fmt.Fprint(w, `{"id":"2"}`)
				case "GET /channels/7":
					tags := `["8","9"]`
					if failure == "new tag" && uploads.Load() != 0 {
						tags = `["8","9","10"]`
					}
					fmt.Fprintf(w, `{"id":"7","type":11,"parent_id":"3","thread_metadata":{},"name":"Post","applied_tags":%s}`, tags)
				case "PATCH /channels/7/messages/7":
					uploads.Add(1)
					parseMessageMultipart(t, q, "new.txt")
					if failure == "message error" {
						w.WriteHeader(500)
						return
					}
					fallthrough
				case "GET /channels/7/messages/7":
					attachments := `[]`
					if uploads.Load() != 0 && failure != "missing upload" {
						attachments = `[{"id":"31","filename":"new.txt","size":1}]`
						if q.Method == "GET" && failure == "replaced upload" {
							attachments = `[{"id":"41","filename":"new.txt","size":1}]`
						}
					}
					fmt.Fprintf(w, `{"id":"7","channel_id":"7","author":{"id":"2"},"content":"before","attachments":%s}`, attachments)
				case "PATCH /channels/7":
					settings.Add(1)
					w.WriteHeader(403)
				default:
					t.Errorf("unexpected %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			ctx := t.Context()
			initial := resourceState(t, r, `{"channel_id":"3","id":"7"}`)
			read := fwresource.ReadResponse{State: initial}
			r.Read(ctx, fwresource.ReadRequest{State: initial}, &read)
			if read.Diagnostics.HasError() {
				t.Fatal(read.Diagnostics)
			}
			plan := tfsdk.Plan(resourceState(t, r, `{"id":"7","channel_id":"3","name":"Edited","tags":["8"],"files":[{"filename":"new.txt","data_uri":"data:text/plain;base64,QQ=="}]}`))
			resp := fwresource.UpdateResponse{State: read.State}
			r.Update(ctx, fwresource.UpdateRequest{State: read.State, Plan: plan, Config: tfsdk.Config(plan)}, &resp)
			var wantSettings int32
			if failure == "thread error" {
				wantSettings = 1
			}
			if !resp.Diagnostics.HasError() || uploads.Load() != 1 || settings.Load() != wantSettings {
				t.Fatalf("unexpected writes or result: %d uploads, %d thread patches, %v", uploads.Load(), settings.Load(), resp.Diagnostics)
			}
			if failure == "missing upload" {
				return
			}
			var saved forumPostResourceModel
			if d := resp.State.Get(ctx, &saved); d.HasError() {
				t.Fatal(d)
			}
			if failure == "replaced upload" {
				var files []messageFile
				if d := saved.Files.ElementsAs(ctx, &files, false); d.HasError() || len(files) != 1 || files[0].ID.ValueString() != "41" || !files[0].DataURI.IsNull() {
					t.Fatal("assigned the planned upload to a different file after readback")
				}
				return
			}
			var planned types.List
			if d := plan.GetAttribute(ctx, path.Root("files"), &planned); d.HasError() {
				t.Fatal(d)
			}
			if len(saved.Attachments.Elements()) != 1 || !saved.Files.Equal(planned) || !saved.Attachments.Elements()[0].(types.Object).Attributes()["id"].Equal(types.StringValue("31")) {
				t.Fatal("lost the successful upload before the thread update completed")
			}
		})
	}
}

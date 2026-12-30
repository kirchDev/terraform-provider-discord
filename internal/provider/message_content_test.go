package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const componentExample = `[{"type":17,"components":[{"type":24,"items":[{"label":"Details","components":[{"type":10,"content":"Notes"}]}]},{"type":1,"components":[{"type":25,"groups":[{"components":[{"type":26,"style":3,"label":"Read","url":"https://example.org/"}]}]}]}]}]`

func TestMessageValidation(t *testing.T) {
	for _, test := range []struct{ body, want string }{
		{`"content":"Hello","allowed_mentions":{"parse":["everyone"],"users":["3"]}`, ""},
		{`"allowed_mentions":{"parse":["users"],"users":["3"]}`, "Conflicting allowed mentions"},
		{`"allowed_mentions":{"parse":["all"]}`, "Unknown mention category"},
		{`"allowed_mentions":{"roles":["bad"]}`, "Invalid allowed mention"},
		{`"content":"abc","is_components_v2":true`, "Incompatible Components V2"},
		{`"content":"` + strings.Repeat("x", 2001) + `"`, "Invalid string length"},
		{`"embeds":[{"title":"` + strings.Repeat("x", 257) + `"}]`, "Embed text too long"},
		{`"embeds":[{"description":"` + strings.Repeat("x", 4000) + `"},{"description":"` + strings.Repeat("y", 2001) + `"}]`, "Combined embed length exceeded"},
		{`"embeds":[{"timestamp":"bad"}]`, "Invalid embed timestamp"},
		{`"embeds":[{"footer_icon_url":"https://example.org/a.png"}]`, "Missing footer text"},
		{`"embeds":[{"color":16777216}]`, "Invalid embed color"},
		{`"sticker_ids":["1","2","3","4"]`, "Too many stickers"},
		{`"files":[{"id":"3","data_uri":"data:image/png;base64,QQ=="}]`, "Invalid attachment"},
		{`"files":[{"filename":"../a","data_uri":"data:image/png;base64,QQ=="}]`, "Invalid attachment"},
		{`"files":[{"filename":"a","data_uri":"data:image/png\r\nextra;base64,QQ=="}]`, "Invalid attachment"},
		{`"files":[{"filename":"a","data_uri":"data:image/png;base64,QQ==","is_spoiler":true}]`, ""},
		{`"is_components_v2":true,"components_json":` + fmt.Sprintf("%q", componentExample), ""},
		{`"components_json":"null"`, "Invalid message components"},
		{`"components_json":"{}"`, "Invalid message components"},
		{`"components_json":"[{\"type\":28}]"`, "Invalid message components"},
		{`"components_json":"[{\"type\":10,\"content\":\"ok\"}]","is_components_v2":false`, "Components V2 required"},
	} {
		for _, kind := range []string{"message", "forum_post"} {
			prefix := `{"channel_id":"3",`
			if kind == "forum_post" {
				prefix += `"name":"Rules",`
			}
			assertResourceValidation(t, kind, prefix+test.body+"}", test.want)
		}
	}
	assertResourceValidation(t, "forum_post", `{"channel_id":"3","name":"Rules","tags":["1","2","3","4","5","6"]}`, "Too many forum tags")
	assertResourceValidation(t, "message", `{"channel_id":"3","forward_message_id":"4"}`, "Incomplete forward reference")
	assertResourceValidation(t, "message", `{"channel_id":"3","forward_message_id":"4","forward_channel_id":"5","content":"extra"}`, "Incompatible forward content")
	assertResourceValidation(t, "message", `{"channel_id":"3","shared_client_theme":{"colors":["#fff"],"gradient_angle":0,"base_mix":1}}`, "Invalid theme color")
	assertResourceValidation(t, "message", `{"channel_id":"3","voice":{"filename":"audio.ogg","data_uri":"data:audio/ogg;base64,QQ==","duration_secs":1,"waveform":"AAAA"}}`, "")
	assertResourceValidation(t, "message", `{"channel_id":"3","voice":{"filename":"audio.ogg","data_uri":"data:text/plain;base64,QQ==","duration_secs":1,"waveform":"AAAA"}}`, "Invalid voice data")
}

func TestMessageComponentDrift(t *testing.T) {
	configured := types.StringValue(`[ { "type":24, "items":[{"label":"News","components":[{"type":10,"content":"Text"}]}] } ]`)
	live := `[{"type":24,"id":1,"items":[{"label":"News","expanded":false,"components":[{"id":2,"type":10,"content":"Text"}]}]}]`
	saved, err := messageComponentsState(configured, json.RawMessage(live), nil)
	if err != nil || !saved.Equal(configured) {
		t.Fatalf("generated component IDs caused drift: %v %v", saved, err)
	}
	changed, err := messageComponentsState(configured, json.RawMessage(strings.Replace(live, "Text", "New", 1)), nil)
	if err != nil || changed.Equal(configured) || !strings.Contains(changed.ValueString(), "New") {
		t.Fatalf("missed component edit: %v %v", changed, err)
	}
	const url = "https://cdn.discordapp.com/attachments/3/8/file.txt?ex=example"
	original := types.StringValue(`[{"type":13,"file":{"url":"attachment://file.txt"}}]`)
	remote := `[{"type":13,"id":7,"file":{"url":"` + url + `","proxy_url":"ignored","attachment_id":"8","content_type":"text/plain"},"name":"file.txt","size":1}]`
	saved, err = messageComponentsState(original, json.RawMessage(remote), []messageAttachment{{ID: "8", URL: url, Filename: "file.txt"}})
	if err != nil || !saved.Equal(original) {
		t.Fatalf("attachment URL drift: %v %v", saved, err)
	}
	row := `{"type":10,"content":"x"}`
	forty := "[" + strings.Repeat(row+",", 39) + row + "]"
	if count, v2, err := inspectComponents(forty); err != nil || count != 40 || !v2 {
		t.Fatal(count, v2, err)
	}
	if _, _, err := inspectComponents("[" + row + "," + forty[1:]); err == nil {
		t.Error("41 components accepted")
	}
	for _, invalid := range []string{
		`[{"type":24,"items":[{"label":"A","components":[{"type":24,"items":[]}]}]}]`,
		`[{"type":1,"components":[{"type":25,"groups":[{"components":[{"type":26,"url":"https://example.org"}]}]}]}]`,
		`[{"type":9,"components":[{"type":10,"content":"Title"}],"accessory":{"type":11,"size":5}}]`,
		`[{"type":10,"id":77,"content":"A"},{"type":10,"id":77,"content":"B"}]`,
	} {
		if _, _, err := inspectComponents(invalid); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}

func TestMessageGuardedReadAndDelete(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		botStatus   int
	}{
		{"other author", `{"id":"7","channel_id":"3","author":{"id":"8"}}`, 200},
		{"wrong channel", `{"id":"7","channel_id":"9","author":{"id":"2"}}`, 200},
		{"missing identity", `{"id":"7","channel_id":"3","author":{"id":"2"}}`, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewMessageResource()
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "GET /channels/3/messages/7":
					fmt.Fprint(w, tc.reply)
				case "GET /users/@me":
					w.WriteHeader(tc.botStatus)
					fmt.Fprint(w, `{"id":"2"}`)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			prior := resourceState(t, r, `{"channel_id":"3","id":"7","content":"Rules"}`)
			read := fwresource.ReadResponse{State: prior}
			r.Read(t.Context(), fwresource.ReadRequest{State: prior}, &read)
			if !read.Diagnostics.HasError() || !read.State.Raw.Equal(prior.Raw) {
				t.Fatalf("wrong read result %v", read.Diagnostics)
			}
			del := fwresource.DeleteResponse{State: prior}
			r.Delete(t.Context(), fwresource.DeleteRequest{State: prior}, &del)
			if !del.Diagnostics.HasError() {
				t.Fatal("unverified delete succeeded")
			}
		})
	}
	assertReadStatus(t, NewMessageResource, `{"channel_id":"3","id":"7"}`, "/channels/3/messages/7")
	assertReadStatus(t, NewForumPostResource, `{"channel_id":"3","id":"7"}`, "/channels/7")
}

func TestForumPostMissingStarterKeepsState(t *testing.T) {
	r := NewForumPostResource()
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /channels/7":
			fmt.Fprint(w, `{"id":"7","parent_id":"3","type":11,"thread_metadata":{}}`)
		case "GET /channels/7/messages/7":
			http.Error(w, `{"code":10008}`, 404)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	prior := resourceState(t, r, `{"channel_id":"3","id":"7","content":"Rules"}`)
	resp := fwresource.ReadResponse{State: prior}
	r.Read(t.Context(), fwresource.ReadRequest{State: prior}, &resp)
	if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) {
		t.Fatalf("lost existing post %v", resp.Diagnostics)
	}
}

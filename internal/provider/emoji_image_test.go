package provider

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestEmojiImageComparison(t *testing.T) {
	original := types.StringValue(`data:image/png;base64,QQ==`)
	for _, mime := range []string{"image/webp", "image/avif"} {
		if !sameEmojiImage(original, types.StringValue("data:"+mime+";base64,QQ==")) {
			t.Errorf("media correction to %s would replace an emoji", mime)
		}
	}
	for _, other := range []types.String{
		types.StringNull(), types.StringUnknown(),
		types.StringValue("data:image/webp;base64,Qg=="),
		types.StringValue("data:image/apng;base64,QQ=="),
		types.StringValue("data:image/webp;base64,"),
		types.StringValue("data:image/webp;base64,?"),
	} {
		if sameEmojiImage(original, other) || sameEmojiImage(other, original) {
			t.Error("accepted a changed, unavailable or invalid image")
		}
	}
	tooLarge := types.StringValue("data:image/png;base64," + base64.StdEncoding.EncodeToString(make([]byte, 256*1024+1)))
	if sameEmojiImage(tooLarge, tooLarge) {
		t.Error("accepted oversized image")
	}
	for _, test := range []struct{ kind, scope, diagnostic string }{
		{"emoji", "server_id", "Invalid Discord upload"},
		{"application_emoji", "application_id", "Invalid application image"},
	} {
		assertResourceValidation(t, test.kind, fmt.Sprintf(`{"%s":"7","name":"wave","image_data_uri":"data:image/apng;base64,QQ=="}`, test.scope), test.diagnostic)
	}
	assertResourceValidation(t, "sticker", `{"server_id":"3","name":"wave","description":"An animated wave","tags":"wave","file_data_uri":"data:image/apng;base64,QQ=="}`, "")
}

func TestAccLocalImageAPNGCompatibility(t *testing.T) {
	configureMockCLI(t)
	t.Setenv("DISCORD_TOKEN", "test")
	t.Setenv("DISCORD_ENDPOINT", "http://127.0.0.1:1")
	filename := filepath.Join(t.TempDir(), "wave.APNG")
	if err := os.WriteFile(filename, []byte("A"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`data "discord_local_image" "old" { path = %[1]q }
data "discord_local_file" "sticker" { path = %[1]q }
`, filepath.ToSlash(filename))
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("data.discord_local_image.old", "data_uri", "data:image/png;base64,QQ=="),
			resource.TestCheckResourceAttr("data.discord_local_file.sticker", "data_uri", "data:image/apng;base64,QQ=="),
		)},
	}})
}

func TestAccEmojiLocalImageMigration(t *testing.T) {
	for _, ext := range []string{"webp", "avif"} {
		t.Run(ext, func(t *testing.T) {
			const initial = "data:image/png;base64,QQ=="
			corrected := "data:image/" + ext + ";base64,QQ=="
			changed := "data:image/" + ext + ";base64,Qg=="
			file := filepath.Join(t.TempDir(), "logo."+ext)
			if err := os.WriteFile(file, []byte("A"), 0600); err != nil {
				t.Fatal(err)
			}
			cfg := func(value string) string {
				return fmt.Sprintf(`data "discord_local_image" "file" { path = %q }
resource "discord_emoji" "guild" {
  server_id = "3"
  name = "logo"
  image_data_uri = %[2]s
}
resource "discord_application_emoji" "app" {
  application_id = "7"
  name = "logo"
  image_data_uri = %[2]s
}`, filepath.ToSlash(file), value)
			}
			const guild = "/guilds/3/emojis"
			const app = "/applications/7/emojis"
			creates := map[string]int{}
			deletes := map[string]int{}
			emojis := map[string]map[string]any{}
			mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
				path := q.URL.Path
				switch {
				case q.Method == "POST" && (path == guild || path == app):
					creates[path]++
					ordinal := creates[path]
					want := initial
					if ordinal == 2 {
						want = changed
					}
					if ordinal > 2 || decodeObject(q)["image"] != want {
						t.Errorf("unexpected upload number %d to %s", ordinal, path)
					}
					id := fmt.Sprint(10 + ordinal)
					emoji := map[string]any{"id": id, "name": "logo", "available": true, "roles": []any{}, "require_colons": true}
					emojis[path+"/"+id] = emoji
					writeJSON(w, 201, emoji)
				case q.Method == "GET" && emojis[path] != nil:
					writeJSON(w, 200, emojis[path])
				case q.Method == "DELETE" && emojis[path] != nil:
					deletes[path[:strings.LastIndex(path, "/")]]++
					delete(emojis, path)
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			check := func(id, uri string) resource.TestCheckFunc {
				return resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("discord_emoji.guild", "id", id),
					resource.TestCheckResourceAttr("discord_application_emoji.app", "id", id),
					resource.TestCheckResourceAttr("discord_emoji.guild", "image_data_uri", uri),
					resource.TestCheckResourceAttr("discord_application_emoji.app", "image_data_uri", uri),
				)
			}
			migrated := cfg("data.discord_local_image.file.data_uri")
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
				{Config: cfg(fmt.Sprintf("%q", initial)), Check: check("11", initial)},
				{Config: migrated, Check: check("11", corrected)},
				{Config: migrated, PlanOnly: true},
				{Config: cfg(fmt.Sprintf("%q", changed)), Check: check("12", changed)},
			}})
			for _, route := range []string{guild, app} {
				if creates[route] != 2 || deletes[route] != 2 {
					t.Errorf("%s creates %d deletes %d", route, creates[route], deletes[route])
				}
			}
		})
	}
}

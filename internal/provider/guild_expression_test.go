package provider

import (
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestGuildExpressionValidation(t *testing.T) {
	const base = `{"server_id":"3","name":"wave",`
	assertResourceValidation(t, "emoji", base+`"roles":["bad"]}`, "Invalid emoji role")
	assertResourceValidation(t, "emoji", base+`"image_data_uri":"data:image/png;base64,`+base64.StdEncoding.EncodeToString(make([]byte, 256*1024+1))+`"}`, "upload too large")
	assertResourceValidation(t, "sticker", base+`"description":"a","tags":"wave"}`, "Invalid string length")
	assertResourceValidation(t, "sticker", base+`"description":"","tags":"wave","file_data_uri":"data:image/jpeg;base64,QQ=="}`, "Invalid Discord upload")
	assertResourceValidation(t, "sticker", base+`"description":"","tags":"wave","file_data_uri":"data:application/json;base64,e30="}`, "")
	assertResourceValidation(t, "soundboard_sound", base+`"volume":-0.1}`, "Invalid sound volume")
	assertResourceValidation(t, "soundboard_sound", base+`"emoji_id":"77","emoji_name":"🙂"}`, "Conflicting sound emojis")
	assertResourceValidation(t, "soundboard_sound", base+`"sound_data_uri":"data:audio/wav;base64,QQ=="}`, "Invalid Discord upload")
	assertResourceValidation(t, "soundboard_sound", base+`"volume":0,"emoji_id":"77"}`, "")
	assertReadStatus(t, NewEmojiResource, `{"server_id":"3","id":"7"}`, "/guilds/3/emojis/7")
	assertReadStatus(t, NewStickerResource, `{"server_id":"3","id":"7"}`, "/guilds/3/stickers/7")
	assertReadStatus(t, NewSoundboardSoundResource, `{"server_id":"3","id":"7"}`, "/guilds/3/soundboard-sounds/7")
}

func TestGuildExpressionLookups(t *testing.T) {
	const guild = `{"server_id":"3"}`
	const sticker = `{"id":"7","name":"wave","format_type":4,"type":2,"tags":"hello","user":{"id":"15"},"guild_id":"3","available":false}`
	const standard = `{"id":"8","name":"yes","format_type":1,"type":1,"pack_id":"42","sort_value":0}`
	const pack = `{"id":"42","name":"Cheers","sku_id":"66","cover_sticker_id":"8","banner_asset_id":"19","stickers":[` + standard + `]}`
	s := readDataSource(t, NewStickerDataSource(), `{"sticker_id":"8"}`, lookupResponse(t, "/stickers/8", standard), "")
	if !s["available"].IsNull() || !s["creator_id"].IsNull() || !s["sort_value"].Equal(types.Int64Value(0)) {
		t.Fatal(s)
	}
	s = readDataSource(t, NewStickerDataSource(), `{"server_id":"3","sticker_id":"7"}`, lookupResponse(t, "/guilds/3/stickers/7", sticker), "")
	if !s["available"].Equal(types.BoolValue(false)) || !s["creator_id"].Equal(types.StringValue("15")) {
		t.Fatal(s)
	}
	list := readDataSource(t, NewStickersDataSource(), guild, lookupResponse(t, "/guilds/3/stickers", "["+sticker+"]"), "")
	if !lookupRow(t, list, "stickers", 0)["format_type"].Equal(types.Int64Value(4)) {
		t.Fatal(list)
	}
	single := readDataSource(t, NewStickerPackDataSource(), `{"pack_id":"42"}`, lookupResponse(t, "/sticker-packs/42", pack), "")
	packs := readDataSource(t, NewStickerPacksDataSource(), `{}`, lookupResponse(t, "/sticker-packs", `{"sticker_packs":[`+pack+`]}`), "")
	row := lookupRow(t, packs, "packs", 0)
	if !row["stickers"].Equal(single["stickers"]) || !lookupRow(t, row, "stickers", 0)["pack_id"].Equal(types.StringValue("42")) || !row["banner_asset_id"].Equal(types.StringValue("19")) {
		t.Fatal(row)
	}
	const sound = `{"sound_id":"87","name":"quack","volume":0.2,"emoji_name":"🦆","available":true,"guild_id":"3","user":{"id":"22"}}`
	individual := readDataSource(t, NewSoundboardSoundDataSource(), `{"server_id":"3","sound_id":"87"}`, lookupResponse(t, "/guilds/3/soundboard-sounds/87", sound), "")
	sounds := readDataSource(t, NewSoundboardSoundsDataSource(), guild, lookupResponse(t, "/guilds/3/soundboard-sounds", `{"items":[`+sound+`]}`), "")
	if !individual["volume"].Equal(types.Float64Value(.2)) || !lookupRow(t, sounds, "sounds", 0)["creator_id"].Equal(types.StringValue("22")) {
		t.Fatal(individual, sounds)
	}
	defaults := readDataSource(t, NewSoundboardSoundsDataSource(), `{}`, lookupResponse(t, "/soundboard-default-sounds", `[{"sound_id":"1","name":"quack","volume":1,"available":true}]`), "")
	if !lookupRow(t, defaults, "sounds", 0)["guild_id"].IsNull() {
		t.Fatal(defaults)
	}
	const emoji = `{"id":"5","name":"ok","roles":["11","12"],"require_colons":true,"user":{"id":"22"}}`
	e := readDataSource(t, NewEmojiDataSource(), `{"server_id":"3","emoji_id":"5"}`, lookupResponse(t, "/guilds/3/emojis/5", emoji), "")
	es := readDataSource(t, NewEmojisDataSource(), guild, lookupResponse(t, "/guilds/3/emojis", "["+emoji+"]"), "")
	if !e["roles"].Equal(stringSetValue([]string{"11", "12"})) || !e["require_colons"].Equal(types.BoolValue(true)) || !lookupRow(t, es, "emojis", 0)["roles"].Equal(e["roles"]) {
		t.Fatal(e, es)
	}
}

func TestAccGuildExpressionSticker(t *testing.T) {
	sticker := map[string]any{"id": "7", "name": "wave", "format_type": 1, "type": 2, "description": "Hello", "tags": "wave", "available": true, "user": map[string]string{"id": "15"}}
	var writes []string
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		if q.Method != "GET" {
			writes = append(writes, q.Method)
		}
		switch q.Method + " " + q.URL.Path {
		case "POST /guilds/3/stickers":
			f, h, err := q.FormFile("file")
			if err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			defer f.Close()
			data, err := io.ReadAll(f)
			if err != nil || string(data) != "A" || h.Filename != "sticker.png" || h.Header.Get("Content-Type") != "image/png" || q.FormValue("tags") != "wave" || q.FormValue("description") != "Hello" {
				t.Error("wrong sticker multipart fields or file")
			}
			writeJSON(w, 201, sticker)
		case "PATCH /guilds/3/stickers/7":
			body := decodeObject(q)
			if desc, ok := body["description"]; !ok || desc != nil || len(body) != 1 {
				t.Errorf("expected null description, got %v", body)
			}
			maps.Copy(sticker, body)
			writeJSON(w, 200, sticker)
		case "GET /guilds/3/stickers/7":
			writeJSON(w, 200, sticker)
		case "DELETE /guilds/3/stickers/7":
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	const rn = "discord_sticker.example"
	const config = `resource "discord_sticker" "example" {
 server_id = "3"
 name = "wave"
 tags = "wave"
 description = "Hello"
 file_data_uri = "data:image/png;base64,QQ=="
}`
	noFile := strings.Replace(config, ` file_data_uri = "data:image/png;base64,QQ=="`, "", 1)
	cleared := strings.Replace(noFile, `"Hello"`, `""`, 1)
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: config, Check: resource.TestCheckResourceAttr(rn, "creator_id", "15")},
		{Config: noFile, ResourceName: rn, ImportState: true, ImportStateId: "3/7", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"file_data_uri"}},
		{Config: noFile},
		{Config: noFile, PlanOnly: true},
		{Config: cleared, Check: resource.TestCheckResourceAttr(rn, "description", "")},
		{Config: cleared, PlanOnly: true},
	}})
	if !slices.Equal(writes, []string{"POST", "PATCH", "DELETE"}) {
		t.Fatal(writes)
	}
}

func TestAccGuildExpressionSound(t *testing.T) {
	sound := map[string]any{"sound_id": "87", "name": "quack", "volume": .25, "emoji_id": "42", "available": true}
	writes := 0
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /guilds/3/soundboard-sounds/87":
			writeJSON(w, 200, sound)
		case "PATCH /guilds/3/soundboard-sounds/87":
			writes++
			body := decodeObject(q)
			_, hasID := body["emoji_id"]
			_, hasName := body["emoji_name"]
			if _, present := body["sound"]; present {
				t.Error("attempted to reupload audio")
			}
			switch writes {
			case 1:
				if hasID || hasName || len(body) != 1 || body["name"] != "wave" {
					t.Errorf("unmanaged settings changed %v", body)
				}
			case 2:
				if !hasID || body["emoji_id"] != nil || body["emoji_name"] != "👋" || body["volume"] != float64(0) {
					t.Errorf("wrong emoji switch %v", body)
				}
			case 3:
				if !hasID || !hasName || body["emoji_id"] != nil || body["emoji_name"] != nil {
					t.Errorf("emoji not cleared %v", body)
				}
			default:
				t.Errorf("unexpected write %v", body)
			}
			maps.Copy(sound, body)
			writeJSON(w, 200, sound)
		case "DELETE /guilds/3/soundboard-sounds/87":
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	config := func(name, extra string) string {
		return fmt.Sprintf(`resource "discord_soundboard_sound" "example" {
 server_id = "3"
 name = %q
 %s
}`, name, extra)
	}
	const rn = "discord_soundboard_sound.example"
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: config("quack", ""), ResourceName: rn, ImportState: true, ImportStateId: "3/87", ImportStatePersist: true},
		{Config: config("quack", ""), PlanOnly: true},
		{Config: config("wave", ""), Check: resource.TestCheckResourceAttr(rn, "volume", "0.25")},
		{Config: config("wave", "volume = 0\n emoji_name = \"👋\""), Check: resource.TestCheckNoResourceAttr(rn, "emoji_id")},
		{Config: config("wave", `emoji_name = ""`), Check: resource.TestCheckResourceAttr(rn, "emoji_name", "")},
		{Config: config("wave", `emoji_name = ""`), PlanOnly: true},
	}})
	if writes != 3 {
		t.Fatalf("expected 3 sound changes, got %d", writes)
	}
}

func TestAccGuildExpressionEmoji(t *testing.T) {
	emoji := map[string]any{"id": "5", "name": "yes", "roles": []string{"12"}, "available": true, "require_colons": true}
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /guilds/3/emojis/5":
			writeJSON(w, 200, emoji)
		case "PATCH /guilds/3/emojis/5":
			body := decodeObject(q)
			if roles, ok := body["roles"].([]any); !ok || len(roles) != 0 || len(body) != 1 {
				t.Errorf("expected empty array and no upload %v", body)
			}
			maps.Copy(emoji, body)
			writeJSON(w, 200, emoji)
		case "DELETE /guilds/3/emojis/5":
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	const base = `resource "discord_emoji" "example" {
 server_id = "3"
 name = "yes"
`
	const rn = "discord_emoji.example"
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: base + "}", ResourceName: rn, ImportState: true, ImportStateId: "3/5", ImportStatePersist: true},
		{Config: base + "}", PlanOnly: true},
		{Config: base + " roles = []\n}", Check: resource.TestCheckResourceAttr(rn, "roles.#", "0")},
		{Config: base + " roles = []\n}", PlanOnly: true},
	}})
}

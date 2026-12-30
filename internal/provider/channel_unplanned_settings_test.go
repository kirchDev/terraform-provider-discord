package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tftest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The state behind a saved plan can be older than the last edit in Discord.
// Send planned changes only, and stop if a value the plan keeps has moved.
func TestChannelUpdateSendsPlannedSettings(t *testing.T) {
	type object = map[string]any
	const drift = "changed since planning"
	parents := []string{"text", "news", "voice", "stage", "forum", "media"}
	topics := []string{"text", "news", "forum", "media"}
	calls := []string{"voice", "stage"}
	posts := []string{"forum", "media"}
	fields := func(o object) string {
		b, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for kind, spec := range map[string]struct {
		typ int
		new func() resource.Resource
	}{
		"text":     {channelTypeText, NewTextChannelResource},
		"news":     {channelTypeNews, NewNewsChannelResource},
		"voice":    {channelTypeVoice, NewVoiceChannelResource},
		"stage":    {channelTypeStage, NewStageChannelResource},
		"forum":    {channelTypeForum, NewForumChannelResource},
		"media":    {channelTypeMedia, NewMediaChannelResource},
		"category": {channelTypeCategory, NewCategoryChannelResource},
	} {
		for _, tc := range []struct {
			name                      string
			kinds                     []string
			prior, plan, config, live object
			want                      object
			problem                   string
			status                    int
		}{
			{name: "rename", want: object{"name": "new"}},
			{name: "late name", plan: object{"name": "old", "position": 4}, live: object{"name": "Later"}, problem: drift},
			{name: "late topic", kinds: topics, live: object{"topic": "Later"}, problem: drift},
			{name: "late ignored topic", kinds: topics, config: object{"topic": "Other"}, live: object{"topic": "Later"}, problem: drift},
			{name: "late topic removal", kinds: topics, live: object{"topic": nil}, problem: drift},
			{name: "late category", kinds: parents, live: object{"parent_id": "5"}, problem: drift},
			{name: "late ignored category", kinds: parents, config: object{"category": "6"}, live: object{"parent_id": "5"}, problem: drift},
			{name: "late nsfw", kinds: parents, live: object{"nsfw": true}, problem: drift},
			{name: "late slowmode", kinds: []string{"text", "voice", "stage", "forum", "media"}, live: object{"rate_limit_per_user": 9}, problem: drift},
			{name: "late bitrate", kinds: calls, live: object{"bitrate": 9000}, problem: drift},
			{name: "late user limit", kinds: calls, live: object{"user_limit": 9}, problem: drift},
			{name: "late video quality", kinds: calls, live: object{"video_quality_mode": 2}, problem: drift},
			{name: "late region", kinds: calls, live: object{"rtc_region": "other"}, problem: drift},
			{name: "late sort order", kinds: posts, live: object{"default_sort_order": 1}, problem: drift},
			{name: "late layout", kinds: []string{"forum"}, live: object{"default_forum_layout": 2}, problem: drift},
			{name: "late emoji", kinds: posts, live: object{"default_reaction_emoji": object{"emoji_id": "9", "emoji_name": nil}}, problem: drift},
			{name: "late archive time", kinds: topics, live: object{"default_auto_archive_duration": 60}, problem: drift},
			{name: "late thread slowmode", kinds: []string{"text", "forum", "media"}, live: object{"default_thread_rate_limit_per_user": 9}, problem: drift},

			{name: "topic", kinds: topics, plan: object{"name": "old", "topic": "New"}, want: object{"topic": "New"}},
			{name: "topic after a late edit", kinds: topics, plan: object{"name": "old", "topic": "New"}, live: object{"topic": "Later"}, want: object{"topic": "New"}},
			{name: "reset topic", kinds: topics, plan: object{"name": "old", "topic": nil}, want: object{"topic": nil}},
			{name: "empty topic", kinds: topics, plan: object{"name": "old", "topic": ""}, want: object{"topic": nil}},
			{name: "kept empty topic", kinds: topics, prior: object{"topic": ""}, plan: object{"topic": ""}, live: object{"topic": nil}, want: object{"name": "new"}},
			{name: "category", kinds: parents, plan: object{"name": "old", "category": "5"}, want: object{"parent_id": "5", "position": 3.0}},
			{name: "reset category", kinds: parents, plan: object{"name": "old", "category": nil}, want: object{"parent_id": nil, "position": 3.0}},
			{name: "empty category", kinds: parents, plan: object{"name": "old", "category": ""}, want: object{"parent_id": nil, "position": 3.0}},
			{name: "nsfw", kinds: parents, plan: object{"name": "old", "nsfw": true}, want: object{"nsfw": true}},
			{name: "reset nsfw", kinds: parents, prior: object{"nsfw": true}, plan: object{"name": "old", "nsfw": false}, live: object{"nsfw": true}, want: object{"nsfw": false}},
			{name: "reset slowmode", kinds: []string{"text", "voice", "stage", "forum", "media"}, plan: object{"name": "old", "rate_limit_per_user": 0}, want: object{"rate_limit_per_user": 0.0}},
			{name: "reset region", kinds: calls, plan: object{"name": "old", "rtc_region": nil}, want: object{"rtc_region": nil}},
			{name: "emoji kind", kinds: posts, plan: object{"name": "old", "default_reaction_emoji_id": "9", "default_reaction_emoji_name": nil},
				want: object{"default_reaction_emoji": object{"emoji_id": "9", "emoji_name": nil}}},
			{name: "reset emoji", kinds: posts, plan: object{"name": "old", "default_reaction_emoji_name": nil}, want: object{"default_reaction_emoji": nil}},

			// Moving a sibling in the same apply can shift this channel.
			{name: "shifted position", live: object{"position": 8}, want: object{"name": "new", "position": 3.0}},
			{name: "shifted ignored position", config: object{"position": 5}, live: object{"position": 8}, want: object{"name": "new"}},
			{name: "shifted omitted position", config: object{"position": nil}, live: object{"position": 8}, want: object{"name": "new"}},
			{name: "unreadable", status: http.StatusForbidden, problem: "Unable to verify Discord channel before update"},
			{name: "foreign guild", live: object{"guild_id": "99"}, problem: "Unable to verify Discord channel before update"},
			{name: "local change", kinds: []string{"text"}, prior: object{"sync_perms_with_category": true}, plan: object{"name": "old", "sync_perms_with_category": false}},
			{name: "late ignored tag setting", kinds: []string{"forum"}, prior: object{"default_tag_setting": "match_some"}, plan: object{"default_tag_setting": "match_some"},
				config: object{"default_tag_setting": "match_all"}, live: object{"default_tag_setting": "match_all"}, problem: "Unconfirmed forum tag setting"},
			{name: "ignored tag setting", kinds: []string{"forum"}, prior: object{"default_tag_setting": "match_some"}, plan: object{"default_tag_setting": "match_some"},
				config: object{"default_tag_setting": "match_all"}, live: object{"default_tag_setting": "match_some"}, want: object{"name": "new"}},
		} {
			if tc.kinds != nil && !slices.Contains(tc.kinds, kind) {
				continue
			}
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				state := object{"id": "7", "server_id": "3", "name": "old", "position": 3}
				live := object{"id": "7", "guild_id": "3", "type": spec.typ, "name": "old", "position": 3, "flags": 0}
				both := func(o object) { maps.Copy(state, o); maps.Copy(live, o) }
				if slices.Contains(parents, kind) {
					both(object{"nsfw": false})
					state["category"], live["parent_id"] = "4", "4"
				}
				if slices.Contains(topics, kind) {
					both(object{"topic": "Old", "default_auto_archive_duration": 1440, "default_thread_rate_limit_per_user": 5})
				}
				if slices.Contains(calls, kind) {
					both(object{"bitrate": 64000, "user_limit": 5, "video_quality_mode": 1, "rtc_region": "here"})
				}
				if slices.Contains(posts, kind) {
					both(object{"default_sort_order": 0})
					state["default_reaction_emoji_name"] = "👍"
					live["default_reaction_emoji"] = object{"emoji_id": nil, "emoji_name": "👍"}
					live["available_tags"] = []any{}
				}
				if kind != "news" && kind != "category" {
					both(object{"rate_limit_per_user": 5})
				}
				if kind == "forum" {
					both(object{"default_forum_layout": 1})
				}
				maps.Copy(state, tc.prior)
				plan := maps.Clone(state)
				plan["name"] = "new"
				maps.Copy(plan, tc.plan)
				config := maps.Clone(plan)
				maps.Copy(config, tc.config)
				maps.Copy(live, tc.live)

				r := spec.new()
				var methods []string
				var sent object
				mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
					methods = append(methods, q.Method)
					if q.URL.Path != "/channels/7" {
						t.Errorf("unexpected route %s", q.URL.Path)
					}
					if tc.status != 0 {
						w.WriteHeader(tc.status)
						return
					}
					if q.Method == http.MethodPatch {
						sent = decodeObject(q)
						maps.Copy(live, sent)
					}
					writeJSON(w, http.StatusOK, live)
				})
				prior := resourceState(t, r, fields(state))
				resp := resource.UpdateResponse{State: prior}
				r.Update(t.Context(), resource.UpdateRequest{
					State: prior, Config: tfsdk.Config(resourceState(t, r, fields(config))), Plan: tfsdk.Plan(resourceState(t, r, fields(plan))),
				}, &resp)
				var position types.Int64
				if d := resp.State.GetAttribute(t.Context(), path.Root("position"), &position); d.HasError() || position.ValueInt64() != 3 && tc.name != "late name" {
					t.Errorf("position = %v: %v", position, d)
				}
				calls := []string{"GET", "PATCH", "GET"}
				switch {
				case tc.problem != "":
					calls = calls[:1]
				case tc.want == nil:
					calls = []string{"GET", "GET"}
				}
				if kind == "category" && tc.name == "shifted omitted position" {
					calls = calls[1:] // The new name leaves nothing to compare.
				}
				if !slices.Equal(methods, calls) || !reflect.DeepEqual(sent, tc.want) {
					t.Errorf("got %v with %v, want %v with %v", methods, sent, calls, tc.want)
				}
				if problem := fmt.Sprint(resp.Diagnostics.Errors()); resp.Diagnostics.HasError() != (tc.problem != "") || !strings.Contains(problem, tc.problem) || strings.Contains(problem, "Later") {
					t.Errorf("unexpected diagnostics: %s", problem)
				}
			})
		}
	}
}

// Moving one channel shifts the others in this mock. Only a configured
// position is restored. The others settle with the refresh of the next plan.
func TestAccChannelPositionShift(t *testing.T) {
	var mu sync.Mutex
	channels := map[string]map[string]any{}
	edits := map[string][]map[string]any{}
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id := strings.TrimPrefix(q.URL.Path, "/channels/")
		channel := channels[id]
		switch {
		case q.Method == http.MethodPost && q.URL.Path == "/guilds/3/channels":
			channel = decodeObject(q)
			id = map[string]string{"moved": "11", "omitted": "12", "ignored": "13", "configured": "14"}[channel["name"].(string)]
			if id == "" || channels[id] != nil {
				t.Errorf("unexpected create %v", channel)
			}
			maps.Copy(channel, map[string]any{"id": id, "guild_id": "3", "flags": 0, "permission_overwrites": []any{}})
			if channel["position"] == nil {
				channel["position"] = 5
			}
			channels[id] = channel
		case channel != nil && q.Method == http.MethodPatch:
			body := decodeObject(q)
			maps.Copy(channel, body)
			edits[id] = append(edits[id], body)
			if id == "11" {
				for _, other := range []string{"12", "13", "14"} {
					channels[other]["position"] = 6
				}
			}
		case channel != nil && (q.Method == http.MethodGet || q.Method == http.MethodDelete):
		default:
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, channel)
	})
	config := func(suffix string, moved, ignored int) string {
		return fmt.Sprintf(`
resource "discord_text_channel" "moved" {
  server_id = "3"
  name      = "moved"
  position  = %[2]d
}
resource "discord_text_channel" "omitted" {
  server_id  = "3"
  name       = "omitted%[1]s"
  depends_on = [discord_text_channel.moved]
}
resource "discord_forum_channel" "ignored" {
  server_id  = "3"
  name       = "ignored%[1]s"
  position   = %[3]d
  depends_on = [discord_text_channel.moved]
  lifecycle { ignore_changes = [position] }
}
resource "discord_text_channel" "configured" {
  server_id  = "3"
  name       = "configured%[1]s"
  position   = 5
  depends_on = [discord_text_channel.moved]
}`, suffix, moved, ignored)
	}
	check := func(omitted, ignored string) tftest.TestCheckFunc {
		return tftest.ComposeAggregateTestCheckFunc(
			tftest.TestCheckResourceAttr("discord_text_channel.omitted", "position", omitted),
			tftest.TestCheckResourceAttr("discord_forum_channel.ignored", "position", ignored),
			tftest.TestCheckResourceAttr("discord_text_channel.configured", "position", "5"),
		)
	}
	tftest.Test(t, tftest.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []tftest.TestStep{
		{Config: config("", 1, 5), Check: check("5", "5")},
		// Each step also requires an empty plan after a refresh.
		{Config: config("-new", 2, 9), Check: check("5", "5")},
		{RefreshState: true, Check: check("6", "6")},
	}})
	want := map[string][]map[string]any{
		"11": {{"position": 2.0}},
		"12": {{"name": "omitted-new"}},
		"13": {{"name": "ignored-new"}},
		"14": {{"name": "configured-new", "position": 5.0}},
	}
	if !reflect.DeepEqual(edits, want) {
		t.Errorf("edits = %v, want %v", edits, want)
	}
}

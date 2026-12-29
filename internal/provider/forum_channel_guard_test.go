package provider

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Every update below also changes the name and a flag. A stale tag list must
// stop the entire request, including unrelated changes and permission copies.
func TestPostChannelTagGuard(t *testing.T) {
	const (
		one       = `{"id":"9007199254740993","name":"Help","moderated":false}`
		two       = `{"id":"9007199254740995","name":"Closed","moderated":true,"emoji_name":"✅"}`
		first     = `{"key":"a","id":"9007199254740993","name":"Help","moderated":false}`
		second    = `{"key":"b","id":"9007199254740995","name":"Closed","moderated":true,"emoji_name":"✅"}`
		priorTags = "[" + first + "," + second + "]"
		edited    = "[" + second + "]"
	)
	for _, kind := range []int{channelTypeForum, channelTypeMedia} {
		for _, tc := range []struct {
			name, planned, live, key string
		}{
			{"append", priorTags, "[" + one + "," + two + `,{"id":"10","name":"private"}]`, "a"},
			{"remove", edited, "[" + two + "]", "b"},
			{"reorder", "[]", "[" + two + "," + one + "]", "b"},
			{"rename", edited, `[{"id":"9007199254740993","name":"private"},` + two + "]", "a"},
			{"replace", edited, `[{"id":"10","name":"Help"},` + two + "]", "10"},
			{"moderation", edited, `[{"id":"9007199254740993","name":"Help","moderated":true},` + two + "]", "a"},
			{"emoji", edited, `[{"id":"9007199254740993","name":"Help","emoji_id":"123"},` + two + "]", "a"},
			{"cleared", edited, "[]", ""},
			{"missing-list", edited, "", ""},
			{"null-list", edited, "null", ""},
			{"duplicate", edited, "[" + one + "," + one + "]", ""},
			{"missing-id", edited, `[{"name":"private"}]`, ""},
			{"foreign-channel", edited, "[" + one + "," + two + "]", ""},
			{"foreign-guild", edited, "[" + one + "," + two + "]", ""},
			{"foreign-type", edited, "[" + one + "," + two + "]", ""},
			{"denied", edited, "", ""},
		} {
			t.Run(fmt.Sprintf("%d/%s", kind, tc.name), func(t *testing.T) {
				r := NewForumChannelResource()
				if kind == channelTypeMedia {
					r = NewMediaChannelResource()
				}
				var gets, writes atomic.Int32
				mockResource(t, r, func(w http.ResponseWriter, req *http.Request) {
					if req.Method != "GET" || req.URL.Path != "/channels/7" {
						writes.Add(1)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					gets.Add(1)
					id, guild, typ := "7", "3", kind
					switch tc.name {
					case "foreign-channel":
						id = "8"
					case "foreign-guild":
						guild = "4"
					case "foreign-type":
						typ = channelTypeText
					case "denied":
						http.Error(w, `{"code":50013,"message":"private"}`, http.StatusForbidden)
						return
					}
					extra := ""
					if tc.live != "" {
						extra = `,"available_tags":` + tc.live
					}
					fmt.Fprintf(w, `{"id":%q,"guild_id":%q,"type":%d,"name":"old","flags":0%s}`, id, guild, typ, extra)
				})
				prior := resourceState(t, r, `{"id":"7","server_id":"3","name":"old","available_tags":`+priorTags+`}`)
				plan := resourceState(t, r, `{"id":"7","server_id":"3","name":"renamed","require_tag":true,"available_tags":`+tc.planned+`}`)
				resp := resource.UpdateResponse{State: prior}
				r.Update(t.Context(), resource.UpdateRequest{State: prior, Config: tfsdk.Config(plan), Plan: tfsdk.Plan(plan)}, &resp)
				detail := fmt.Sprint(resp.Diagnostics)
				if !resp.Diagnostics.HasError() || gets.Load() != 1 || writes.Load() != 0 || strings.Contains(detail, "private") {
					t.Fatalf("unsafe update: reads=%d writes=%d diagnostics=%s", gets.Load(), writes.Load(), detail)
				}
				if tc.key == "" && tc.name != "cleared" {
					if !resp.State.Raw.Equal(prior.Raw) {
						t.Error("unverified response changed state")
					}
					return
				}
				if !strings.Contains(detail, "Channel tags changed") || !strings.Contains(detail, "new plan") {
					t.Errorf("missing recovery advice: %s", detail)
				}
				got := r.(*forumChannelResource).model()
				if d := resp.State.Get(t.Context(), got); d.HasError() {
					t.Fatal(d)
				}
				fields := got.fields()
				tags := fields.AvailableTags.Elements()
				if fields.ID.ValueString() != "7" || fields.Name.ValueString() != "old" || !known(fields.AvailableTags) ||
					(tc.key == "") != (len(tags) == 0) || len(tags) > 0 && tags[0].(types.Object).Attributes()["key"].(types.String).ValueString() != tc.key {
					t.Errorf("did not preserve the verified channel and tag keys: %v", fields)
				}
			})
		}
	}
}

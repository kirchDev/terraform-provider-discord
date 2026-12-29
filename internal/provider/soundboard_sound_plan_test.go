package provider

import (
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSoundboardSoundIgnoredEmojiUpdate(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		id, emoji    *string
	}{
		{"ignore custom emoji", `"emoji_id":"99"`, nil, new("👋")},
		{"ignore Unicode emoji", `"emoji_name":"🎶"`, new("42"), nil},
		{"ignore reset", `"emoji_name":""`, new("42"), nil},
		{"ignore initial assignment", `"emoji_id":"99"`, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewSoundboardSoundResource()
			var patches atomic.Int32
			sound := map[string]any{"sound_id": "87", "name": "first", "emoji_id": tc.id, "emoji_name": tc.emoji}
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.RequestURI() {
				case "PATCH /guilds/3/soundboard-sounds/87":
					body := decodeObject(q)
					if patches.Add(1) != 1 || !reflect.DeepEqual(body, map[string]any{"name": "second"}) {
						t.Error("the rename must leave both emoji fields alone")
					}
					maps.Copy(sound, body)
					w.WriteHeader(204)
				case "GET /guilds/3/soundboard-sounds/87":
					writeJSON(w, 200, sound)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			before := resourceState(t, r, `{"server_id":"3","id":"87","name":"first"}`)
			id, name := types.StringPointerValue(tc.id), types.StringPointerValue(tc.emoji)
			ctx := t.Context()
			if before.SetAttribute(ctx, path.Root("emoji_id"), id).HasError() || before.SetAttribute(ctx, path.Root("emoji_name"), name).HasError() {
				t.Fatal("invalid prior emoji")
			}
			config := resourceState(t, r, fmt.Sprintf(`{"server_id":"3","name":"second",%s}`, tc.config))
			plan := tfsdk.Plan(resourceState(t, r, `{"server_id":"3","id":"87","name":"second"}`))
			// Ignoring an originally null selector leaves both computed fields unknown.
			for _, k := range []string{"emoji_id", "emoji_name"} {
				if d := plan.SetAttribute(ctx, path.Root(k), types.StringUnknown()); d.HasError() {
					t.Fatal(d)
				}
			}
			resp := resource.UpdateResponse{State: before}
			r.Update(ctx, resource.UpdateRequest{State: before, Config: tfsdk.Config(config), Plan: plan}, &resp)
			var got soundboardSoundResourceModel
			if resp.Diagnostics.HasError() || patches.Load() != 1 || resp.State.Get(ctx, &got).HasError() ||
				got.Name.ValueString() != "second" || !got.EmojiID.Equal(id) || !got.EmojiName.Equal(name) {
				t.Fatal("the sound must retain its original emoji after the rename")
			}
		})
	}
}

func TestSoundboardSoundPlanWithIgnoredSelector(t *testing.T) {
	for _, tc := range []struct {
		name, before, effective, raw string
		conflict                     bool
	}{
		{"keep custom ID and select Unicode", `"emoji_id":"42"`, `"emoji_id":"42","emoji_name":"🎶"`, `"emoji_name":"🎶"`, true},
		{"keep Unicode and select custom ID", `"emoji_name":"👋"`, `"emoji_name":"👋","emoji_id":"99"`, `"emoji_id":"99"`, true},
		{"keep custom ID and reset", `"emoji_id":"42"`, `"emoji_id":"42","emoji_name":""`, `"emoji_name":""`, true},
		{"keep the previous reset marker", `"emoji_name":""`, `"emoji_name":"","emoji_id":"99"`, `"emoji_id":"99"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewSoundboardSoundResource()
			before := resourceState(t, r, `{"server_id":"3","id":"87","name":"first",`+tc.before+`}`)
			// The planning RPC receives configuration after lifecycle filtering.
			cfg := resourceState(t, r, `{"server_id":"3","name":"second",`+tc.effective+`}`)
			plan := tfsdk.Plan(resourceState(t, r, `{"server_id":"3","id":"87","name":"second",`+tc.effective+`}`))
			req := resource.ModifyPlanRequest{State: before, Config: tfsdk.Config(cfg), Plan: plan}
			resp := resource.ModifyPlanResponse{Plan: plan}
			r.(resource.ResourceWithModifyPlan).ModifyPlan(t.Context(), req, &resp)
			if resp.Diagnostics.HasError() || (resp.Diagnostics.WarningsCount() > 0) != tc.conflict {
				t.Errorf("unexpected emoji plan diagnostics: %v", resp.Diagnostics)
			}
			if !tc.conflict {
				return
			}

			// A previously saved plan can still contain the conflicting pair.
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				t.Errorf("the conflicting plan must stop before any API request: %s %s", q.Method, q.URL)
				w.WriteHeader(400)
			})
			raw := resourceState(t, r, `{"server_id":"3","name":"second",`+tc.raw+`}`)
			update := resource.UpdateResponse{State: before}
			r.Update(t.Context(), resource.UpdateRequest{State: before, Config: tfsdk.Config(raw), Plan: plan}, &update)
			if !update.Diagnostics.HasError() || !update.State.Raw.Equal(before.Raw) {
				t.Fatal("a conflicting saved plan must preserve state")
			}
		})
	}
}

func TestSoundboardSoundResetConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name, before, config, reply string
		send, fail                  bool
	}{
		{"explicit reset", `"emoji_id":"42"`, `"emoji_name":""`, `"emoji_id":null,"emoji_name":null`, true, false},
		{"marker only", `"emoji_id":null`, `"emoji_name":""`, `"emoji_id":null,"emoji_name":null`, false, false},
		{"missing name", `"emoji_id":"42"`, `"emoji_name":""`, `"emoji_id":null`, true, true},
		{"missing ID", `"emoji_id":"42"`, `"emoji_name":""`, `"emoji_name":null`, true, true},
		{"old ID", `"emoji_id":"42"`, `"emoji_name":""`, `"emoji_id":"42","emoji_name":null`, true, true},
		{"unexpected Unicode", `"emoji_id":"42"`, `"emoji_name":""`, `"emoji_id":null,"emoji_name":"🎶"`, true, true},
		{"inherited marker", `"emoji_id":"99","emoji_name":""`, `"emoji_name":null`, "", false, true},
		{"ignored value over marker", `"emoji_id":"99","emoji_name":""`, `"emoji_name":"🎶"`, "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewSoundboardSoundResource()
			var patches atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.RequestURI() {
				case "PATCH /guilds/3/soundboard-sounds/87":
					if patches.Add(1) != 1 || !reflect.DeepEqual(decodeObject(q), map[string]any{"emoji_id": nil, "emoji_name": nil}) {
						t.Error("expected a single explicit reset")
					}
					w.WriteHeader(204)
				case "GET /guilds/3/soundboard-sounds/87":
					if tc.reply == "" {
						t.Error("an inherited marker cannot authorize a change")
					}
					fmt.Fprintf(w, `{"sound_id":"87","name":"first",%s}`, tc.reply)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			before := resourceState(t, r, `{"server_id":"3","id":"87","name":"first",`+tc.before+`}`)
			config := resourceState(t, r, `{"server_id":"3","name":"first",`+tc.config+`}`)
			plan := resourceState(t, r, `{"server_id":"3","id":"87","name":"first","emoji_name":""}`)
			resp := resource.UpdateResponse{State: before}
			r.Update(t.Context(), resource.UpdateRequest{State: before, Config: tfsdk.Config(config), Plan: tfsdk.Plan(plan)}, &resp)
			if (patches.Load() == 1) != tc.send || resp.Diagnostics.HasError() != tc.fail {
				t.Fatalf("unexpected reset result: %v", resp.Diagnostics)
			}
			if tc.fail {
				if !resp.State.Raw.Equal(before.Raw) {
					t.Fatal("an unconfirmed reset must not record a successful change")
				}
				return
			}
			var got soundboardSoundResourceModel
			if resp.State.Get(t.Context(), &got).HasError() || !got.EmojiID.IsNull() || !got.EmojiName.Equal(types.StringValue("")) {
				t.Fatal("a confirmed reset must keep its empty string in state")
			}
		})
	}
}

func TestSoundboardSoundIncompleteEmojiPlan(t *testing.T) {
	r := NewSoundboardSoundResource()
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		t.Errorf("an unknown counterpart must not be cleared: %s %s", q.Method, q.URL)
		w.WriteHeader(400)
	})
	before := resourceState(t, r, `{"server_id":"3","id":"87","name":"first","emoji_name":"👋"}`)
	config := resourceState(t, r, `{"server_id":"3","name":"second","emoji_id":"99"}`)
	plan := tfsdk.Plan(resourceState(t, r, `{"server_id":"3","id":"87","name":"second","emoji_id":"99"}`))
	if d := plan.SetAttribute(t.Context(), path.Root("emoji_name"), types.StringUnknown()); d.HasError() {
		t.Fatal(d)
	}
	resp := resource.UpdateResponse{State: before}
	r.Update(t.Context(), resource.UpdateRequest{State: before, Config: tfsdk.Config(config), Plan: plan}, &resp)
	if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(before.Raw) {
		t.Fatal("a partially known emoji change must stop before updating the sound")
	}
}

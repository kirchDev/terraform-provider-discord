package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func TestGuildChannelSettingsValidation(t *testing.T) {
	for _, kind := range []string{"text", "voice", "news", "forum", "media"} {
		assertResourceValidation(t, kind+"_channel", `{"name":"test","server_id":"1","is_spoiler_channel":true,"nsfw":true}`, "Conflicting channel settings")
	}
	for _, tc := range []struct{ kind, fields, want string }{
		{"stage", `"bitrate":64000,"user_limit":10000,"rate_limit_per_user":21600,"nsfw":true`, ""},
		{"stage", `"bitrate":64001`, "must be between"},
		{"stage", `"user_limit":10001`, "must be between"},
		{"voice", `"bitrate":7999`, "must be between"},
		{"voice", `"user_limit":100`, "must be between"},
		{"voice", `"bitrate":384000,"user_limit":99,"rate_limit_per_user":0`, ""},
		{"text", `"default_thread_rate_limit_per_user":21601`, "must be between"},
		{"news", `"default_thread_rate_limit_per_user":-1`, "must be between"},
		{"forum", `"default_reaction_emoji_id":"123","default_reaction_emoji_name":"❤️"`, "Conflicting default reaction"},
		{"media", `"available_tags":[{"key":"wow","name":"Wow","emoji_id":"5","emoji_name":"❤️"}]`, "Conflicting tag emoji"},
		{"media", `"rate_limit_per_user":21601`, "must be between"},
		{"media", `"default_auto_archive_duration":42`, "must be one of"},
	} {
		assertResourceValidation(t, tc.kind+"_channel", `{"name":"test","server_id":"1",`+tc.fields+"}", tc.want)
	}
}

func TestGuildChannelReadIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, kind, problem string
		r                   fwresource.Resource
	}{
		{"text", `,"type":0`, "", NewTextChannelResource()},
		{"voice", `,"type":2`, "", NewVoiceChannelResource()},
		{"category", `,"type":4`, "", NewCategoryChannelResource()},
		{"news", `,"type":5`, "", NewNewsChannelResource()},
		{"stage", `,"type":13`, "", NewStageChannelResource()},
		{"media", `,"type":16`, "", NewMediaChannelResource()},
		{"missing", "", "missing or invalid channel type", NewTextChannelResource()},
		{"null", `,"type":null`, "missing or invalid channel type", NewTextChannelResource()},
		{"negative", `,"type":-2`, "missing or invalid channel type", NewTextChannelResource()},
		{"missing on voice", "", "missing or invalid channel type", NewVoiceChannelResource()},
		{"missing on media", "", "missing or invalid channel type", NewMediaChannelResource()},
		{"null on media", `,"type":null`, "missing or invalid channel type", NewMediaChannelResource()},
		{"text instead of media", `,"type":0`, "has type 0, expected type 16", NewMediaChannelResource()},
		{"wrong type", `,"type":2`, "has type 2, expected type 0", NewTextChannelResource()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			reply := `{"id":"7","guild_id":"3","name":"general","position":0,"flags":0` + tc.kind + "}"
			mockResource(t, tc.r, lookupResponse(t, "/channels/7", reply))
			imported := fwresource.ImportStateResponse{State: resourceState(t, tc.r, "null")}
			tc.r.(fwresource.ResourceWithImportState).ImportState(ctx, fwresource.ImportStateRequest{ID: "7"}, &imported)
			if imported.Diagnostics.HasError() {
				t.Fatal(imported.Diagnostics)
			}
			existing := resourceState(t, tc.r, `{"id":"7","server_id":"3","name":"original"}`)
			for name, prior := range map[string]tfsdk.State{"import": imported.State, "refresh": existing} {
				resp := fwresource.ReadResponse{State: prior}
				tc.r.Read(ctx, fwresource.ReadRequest{State: prior}, &resp)
				if tc.problem != "" {
					text := fmt.Sprint(resp.Diagnostics.Errors())
					if !strings.Contains(text, tc.problem) || strings.Contains(text, "general") || !resp.State.Raw.Equal(prior.Raw) {
						t.Errorf("%s changed state=%v, diagnostics=%v", name, !resp.State.Raw.Equal(prior.Raw), resp.Diagnostics)
					}
					continue
				}
				var guild, channel types.String
				if resp.Diagnostics.HasError() || resp.State.GetAttribute(ctx, path.Root("server_id"), &guild).HasError() || guild.ValueString() != "3" ||
					resp.State.GetAttribute(ctx, path.Root("name"), &channel).HasError() || channel.ValueString() != "general" {
					t.Errorf("%s failed to read a valid channel: %v", name, resp.Diagnostics)
				}
			}
		})
	}
}

func TestTextChannelCreateKeepsIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, post, get string
		fail            bool
	}{
		{"missing then confirmed", "", `,"type":0`, false},
		{"null then missing", `,"type":null`, "", true},
		{"confirmed then null", `,"type":0`, `,"type":null`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewTextChannelResource()
			var reads atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				kind := tc.get
				switch q.Method + " " + q.URL.RequestURI() {
				case "POST /guilds/3/channels":
					kind = tc.post
					w.WriteHeader(http.StatusCreated)
				case "GET /channels/7":
					reads.Add(1)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
				}
				fmt.Fprintf(w, `{"id":"7","guild_id":"3","name":"general","position":0,"flags":0%s}`, kind)
			})
			cfg := resourceState(t, r, `{"server_id":"3","name":"general"}`)
			resp := fwresource.CreateResponse{State: resourceState(t, r, "null")}
			r.Create(t.Context(), fwresource.CreateRequest{Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg)}, &resp)
			if got := reads.Load(); got != 1 {
				t.Fatalf("got %d channel GETs without permission sync, want 1", got)
			}
			var m textChannelResourceModel
			if resp.State.Get(t.Context(), &m).HasError() || m.ID.ValueString() != "7" || m.ServerID.ValueString() != "3" || resp.Diagnostics.HasError() != tc.fail {
				t.Fatalf("unexpected create result, ID=%s, guild=%s, diagnostics=%v", m.ID, m.ServerID, resp.Diagnostics)
			}
		})
	}
}

func TestTextChannelCreateConfirmsBeforeSync(t *testing.T) {
	const (
		post   = "POST /guilds/3/channels"
		read   = "GET /channels/7"
		parent = "GET /channels/4"
		patch  = "PATCH /channels/7"
		base   = `{"id":"7","guild_id":"3","name":"general","position":0,"flags":0,"parent_id":"4"`
		text   = base + `,"type":0}`
		absent = base + `}`
		null   = base + `,"type":null}`
	)
	normal := []string{post, parent, patch, read}
	confirmed := []string{post, read, parent, patch, read}
	stopped := []string{post, read}
	rejected := []string{post}
	for _, tc := range []struct {
		name, created, channel string
		status                 int
		calls                  []string
		problem                string
	}{
		{"explicit text", text, text, 200, normal, ""},
		{"zero then null", base + `,"type":0,"type":null}`, text, 200, normal, ""},
		{"null then zero", base + `,"type":null,"type":0}`, text, 200, normal, ""},
		{"missing then text", absent, text, 200, confirmed, ""},
		{"null then text", null, text, 200, confirmed, ""},
		{"missing on both", absent, absent, 200, stopped, "Unable to verify"},
		{"null on both", null, null, 200, stopped, "Unable to verify"},
		{"wrong type", absent, base + `,"type":5}`, 200, stopped, "Unable to verify"},
		{"wrong ID", null, `{"id":"8","guild_id":"3","type":0}`, 200, stopped, "Unable to verify"},
		{"wrong guild", absent, `{"id":"7","guild_id":"9","type":0}`, 200, stopped, "Unable to verify"},
		{"invalid JSON", null, `{"id":`, 200, stopped, "Unable to verify"},
		{"forbidden", absent, `{"code":50013,"message":"private"}`, 403, stopped, "HTTP 403"},
		{"not found", null, `{"code":10003,"message":"private"}`, 404, stopped, "HTTP 404"},
		{"missing after sync", text, absent, 200, normal, "missing or invalid channel type"},
		{"wrong POST type", base + `,"type":5}`, "", 200, rejected, "Unexpected Discord channel identity"},
		{"wrong type then null", base + `,"type":5,"type":null}`, text, 200, rejected, "Unexpected Discord channel identity"},
		{"negative then null", base + `,"type":-1,"type":null}`, text, 200, rejected, "Unexpected Discord channel identity"},
		{"wrong POST guild", `{"id":"7","guild_id":"9"}`, "", 200, rejected, "Unexpected Discord channel identity"},
		{"invalid POST ID", `{"id":"bad","guild_id":"3","type":null}`, "", 200, rejected, "Unexpected Discord channel identity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewTextChannelResource()
			var mu sync.Mutex
			var calls []string
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				call := q.Method + " " + q.URL.RequestURI()
				calls = append(calls, call)
				switch call {
				case post:
					w.WriteHeader(http.StatusCreated)
					fmt.Fprint(w, tc.created)
				case read:
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.channel)
				case parent:
					fmt.Fprint(w, `{"id":"4","guild_id":"3","type":4,"permission_overwrites":[]}`)
				case patch:
					fmt.Fprint(w, text)
				default:
					t.Errorf("unexpected request %s", call)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			cfg := resourceState(t, r, `{"server_id":"3","name":"general","category":"4","sync_perms_with_category":true}`)
			resp := fwresource.CreateResponse{State: resourceState(t, r, "null")}
			r.Create(t.Context(), fwresource.CreateRequest{Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg)}, &resp)
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(calls, tc.calls) {
				t.Errorf("got %q, want %q", calls, tc.calls)
			}
			if tc.problem != "" {
				detail := fmt.Sprint(resp.Diagnostics.Errors())
				want := `{"id":"7","server_id":"3"}`
				if len(tc.calls) == 1 {
					want = "null"
				}
				if !strings.Contains(detail, tc.problem) || strings.Contains(detail, "private") || !resp.State.Raw.Equal(resourceState(t, r, want).Raw) {
					t.Fatalf("expected %s and %q, got %v, %v", want, tc.problem, resp.State.Raw, resp.Diagnostics)
				}
				return
			}
			var m textChannelResourceModel
			if resp.Diagnostics.HasError() || resp.State.Get(t.Context(), &m).HasError() || m.ID.ValueString() != "7" || m.ServerID.ValueString() != "3" || m.Name.ValueString() != "general" {
				t.Fatalf("unexpected state or diagnostics: %v, %v", resp.State.Raw, resp.Diagnostics)
			}
		})
	}
}

func TestChannelOrderHiddenChannels(t *testing.T) {
	for _, tc := range []struct {
		code    int
		body    string
		count   int
		problem string
	}{
		{403, `{"code":50001,"message":"Missing access"}`, 2, "VIEW_CHANNEL"},
		{404, `{"code":10003,"message":"Unknown Channel"}`, 1, ""},
		{200, `{"id":"6","guild_id":"3","position":2}`, 2, ""},
		{200, `{"id":"6","guild_id":"4","position":2}`, 2, "not in this guild"},
	} {
		t.Run(fmt.Sprint(tc.code), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /guilds/3/channels":
					fmt.Fprint(w, `[{"id":"5","position":1}]`)
				case "GET /channels/6":
					w.WriteHeader(tc.code)
					fmt.Fprint(w, tc.body)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(400)
				}
			}))
			defer server.Close()
			r := channelOrderResource{client: client.New(server.URL, "test", "")}
			ids, d := types.ListValueFrom(t.Context(), types.StringType, []string{"5", "6"})
			if d.HasError() {
				t.Fatal(d)
			}
			m := channelOrderResourceModel{ServerID: types.StringValue("3"), ChannelIDs: ids}
			err := r.readInto(t.Context(), &m)
			if tc.problem != "" && (err == nil || !strings.Contains(err.Error(), tc.problem)) || tc.problem == "" && err != nil || len(m.ChannelIDs.Elements()) != tc.count {
				t.Fatalf("unexpected state %v, error %v", m.ChannelIDs, err)
			}
			if err := r.apply(t.Context(), &channelOrderResourceModel{ServerID: m.ServerID, ChannelIDs: ids}); err == nil || !strings.Contains(err.Error(), "VIEW_CHANNEL") {
				t.Fatalf("ordering invisible channel: %v", err)
			}
		})
	}
}

func TestAccMediaChannelPostSettings(t *testing.T) {
	m := newMockDiscord(t)
	const rn = "discord_media_channel.test"
	const create = `
resource "discord_media_channel" "test" {
 server_id = "3"
 name = "screenshots"
 category = "4"
 topic = "Share your best captures"
 is_spoiler_channel = true
 require_tag = true
 hide_media_download_options = true
 default_reaction_emoji_name = "❤️"
 default_sort_order = 1
 default_auto_archive_duration = 1440
 rate_limit_per_user = 10
 default_thread_rate_limit_per_user = 2
 available_tags = [{key = "pvp", name = "PVP"}]
}
`
	const update = `
resource "discord_media_channel" "test" {
 server_id = "3"
 name = "screenshots"
 nsfw = true
 is_spoiler_channel = false
 hide_media_download_options = false
 available_tags = [{key = "pvp", name = "Combat"}]
}
`
	const external = 1 << 25
	var id, tag string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: create, Check: resource.ComposeAggregateTestCheckFunc(
				captureAttr(rn, "id", &id), captureAttr(rn, "available_tags.0.id", &tag),
				resource.TestCheckResourceAttr(rn, "is_spoiler_channel", "true"),
				resource.TestCheckResourceAttr(rn, "default_auto_archive_duration", "1440"),
				resource.TestCheckResourceAttr(rn, "default_reaction_emoji_name", "❤️"),
				func(*terraform.State) error {
					b := m.lastChannelPost()
					if _, ok := b["nsfw"]; ok || b["flags"] != float64(1<<21|1<<15|16) || b["type"] != float64(16) || b["rate_limit_per_user"] != float64(10) {
						return fmt.Errorf("unexpected media channel POST %v", b)
					}
					return nil
				},
			)},
			{Config: create, PlanOnly: true},
			{ResourceName: rn, ImportState: true, ImportStateIdFunc: importIDFunc(rn, "id"), ImportStateVerify: true, ImportStateVerifyIgnore: []string{"sync_perms_with_category", "available_tags.0.key"}},
			{Config: update, PreConfig: func() { m.setChannelFlags(id, m.channelFlags(id)|external) }, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "require_tag", "true"),
				resource.TestCheckResourceAttr(rn, "nsfw", "true"),
				resource.TestCheckNoResourceAttr(rn, "topic"),
				resource.TestCheckNoResourceAttr(rn, "category"),
				resource.TestCheckNoResourceAttr(rn, "default_reaction_emoji_name"),
				func(*terraform.State) error {
					if got := m.channelFlags(id); got != external|16 {
						return fmt.Errorf("lost unrelated flags: %d", got)
					}
					ids := m.forumTagIDsSent(id)
					if len(ids) != 1 || len(ids[0]) != 1 || ids[0][0] != tag {
						return fmt.Errorf("tag ID %q not preserved: %v", tag, ids)
					}
					m.mu.Lock()
					defer m.mu.Unlock()
					for _, patch := range m.channelPatches[id] {
						if _, ok := patch["type"]; ok {
							return fmt.Errorf("type sent on PATCH: %v", patch)
						}
					}
					return nil
				})},
			{Config: update, PlanOnly: true},
		},
	})
}

func TestAccGuildChannelDefaults(t *testing.T) {
	m := newMockDiscord(t)
	const first = `
resource "discord_stage_channel" "stage" {
 server_id = "3"
 name = "stage"
 nsfw = true
 bitrate = 64000
 rate_limit_per_user = 15
 user_limit = 10000
 rtc_region = "us-west"
}
resource "discord_voice_channel" "voice" {
 server_id = "3"
 name = "voice"
 rate_limit_per_user = 30
 is_spoiler_channel = true
}
resource "discord_news_channel" "news" {
 server_id = "3"
 name = "news"
 default_thread_rate_limit_per_user = 14
 is_spoiler_channel = true
}
resource "discord_text_channel" "chat" {
 server_id = "3"
 name = "chat"
 default_thread_rate_limit_per_user = 42
 is_spoiler_channel = true
}
`
	second := strings.NewReplacer(`rtc_region = "us-west"`, "", `name = "news"`, `name = "updates"`, "= 42", "= 84", "= 30", "= 31").Replace(first)
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: first, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("discord_stage_channel.stage", "rtc_region", "us-west"),
			resource.TestCheckResourceAttr("discord_stage_channel.stage", "nsfw", "true"),
			resource.TestCheckResourceAttr("discord_voice_channel.voice", "flags", "2097152"),
			resource.TestCheckResourceAttr("discord_news_channel.news", "default_thread_rate_limit_per_user", "14"),
			resource.TestCheckResourceAttr("discord_text_channel.chat", "default_thread_rate_limit_per_user", "42"),
		)},
		{Config: second, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckNoResourceAttr("discord_stage_channel.stage", "rtc_region"),
			resource.TestCheckResourceAttr("discord_voice_channel.voice", "rate_limit_per_user", "31"),
			resource.TestCheckResourceAttr("discord_text_channel.chat", "default_thread_rate_limit_per_user", "84"),
			func(*terraform.State) error {
				id := m.channelIDByName("updates")
				m.mu.Lock()
				defer m.mu.Unlock()
				if len(m.channelPatches[id]) != 1 {
					return fmt.Errorf("expected news rename in place")
				}
				if _, ok := m.channelPatches[id][0]["default_thread_rate_limit_per_user"]; ok {
					return fmt.Errorf("create-only field sent on news PATCH")
				}
				return nil
			},
		)},
		{Config: second, PlanOnly: true},
	}})
}

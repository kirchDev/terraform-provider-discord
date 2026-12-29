package provider

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func TestChannelTagSettingValidation(t *testing.T) {
	for _, tc := range []struct{ value, error string }{
		{`"match_some"`, ""}, {`"match_all"`, ""}, {`null`, ""},
		{`""`, "Invalid default tag setting"}, {`"MATCH_ALL"`, "Invalid default tag setting"},
		{`"any"`, "Invalid default tag setting"},
	} {
		assertResourceValidation(t, "forum_channel", `{"server_id":"3","name":"posts","default_tag_setting":`+tc.value+`}`, tc.error)
	}
	assertResourceValidation(t, "forum_channel", `{"server_id":"3","name":"posts","default_tag_setting":"match_some","default_reaction_emoji_id":"5","default_reaction_emoji_name":"🙂"}`, "Conflicting default reaction")
	for _, r := range []fwresource.Resource{NewMediaChannelResource(), NewTextChannelResource(), NewThreadResource()} {
		var sr fwresource.SchemaResponse
		r.Schema(t.Context(), fwresource.SchemaRequest{}, &sr)
		if _, ok := sr.Schema.Attributes["default_tag_setting"]; ok || sr.Diagnostics.HasError() {
			t.Fatalf("unexpected default_tag_setting on %T or invalid schema: %v", r, sr.Diagnostics)
		}
	}

	// Unknown inputs are deferred until apply. Sending a request that
	// silently omits a still-unknown setting would lose the user's intent.
	r := NewForumChannelResource()
	mockResource(t, r, func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
		w.WriteHeader(400)
	})
	config := resourceState(t, r, `{"server_id":"3","name":"posts"}`)
	ctx := t.Context()
	if d := config.SetAttribute(ctx, path.Root("default_tag_setting"), types.StringUnknown()); d.HasError() {
		t.Fatal(d)
	}
	var validation fwresource.ValidateConfigResponse
	r.(fwresource.ResourceWithValidateConfig).ValidateConfig(ctx, fwresource.ValidateConfigRequest{Config: tfsdk.Config(config)}, &validation)
	if validation.Diagnostics.HasError() {
		t.Fatal(validation.Diagnostics)
	}
	resp := fwresource.CreateResponse{State: resourceState(t, r, "null")}
	r.Create(ctx, fwresource.CreateRequest{Config: tfsdk.Config(config), Plan: tfsdk.Plan(config)}, &resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics), "Unknown default tag setting") {
		t.Fatalf("unresolved apply: %v", resp.Diagnostics)
	}
}

func TestChannelTagSettingLookups(t *testing.T) {
	for _, tc := range []struct {
		kind   int
		suffix string
		want   types.String
	}{
		{15, `,"default_tag_setting":"match_all"`, types.StringValue("match_all")},
		{16, `,"default_tag_setting":"match_some"`, types.StringValue("match_some")},
		{15, `,"default_tag_setting":null`, types.StringNull()},
		{16, "", types.StringNull()},
		{0, "", types.StringNull()},
		{0, `,"default_tag_setting":"match_some"`, types.StringValue("match_some")},
		{0, `,"default_tag_setting":"unexpected"`, types.StringNull()},
		{15, `,"default_tag_setting":42`, types.StringNull()},
		{16, `,"default_tag_setting":{}`, types.StringNull()},
		{11, "", types.StringNull()},
		{15, `,"default_tag_setting":"future_mode"`, types.StringValue("future_mode")},
	} {
		object := fmt.Sprintf(`{"id":"7","type":%d,"guild_id":"3"%s}`, tc.kind, tc.suffix)
		one := readDataSource(t, NewChannelDataSource(), `{"channel_id":"7"}`, lookupResponse(t, "/channels/7", object), "")
		if !one["default_tag_setting"].Equal(tc.want) {
			t.Errorf("channel %s: got %v, want %v", object, one["default_tag_setting"], tc.want)
		}
		if tc.kind == 11 {
			continue // Guild channel listings exclude threads.
		}
		list := readDataSource(t, NewChannelsDataSource(), `{"server_id":"3"}`, lookupResponse(t, "/guilds/3/channels", "["+object+"]"), "")
		row := lookupRow(t, list, "channels", 0)
		if !row["default_tag_setting"].Equal(tc.want) {
			t.Errorf("inventory %s: got %v, want %v", object, row["default_tag_setting"], tc.want)
		}
	}
	threads := readDataSource(t, NewThreadSearchDataSource(), `{"channel_id":"7","tag_ids":["9"],"tag_setting":"match_some"}`, func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path != "/channels/7/threads/search" || q.URL.Query().Get("tag_setting") != "match_some" || q.URL.Query().Has("default_tag_setting") {
			t.Errorf("unexpected thread query %s", q.URL)
		}
		fmt.Fprint(w, `{"threads":[{"id":"8","type":11,"parent_id":"7"}],"members":[],"total_results":1,"has_more":false}`)
	}, "")
	if _, ok := lookupRow(t, threads, "threads", 0)["default_tag_setting"]; ok {
		t.Fatal("only parent channels can have default_tag_setting")
	}
}

func TestChannelTagSettingOmitted(t *testing.T) {
	// Even a plan carrying the prior value must not restore it after a
	// concurrent edit. The latest GET, including a reset, wins on refresh.
	const key = "default_tag_setting"
	for _, tc := range []struct {
		suffix string
		want   types.String
	}{
		{"", types.StringNull()},
		{`,"default_tag_setting":null`, types.StringNull()},
		{`,"default_tag_setting":"match_some"`, types.StringValue("match_some")},
	} {
		r := NewForumChannelResource()
		mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
			switch q.Method + " " + q.URL.Path {
			case "POST /guilds/3/channels", "PATCH /channels/8":
				body := decodeObject(q)
				for _, field := range []string{key, "tag_setting", "template", "theme_color"} {
					if _, ok := body[field]; ok {
						t.Errorf("unexpected %s in %s body", field, q.Method)
					}
				}
				fmt.Fprint(w, `{"id":"8","guild_id":"3","type":15}`)
			case "GET /channels/8":
				fmt.Fprintf(w, `{"id":"8","guild_id":"3","type":15,"name":"gallery"%s}`, tc.suffix)
			default:
				t.Errorf("unexpected request %s %s", q.Method, q.URL)
				w.WriteHeader(400)
			}
		})
		ctx := t.Context()
		config := resourceState(t, r, `{"server_id":"3","name":"gallery"}`)
		prior := resourceState(t, r, `{"id":"8","server_id":"3","name":"original","default_tag_setting":"match_all"}`)
		plan := resourceState(t, r, `{"id":"8","server_id":"3","name":"gallery","default_tag_setting":"match_all"}`)
		created := fwresource.CreateResponse{State: resourceState(t, r, "null")}
		r.Create(ctx, fwresource.CreateRequest{Config: tfsdk.Config(config), Plan: tfsdk.Plan(config)}, &created)
		updated := fwresource.UpdateResponse{State: prior}
		r.Update(ctx, fwresource.UpdateRequest{Config: tfsdk.Config(config), Plan: tfsdk.Plan(plan), State: prior}, &updated)
		if created.Diagnostics.HasError() || updated.Diagnostics.HasError() {
			t.Fatalf("create %v, update %v", created.Diagnostics, updated.Diagnostics)
		}
		for _, state := range []tfsdk.State{created.State, updated.State} {
			var actual types.String
			if d := state.GetAttribute(ctx, path.Root(key), &actual); d.HasError() || !actual.Equal(tc.want) {
				t.Fatalf("got %v, want %v: %v", actual, tc.want, d)
			}
		}
	}
}

func TestChannelTagSettingUnconfirmed(t *testing.T) {
	for _, suffix := range []string{"", `,"default_tag_setting":null`, `,"default_tag_setting":"match_some"`} {
		r := NewForumChannelResource()
		mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
			switch q.Method + " " + q.URL.Path {
			case "POST /guilds/3/channels":
				body := decodeObject(q)
				if body["default_tag_setting"] != "match_all" {
					t.Errorf("missing configured setting in %v", body)
				}
				w.WriteHeader(201)
				fmt.Fprint(w, `{"id":"8","guild_id":"3","type":15}`)
			case "GET /channels/8":
				fmt.Fprintf(w, `{"id":"8","guild_id":"3","name":"posts","type":15%s}`, suffix)
			default:
				t.Errorf("unexpected request %s %s", q.Method, q.URL)
				w.WriteHeader(400)
			}
		})
		ctx := t.Context()
		config := resourceState(t, r, `{"server_id":"3","name":"posts","default_tag_setting":"match_all"}`)
		resp := fwresource.CreateResponse{State: resourceState(t, r, "null")}
		r.Create(ctx, fwresource.CreateRequest{Config: tfsdk.Config(config), Plan: tfsdk.Plan(config)}, &resp)
		if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics), "did not confirm default_tag_setting") {
			t.Fatalf("GET with %q: %v", suffix, resp.Diagnostics)
		}
		var actual types.String
		want := types.StringNull()
		if strings.Contains(suffix, "match_some") {
			want = types.StringValue("match_some")
		}
		if d := resp.State.GetAttribute(ctx, path.Root("default_tag_setting"), &actual); d.HasError() || !actual.Equal(want) {
			t.Fatalf("got %v, want the actual setting %v: %v", actual, want, d)
		}
		var id types.String
		if d := resp.State.GetAttribute(ctx, path.Root("id"), &id); d.HasError() || id.ValueString() != "8" {
			t.Fatalf("lost created channel identity: %v %v", id, d)
		}
	}
}

func TestAccChannelTagSetting(t *testing.T) {
	m := newMockDiscord(t)
	const rn = "discord_forum_channel.test"
	cfg := func(name, mode string) string {
		return fmt.Sprintf(`
resource "discord_forum_channel" "test" {
  server_id = "3"
  name = %q
  %s
}
data "discord_channel" "one" { channel_id = %s.id }
data "discord_channels" "all" { server_id = %s.server_id }
`, name, mode, rn, rn)
	}
	const setting = "default_tag_setting"
	var id string
	withAll := cfg("posts", `default_tag_setting = "match_all"`)
	withSome := cfg("posts", `default_tag_setting = "match_some"`)
	omitted := cfg("posts", "")
	renamed := cfg("new-posts", "default_tag_setting = null")
	check := func(mode string, sent ...string) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(rn, setting, mode),
			resource.TestCheckResourceAttr("data.discord_channel.one", setting, mode),
			resource.TestCheckResourceAttr("data.discord_channels.all", "channels.0."+setting, mode),
			func(*terraform.State) error {
				m.mu.Lock()
				defer m.mu.Unlock()
				var got []string
				for _, body := range slices.Concat(m.channelPosts, m.channelPatches[id]) {
					if _, ok := body["tag_setting"]; ok {
						return fmt.Errorf("search filter in channel request")
					}
					if value, ok := body[setting]; ok {
						got = append(got, fmt.Sprint(value))
					}
				}
				if !slices.Equal(got, sent) {
					return fmt.Errorf("sent tag defaults %v, want %v", got, sent)
				}
				return nil
			},
		)
	}
	drift := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.channels[id][setting] = "match_all"
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: withAll, Check: resource.ComposeAggregateTestCheckFunc(captureAttr(rn, "id", &id), check("match_all", "match_all"))},
			{Config: withAll, PlanOnly: true},
			{ResourceName: rn, ImportState: true, ImportStateIdFunc: importIDFunc(rn, "id"), ImportStateVerify: true, ImportStateVerifyIgnore: []string{"sync_perms_with_category"}},
			{Config: withSome, Check: check("match_some", "match_all", "match_some")},
			{Config: withSome, PreConfig: drift, PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: withSome, Check: check("match_some", "match_all", "match_some", "match_some")},
			{Config: withSome, PlanOnly: true},
			{Config: omitted, PlanOnly: true},
			{Config: renamed, PreConfig: drift, Check: check("match_all", "match_all", "match_some", "match_some")},
			{Config: renamed, PlanOnly: true},
		},
	})
}

func TestChannelTagSettingUpdate(t *testing.T) {
	const (
		all  = "match_all"
		some = "match_some"
	)
	for _, tc := range []struct {
		name, prior, planned, live, patch, read, actual string
		send, fail, stop                                bool
	}{
		{"rename", all, all, all, all, all, all, false, false, false},
		{"changed", some, all, some, all, all, all, true, false, false},
		{"ignored by API", some, all, some, all, some, some, true, true, false},
		{"ignored by lifecycle", some, some, some, some, some, some, false, false, false},
		{"counter then missing", some, all, some, some, "", some, true, true, false},
		{"counter then confirmed", some, all, some, some, all, all, true, false, false},
		{"concurrent drift", all, all, some, "", "", some, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewForumChannelResource()
			var patches atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "PATCH /channels/8":
					body := decodeObject(q)
					mode, sent := body["default_tag_setting"]
					if patches.Add(1) != 1 || sent != tc.send || sent && mode != all || body["name"] != "renamed" {
						t.Errorf("unexpected PATCH %v", body)
					}
					fmt.Fprintf(w, `{"id":"8","default_tag_setting":%q}`, tc.patch)
				case "GET /channels/8":
					name, mode := "original", tc.live
					if patches.Load() != 0 {
						name, mode = "renamed", tc.read
					}
					extra := ""
					if mode != "" {
						extra = fmt.Sprintf(`,"default_tag_setting":%q`, mode)
					}
					fmt.Fprintf(w, `{"id":"8","guild_id":"3","type":15,"name":%q%s}`, name, extra)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			before := resourceState(t, r, fmt.Sprintf(`{"id":"8","server_id":"3","name":"original","default_tag_setting":%q}`, tc.prior))
			config := resourceState(t, r, `{"server_id":"3","name":"renamed","default_tag_setting":"match_all"}`)
			plan := resourceState(t, r, fmt.Sprintf(`{"id":"8","server_id":"3","name":"renamed","default_tag_setting":%q}`, tc.planned))
			resp := fwresource.UpdateResponse{State: before}
			r.Update(t.Context(), fwresource.UpdateRequest{State: before, Config: tfsdk.Config(config), Plan: tfsdk.Plan(plan)}, &resp)
			if resp.Diagnostics.HasError() != tc.fail || tc.fail && !strings.Contains(fmt.Sprint(resp.Diagnostics), "Unconfirmed forum tag setting") {
				t.Fatalf("unexpected diagnostics %v", resp.Diagnostics)
			}
			expectedName := "renamed"
			if tc.stop {
				expectedName = "original"
			}
			var state forumChannelResourceModel
			if d := resp.State.Get(t.Context(), &state); d.HasError() || state.ID.ValueString() != "8" || state.DefaultTagSetting.ValueString() != tc.actual || state.Name.ValueString() != expectedName || (patches.Load() == 0) != tc.stop {
				t.Fatal("the resulting state must describe the actual channel")
			}
		})
	}
}

func TestChannelTagSettingPostEvidence(t *testing.T) {
	const (
		want    = `,"default_tag_setting":"match_all"`
		wrong   = `,"default_tag_setting":"match_some"`
		cleared = `,"default_tag_setting":null`
		broken  = `,"default_tag_setting":{"mode":42}`
		config  = `{"server_id":"3","name":"posts","default_tag_setting":"match_all"}`
	)
	for _, tc := range []struct {
		name, post, get, failure string
		value                    types.String
		pending                  bool
	}{
		{"omitted", "", "", "omitted the field", types.StringNull(), false},
		{"confirmed then omitted", want, "", "write reported the requested", types.StringNull(), false},
		{"null", "", cleared, "explicit null", types.StringNull(), false},
		{"different", "", wrong, "different value", types.StringValue("match_some"), false},
		{"corrected", wrong, want, "", types.StringValue("match_all"), false},
		{"corrected type", broken, want, "", types.StringValue("match_all"), false},
		{"invalid then omitted", broken, "", "invalid value", types.StringNull(), false},
		{"invalid after write", "", broken, "invalid default_tag_setting", types.StringNull(), true},
		{"incomplete tag", "", `,"available_tags":[{"name":"tag"}]`, "incomplete or duplicate forum tag", types.StringNull(), true},
		{"conflict then omitted", wrong, "", "did not supersede", types.StringValue("match_some"), false},
		{"conflict then invalid", wrong, broken, "did not supersede", types.StringValue("match_some"), true},
		{"unrelated bad echo", `,"available_tags":false`, want, "", types.StringValue("match_all"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes, reads atomic.Int32
			server := providerProtocol(t, func(w http.ResponseWriter, q *http.Request) {
				extra := tc.get
				switch q.Method + " " + q.URL.RequestURI() {
				case "POST /guilds/3/channels":
					writes.Add(1)
					if decodeObject(q)["default_tag_setting"] != "match_all" {
						t.Error("missing requested tag setting")
					}
					extra = tc.post
				case "GET /channels/8":
					reads.Add(1)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
					return
				}
				fmt.Fprintf(w, `{"id":"8","guild_id":"3","type":15,"name":"posts","position":0,"flags":0%s}`, extra)
			})
			ctx := t.Context()
			res, err := server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
				TypeName: "discord_forum_channel", PriorState: protocolValue("null"), PlannedState: protocolValue(config), Config: protocolValue(config),
			})
			if err != nil {
				t.Fatal(err)
			}
			assertProtocolErrors(t, res.Diagnostics, tc.failure)
			state := resourceState(t, NewForumChannelResource(), "null")
			state.Raw, err = res.NewState.Unmarshal(state.Schema.Type().TerraformType(ctx))
			if err != nil {
				t.Fatal(err)
			}
			var m forumChannelResourceModel
			if state.Get(ctx, &m).HasError() || m.ID.ValueString() != "8" || m.ServerID.ValueString() != "3" || !m.DefaultTagSetting.Equal(tc.value) {
				t.Fatalf("wrong forum identity or setting: %s %s %s", m.ID, m.ServerID, m.DefaultTagSetting)
			}
			if strings.Contains(string(res.Private), forumPendingRead) != tc.pending || writes.Load() != 1 || reads.Load() != 1 {
				t.Fatalf("unexpected visibility marker %s, writes %d, reads %d", res.Private, writes.Load(), reads.Load())
			}
		})
	}
}

func TestChannelTagSettingFirstRead(t *testing.T) {
	const (
		kind   = "discord_forum_channel"
		config = `{"server_id":"3","name":"posts","category":"12","sync_perms_with_category":true,"default_tag_setting":"match_all"}`
		state  = `{"id":"8","server_id":"3","name":"posts","default_tag_setting":"match_all"}`
	)
	var requests, mode atomic.Int32
	server := providerProtocol(t, func(w http.ResponseWriter, q *http.Request) {
		requests.Add(1)
		switch q.Method + " " + q.URL.RequestURI() {
		case "POST /guilds/3/channels":
			fmt.Fprint(w, `{"id":"8","type":15,"default_tag_setting":5}`)
		case "GET /channels/8":
			switch mode.Load() {
			case 0:
				http.Error(w, `{"code":10003,"message":"private-body"}`, 404)
			case 1:
				fmt.Fprint(w, `{"id":"8","type":15,"guild_id":"99","name":"foreign"}`)
			case 2:
				fmt.Fprint(w, `{"id":"8","type":15,"guild_id":"3","name":"posts","position":0,"flags":0}`)
			case 3:
				http.Error(w, `{"code":0}`, 404)
			case 4:
				w.Header().Set("Content-Length", "100")
				fmt.Fprint(w, "private-truncated")
			}
		default:
			t.Errorf("unverified forum was used for another request: %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	ctx := t.Context()
	created, err := server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
		TypeName: kind, PriorState: protocolValue("null"), PlannedState: protocolValue(config), Config: protocolValue(config),
	})
	if err != nil {
		t.Fatal(err)
	}
	assertProtocolErrors(t, created.Diagnostics, "10003")
	for _, d := range created.Diagnostics {
		if strings.Contains(d.Detail, "private-body") {
			t.Fatal("exposed error body")
		}
	}
	if !strings.Contains(string(created.Private), forumPendingRead) || requests.Load() != 2 {
		t.Fatal("expected a pending forum and one verification GET")
	}
	for _, planned := range []string{"null", state} {
		result, err := server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
			TypeName: kind, PriorState: created.NewState, PlannedState: protocolValue(planned), Config: protocolValue(planned), PlannedPrivate: created.Private,
		})
		if err != nil {
			t.Fatal(err)
		}
		assertProtocolErrors(t, result.Diagnostics, "not yet verified")
		if requests.Load() != 2 || !strings.Contains(string(result.Private), forumPendingRead) {
			t.Fatal("unverified mutation or lost marker")
		}
	}
	for i, tc := range []struct {
		response         int32
		problem          string
		pending, missing bool
	}{
		{0, "not yet verified", true, false}, {1, "not yet verified", true, false}, {4, "before retrying. The forum ID", true, false},
		{2, "", false, false}, {3, "Unable to read", false, false}, {0, "", false, true},
	} {
		mode.Store(tc.response)
		read, err := server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{TypeName: kind, CurrentState: created.NewState, Private: created.Private})
		if err != nil {
			t.Fatal(err)
		}
		assertProtocolErrors(t, read.Diagnostics, tc.problem)
		if tc.pending {
			for _, word := range []string{"404", "independently", "backup", "state rm", "fresh plan"} {
				assertProtocolErrors(t, read.Diagnostics, word)
			}
		}
		prior := resourceState(t, NewForumChannelResource(), state)
		raw, err := read.NewState.Unmarshal(prior.Schema.Type().TerraformType(ctx))
		if err != nil || raw.IsNull() != tc.missing || strings.Contains(string(read.Private), forumPendingRead) != tc.pending {
			t.Fatalf("read %d dropped the identity or changed the marker prematurely: %v", i, err)
		}
		created.NewState, created.Private = read.NewState, read.Private
	}
}

func TestChannelTagSettingImportDiagnostics(t *testing.T) {
	const mismatch = "channel ID, type or guild does not match"
	for _, tc := range []struct{ name, reply, want string }{
		{"text", `{"id":"8","guild_id":"3","type":0,"name":"private-name"}`, "has type 0, expected type 15. Import it using the resource for its channel type"},
		{"media", `{"id":"8","guild_id":"3","type":16}`, "has type 16, expected type 15"},
		{"absent", `{"id":"8","guild_id":"3"}`, mismatch},
		{"null", `{"id":"8","guild_id":"3","type":null}`, mismatch},
		{"wrong ID", `{"id":"9","guild_id":"3","type":0}`, mismatch},
		{"invalid guild", `{"id":"8","guild_id":"private-guild","type":0}`, mismatch},
		{"invalid JSON", `{"name":"https://private.invalid/"`, "Could not decode the Discord response"},
		{"string type", `{"id":"8","guild_id":"3","type":"0"}`, "Could not decode the Discord response"},
		{"invalid field", `{"id":"8","guild_id":"3","type":15,"flags":"private-flags"}`, "Could not decode the Discord response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewForumChannelResource()
			mockResource(t, r, lookupResponse(t, "/channels/8", tc.reply))
			ctx := t.Context()
			imported := fwresource.ImportStateResponse{State: resourceState(t, r, "null")}
			r.(fwresource.ResourceWithImportState).ImportState(ctx, fwresource.ImportStateRequest{ID: "8"}, &imported)
			if imported.Diagnostics.HasError() {
				t.Fatal(imported.Diagnostics)
			}
			read := fwresource.ReadResponse{State: imported.State}
			r.Read(ctx, fwresource.ReadRequest{State: imported.State}, &read)
			text := fmt.Sprint(read.Diagnostics)
			if !read.Diagnostics.HasError() || !read.State.Raw.Equal(imported.State.Raw) || !strings.Contains(text, tc.want) || strings.Contains(text, "private") {
				t.Fatalf("unexpected import result: %v", read.Diagnostics)
			}
		})
	}
}

func TestChannelTagSettingUnrelatedChannels(t *testing.T) {
	for _, tc := range []struct {
		r    fwresource.Resource
		kind int
	}{{NewTextChannelResource(), 0}, {NewMediaChannelResource(), 16}} {
		mockResource(t, tc.r, func(w http.ResponseWriter, q *http.Request) {
			switch q.Method + " " + q.URL.RequestURI() {
			case "POST /guilds/3/channels", "GET /channels/8":
				fmt.Fprintf(w, `{"id":"8","guild_id":"3","name":"posts","type":%d,"default_tag_setting":42}`, tc.kind)
			default:
				t.Errorf("unexpected request %s %s", q.Method, q.URL)
				w.WriteHeader(400)
			}
		})
		ctx := t.Context()
		cfg := resourceState(t, tc.r, `{"server_id":"3","name":"posts"}`)
		create := fwresource.CreateResponse{State: resourceState(t, tc.r, "null")}
		tc.r.Create(ctx, fwresource.CreateRequest{Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg)}, &create)
		read := fwresource.ReadResponse{State: create.State}
		tc.r.Read(ctx, fwresource.ReadRequest{State: create.State}, &read)
		var id types.String
		if create.Diagnostics.HasError() || read.Diagnostics.HasError() || read.State.GetAttribute(ctx, path.Root("id"), &id).HasError() || id.ValueString() != "8" {
			t.Fatalf("preview field affected channel type %d: %v / %v", tc.kind, create.Diagnostics, read.Diagnostics)
		}
	}
	threads := readDataSource(t, NewThreadSearchDataSource(), `{"channel_id":"7"}`, func(w http.ResponseWriter, q *http.Request) {
		fmt.Fprint(w, `{"threads":[{"id":"8","type":11,"parent_id":"7","default_tag_setting":false}],"members":[],"total_results":1,"has_more":false}`)
	}, "")
	if !lookupRow(t, threads, "threads", 0)["id"].Equal(types.StringValue("8")) {
		t.Fatal("unrelated field affected a thread")
	}
}

func TestChannelTagSettingFormErrors(t *testing.T) {
	const issue = `{"_errors":[{"code":"private-code","message":"https://private.invalid/?key=private-value"}]}`
	const body = `{"code":50035,"message":"private-note","errors":{"name":` + issue + `,"flags":` + issue + `,"default_tag_setting":` + issue +
		`,"available_tags":{"0":{"name":` + issue + `},"1":{"name":` + issue + `},"private-index":{"emoji_id":` + issue + `}}` +
		`,"permission_overwrites":{"2":{"allow":` + issue + `,"private-key":` + issue + `}}` +
		`,"default_reaction_emoji":{"emoji_name":` + issue + `},"private-other":{"topic":` + issue + `},"position":{"_errors":[]}}}`
	for _, tc := range []struct {
		name, body, code string
		wantFields       bool
	}{
		{"structured", body, "50035", true},
		{"wrong nesting", `{"code":50035,"errors":{"available_tags":{"00":{"name":` + issue + `},"-1":{"name":` + issue + `}},"default_reaction_emoji":{"name":` + issue + `}}}`, "50035", false},
		{"wrong context", `{"code":50035,"message":"private-note","not_errors":{"name":` + issue + `},"errors":{"unknown":{"default_tag_setting":` + issue + `,"flags":` + issue + `}}}`, "50035", false},
		{"invalid node", `{"code":50035,"errors":{"name":"private-value","default_tag_setting":{"_errors":["private-value"]}}}`, "50035", false},
		{"different code", strings.Replace(body, "50035", "50013", 1), "50013", false},
		{"unmapped code", strings.Replace(body, "50035", "30013", 1), "30013", false},
		{"non JSON", "private-message", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewForumChannelResource()
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				if q.Method != "POST" || q.URL.RequestURI() != "/guilds/3/channels" {
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
				}
				http.Error(w, tc.body, http.StatusBadRequest)
			})
			state := resourceState(t, r, `{"server_id":"3","name":"support"}`)
			resp := fwresource.CreateResponse{State: resourceState(t, r, "null")}
			r.Create(t.Context(), fwresource.CreateRequest{Config: tfsdk.Config(state), Plan: tfsdk.Plan(state)}, &resp)
			text := fmt.Sprint(resp.Diagnostics)
			if !resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() || !strings.Contains(text, "status 400") || tc.code != "" && !strings.Contains(text, "code "+tc.code) {
				t.Fatalf("expected a safe status and code, got %v", resp.Diagnostics)
			}
			for _, word := range []string{"private-", "private.invalid", "https://", "emoji_id", "topic", "position", "unknown", "_errors"} {
				if strings.Contains(text, word) {
					t.Fatalf("untrusted form detail %q", word)
				}
			}
			for _, field := range []string{"flags", "default_tag_setting", "available_tags[].name", "permission_overwrites[].allow", "default_reaction_emoji.emoji_name"} {
				if strings.Contains(text, field) != tc.wantFields || strings.Count(text, field) > 1 {
					t.Errorf("unexpected field hint for %q in %s", field, text)
				}
			}
			if tc.wantFields && !strings.Contains(text, "available_tags[].name, default_reaction_emoji.emoji_name, default_tag_setting, flags, name, permission_overwrites[].allow") {
				t.Error("expected a sorted list of distinct field names")
			}
			if !tc.wantFields && strings.Contains(text, "name") {
				t.Error("untrusted field hint")
			}
		})
	}
}

func TestChannelTagSettingInventoryWarning(t *testing.T) {
	const text = `{"id":"7","type":0,"guild_id":"3","name":"general","default_tag_setting":{"value":"private-preview"}}`
	const forum = `{"id":"8","type":15,"guild_id":"3","name":"support","default_tag_setting":"match_some"}`
	for _, tc := range []struct {
		name, config, route, payload string
	}{
		{"discord_channel", `{"channel_id":"7"}`, "/channels/7", text},
		{"discord_channels", `{"server_id":"3"}`, "/guilds/3/channels", "[" + text + "," + forum + "]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := providerProtocol(t, lookupResponse(t, tc.route, tc.payload))
			out, err := server.ReadDataSource(t.Context(), &tfprotov6.ReadDataSourceRequest{TypeName: tc.name, Config: protocolValue(tc.config)})
			if err != nil {
				t.Fatal(err)
			}
			assertProtocolErrors(t, out.Diagnostics, "")
			if len(out.Diagnostics) != 1 || out.Diagnostics[0].Severity != tfprotov6.DiagnosticSeverityWarning {
				t.Fatalf("expected exactly one warning, got %v", out.Diagnostics)
			}
			d := out.Diagnostics[0]
			if !strings.Contains(d.Summary, "Invalid default_tag_setting") || !strings.Contains(d.Detail, "7") || !strings.Contains(d.Detail, "null") || strings.Contains(d.Summary+d.Detail, "private-preview") {
				t.Fatal("warning should identify the affected channel without including the invalid value")
			}
		})
	}
	one := readDataSource(t, NewChannelDataSource(), `{"channel_id":"7"}`, lookupResponse(t, "/channels/7", text), "")
	list := readDataSource(t, NewChannelsDataSource(), `{"server_id":"3"}`, lookupResponse(t, "/guilds/3/channels", "["+text+","+forum+"]"), "")
	first, second := lookupRow(t, list, "channels", 0), lookupRow(t, list, "channels", 1)
	if !one["default_tag_setting"].IsNull() || !first["default_tag_setting"].IsNull() || !first["name"].Equal(types.StringValue("general")) || !second["default_tag_setting"].Equal(types.StringValue("match_some")) {
		t.Fatal("an invalid preview value should not hide a channel or alter a valid sibling")
	}
}

func TestChannelTagSettingDeleteChecks(t *testing.T) {
	const live = `{"id":"8","guild_id":"3","type":15,"name":"posts"}`
	for _, tc := range []struct {
		name         string
		status       int
		reply        string
		fail, remove bool
	}{
		{"confirmed", 200, live, false, true},
		{"known missing", 404, `{"code":10003}`, false, false},
		{"other resource", 404, `{"code":10031}`, true, false},
		{"proxy", 404, "upstream private-message", true, false},
		{"forbidden", 403, `{"code":50013,"message":"private-message"}`, true, false},
		{"foreign", 200, `{"id":"8","guild_id":"9","type":15,"name":"other"}`, true, false},
		{"different ID", 200, `{"id":"9","guild_id":"3","type":15,"name":"other"}`, true, false},
		{"different type", 200, `{"id":"8","guild_id":"3","type":0,"name":"other"}`, true, false},
		{"invalid setting", 200, `{"id":"8","guild_id":"3","type":15,"name":"posts","default_tag_setting":42}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gets, deletes atomic.Int32
			r := NewForumChannelResource()
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.RequestURI() {
				case "GET /channels/8":
					gets.Add(1)
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.reply)
				case "DELETE /channels/8":
					if gets.Load() != 1 {
						t.Error("delete before verification")
					}
					deletes.Add(1)
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected %s %s", q.Method, q.URL)
				}
			})
			prior := resourceState(t, r, `{"id":"8","server_id":"3","name":"posts"}`)
			del := fwresource.DeleteResponse{State: prior}
			r.Delete(t.Context(), fwresource.DeleteRequest{State: prior}, &del)
			if del.Diagnostics.HasError() != tc.fail || gets.Load() != 1 || (deletes.Load() == 1) != tc.remove || deletes.Load() > 1 || strings.Contains(fmt.Sprint(del.Diagnostics), "private-message") {
				t.Fatalf("delete verification failed, GET %d DELETE %d diags %v", gets.Load(), deletes.Load(), del.Diagnostics)
			}
			if tc.fail && !del.State.Raw.Equal(prior.Raw) {
				t.Error("lost the original forum binding")
			}
		})
	}
}

func TestChannelTagSettingFlagError(t *testing.T) {
	r := NewForumChannelResource()
	var reads atomic.Int32
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		if q.Method != "GET" || q.URL.RequestURI() != "/channels/8" {
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(400)
			return
		}
		if reads.Add(1) == 1 {
			fmt.Fprint(w, `{"id":"8","guild_id":"3","type":15,"name":"posts","flags":0}`)
			return
		}
		http.Error(w, `{"code":50013,"message":"private-flags"}`, http.StatusForbidden)
	})
	prior := resourceState(t, r, `{"id":"8","server_id":"3","name":"posts","require_tag":false}`)
	plan := resourceState(t, r, `{"id":"8","server_id":"3","name":"posts","require_tag":true}`)
	resp := fwresource.UpdateResponse{State: prior}
	r.Update(t.Context(), fwresource.UpdateRequest{Config: tfsdk.Config(plan), Plan: tfsdk.Plan(plan), State: prior}, &resp)
	message := fmt.Sprint(resp.Diagnostics)
	if reads.Load() != 2 || !resp.Diagnostics.HasError() || !strings.Contains(message, "50013") || strings.Contains(message, "private-flags") || !resp.State.Raw.Equal(prior.Raw) {
		t.Fatal("a separate flags read must retain the code and protect error details")
	}
}

func TestChannelTagSettingErrorBoundaries(t *testing.T) {
	transport := fmt.Errorf("read https://private.invalid: private-transport")
	invalid := &client.APIError{StatusCode: 503, Method: "POST", Path: "/guilds/private-route/channels", Body: "private-body"}
	badMethod := &client.APIError{StatusCode: 400, Code: 50035, Method: "private-method", Path: "/channels/7?key=private-value", Body: `{"errors":{"name":{"_errors":[{"code":"x","message":42}]}}}`}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{transport, "Could not confirm the Discord response. Check the forum in Discord before retrying."},
		{fmt.Errorf("private-cause: %w", context.Canceled), "canceled"},
		{fmt.Errorf("private-cause: %w", context.DeadlineExceeded), "timed out"},
		{fmt.Errorf("private-context: %w", invalid), "Discord may have applied the request"},
		{badMethod, "status 400 (code 50035)"},
	} {
		text := forumRequestError(tc.err)
		if !strings.Contains(text, tc.want) || strings.Contains(text, "private") || strings.Contains(text, "name") {
			t.Errorf("unexpected response for %T", tc.err)
		}
	}
	if invalid.Body != "private-body" || !strings.Contains((&forumChannelResource{kind: channelTypeMedia}).requestError(invalid), "private-body") {
		t.Error("sanitizing a forum error changed another channel's response")
	}
}

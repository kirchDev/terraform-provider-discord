package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// ignore_changes leaves the HCL value in Config but keeps the refreshed
// value in Plan. A rename must not replay that HCL value in the bitfield.
func TestChannelFlagsIgnoredOnRename(t *testing.T) {
	for _, tc := range []struct {
		kind  int
		field string
		bit   int64
		new   func() fwresource.Resource
	}{
		{0, "is_spoiler_channel", 1 << 21, NewTextChannelResource},
		{2, "is_spoiler_channel", 1 << 21, NewVoiceChannelResource},
		{5, "is_spoiler_channel", 1 << 21, NewNewsChannelResource},
		{15, "is_spoiler_channel", 1 << 21, NewForumChannelResource},
		{15, "require_tag", 16, NewForumChannelResource},
		{16, "is_spoiler_channel", 1 << 21, NewMediaChannelResource},
		{16, "require_tag", 16, NewMediaChannelResource},
		{16, "hide_media_download_options", 1 << 15, NewMediaChannelResource},
	} {
		t.Run(fmt.Sprintf("%d/%s", tc.kind, tc.field), func(t *testing.T) {
			r := tc.new()
			var patches atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				if q.URL.Path != "/channels/8" || (q.Method != "GET" && q.Method != "PATCH") {
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
					return
				}
				name := "original"
				if q.Method == "PATCH" {
					patches.Add(1)
					var body map[string]any
					if err := json.NewDecoder(q.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if _, sent := body["flags"]; sent || body["name"] != "renamed" {
						t.Errorf("expected a rename without flags, got %v", body)
					}
				}
				if patches.Load() > 0 {
					name = "renamed"
				}
				fmt.Fprintf(w, `{"id":"8","guild_id":"3","type":%d,"name":%q,"flags":%d}`, tc.kind, name, tc.bit|1<<25)
			})
			state := func(name string, enabled bool) tfsdk.State {
				return resourceState(t, r, fmt.Sprintf(`{"id":"8","server_id":"3","name":%q,%q:%t}`, name, tc.field, enabled))
			}
			prior := state("original", true)
			req := fwresource.UpdateRequest{
				State: prior, Config: tfsdk.Config(state("renamed", false)), Plan: tfsdk.Plan(state("renamed", true)),
			}
			resp := fwresource.UpdateResponse{State: prior}
			r.Update(t.Context(), req, &resp)
			if resp.Diagnostics.HasError() || patches.Load() != 1 {
				t.Fatalf("got %d PATCH requests, diagnostics %v", patches.Load(), resp.Diagnostics)
			}
		})
	}
}

func TestChannelFlagsProtectLiveBits(t *testing.T) {
	const other = 1 << 25
	const download = 1 << 15
	const spoiler = 1 << 21
	for _, tc := range []struct {
		name, config, plan string
		live, want         int64
		send               bool
	}{
		{"ignore tag while clearing spoiler and hiding downloads",
			`"is_spoiler_channel":false,"hide_media_download_options":true,"require_tag":false`,
			`"is_spoiler_channel":false,"hide_media_download_options":true,"require_tag":true`,
			other | 16 | spoiler, other | 16 | download, true},
		{"omitted tag and null spoiler",
			`"is_spoiler_channel":null,"hide_media_download_options":true`,
			`"is_spoiler_channel":true,"hide_media_download_options":true,"require_tag":true`,
			other, other | download, true},
		{"already changed externally",
			`"is_spoiler_channel":false`, `"is_spoiler_channel":false`,
			other, other, false},
		{"clear the last bit",
			`"is_spoiler_channel":false`, `"is_spoiler_channel":false`,
			spoiler, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewMediaChannelResource()
			var requests atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				if q.URL.Path != "/channels/8" {
					t.Errorf("unexpected URL %s", q.URL)
				}
				n := requests.Add(1)
				if n == 2 && q.Method == "PATCH" {
					var b map[string]json.RawMessage
					if err := json.NewDecoder(q.Body).Decode(&b); err != nil {
						t.Error(err)
					}
					if f, sent := b["flags"]; sent != tc.send || sent && string(f) != fmt.Sprint(tc.want) {
						t.Errorf("unexpected flags %q, want %d (send %t)", f, tc.want, tc.send)
					}
				} else if q.Method != "GET" || (n != 1 && n != 3) {
					t.Errorf("unexpected request %d: %s", n, q.Method)
				}
				flags, name := tc.live, "original"
				if n > 1 {
					flags, name = tc.want, "renamed"
				}
				fmt.Fprintf(w, `{"id":"8","guild_id":"3","type":16,"name":%q,"flags":%d}`, name, flags)
			})
			prior := resourceState(t, r, `{"id":"8","server_id":"3","name":"original","is_spoiler_channel":true,"require_tag":true,"hide_media_download_options":false}`)
			state := func(fields string) tfsdk.State {
				return resourceState(t, r, `{"id":"8","server_id":"3","name":"renamed",`+fields+`}`)
			}
			resp := fwresource.UpdateResponse{State: prior}
			r.Update(t.Context(), fwresource.UpdateRequest{State: prior, Config: tfsdk.Config(state(tc.config)), Plan: tfsdk.Plan(state(tc.plan))}, &resp)
			var flags types.Int64
			resp.Diagnostics.Append(resp.State.GetAttribute(t.Context(), path.Root("flags"), &flags)...)
			if resp.Diagnostics.HasError() || requests.Load() != 3 || !flags.Equal(types.Int64Value(tc.want)) {
				t.Fatalf("got %d requests, flags %s, diagnostics %v", requests.Load(), flags, resp.Diagnostics)
			}
		})
	}
}

func TestChannelFlagsUnsafeUpdate(t *testing.T) {
	for _, tc := range []struct {
		name, live, diagnostic string
	}{
		{"unknown plan", "", "Unknown channel flag"},
		{"wrong planned guild", "", "Unable to verify Discord channel flags"},
		{"wrong planned id", "", "Unable to verify Discord channel flags"},
		{"conflicting effective settings", `{"id":"8","guild_id":"3","type":0,"flags":0}`, "Conflicting channel settings"},
		{"missing flags", `{"id":"8","guild_id":"3","type":0}`, "Unable to verify Discord channel flags"},
		{"null flags", `{"id":"8","guild_id":"3","type":0,"flags":null}`, "Unable to verify Discord channel flags"},
		{"negative flags", `{"id":"8","guild_id":"3","type":0,"flags":-1}`, "Unable to verify Discord channel flags"},
		{"wrong channel", `{"id":"7","guild_id":"3","type":0,"flags":0}`, "Unable to verify Discord channel flags"},
		{"wrong guild", `{"id":"8","guild_id":"2","type":0,"flags":0}`, "Unable to verify Discord channel flags"},
		{"wrong type", `{"id":"8","guild_id":"3","type":2,"flags":0}`, "Unable to verify Discord channel flags"},
		{"missing type", `{"id":"8","guild_id":"3","flags":0}`, "Unable to verify Discord channel flags"},
		{"stale rename", `{"id":"8","guild_id":"3","type":0,"flags":2097152}`, "Channel flags changed since planning"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewTextChannelResource()
			var reads atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				if q.Method != "GET" || q.URL.Path != "/channels/8" || reads.Add(1) != 1 {
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
				}
				fmt.Fprint(w, tc.live)
			})
			prior := resourceState(t, r, `{"id":"8","server_id":"3","name":"original","is_spoiler_channel":false}`)
			after := resourceState(t, r, `{"id":"8","server_id":"3","name":"renamed","is_spoiler_channel":true}`)
			req := fwresource.UpdateRequest{State: prior, Config: tfsdk.Config(after), Plan: tfsdk.Plan(after)}
			want := types.BoolValue(true)
			switch tc.name {
			case "unknown plan":
				want = types.BoolUnknown()
			case "stale rename":
				want = types.BoolValue(false)
			case "wrong planned guild":
				if d := req.Plan.SetAttribute(t.Context(), path.Root("server_id"), "4"); d.HasError() {
					t.Fatal(d)
				}
			case "wrong planned id":
				if d := req.Plan.SetAttribute(t.Context(), path.Root("id"), "9"); d.HasError() {
					t.Fatal(d)
				}
			case "conflicting effective settings":
				if d := req.Plan.SetAttribute(t.Context(), path.Root("nsfw"), true); d.HasError() {
					t.Fatal(d)
				}
			}
			if d := req.Plan.SetAttribute(t.Context(), path.Root("is_spoiler_channel"), want); d.HasError() {
				t.Fatal(d)
			}
			resp := fwresource.UpdateResponse{State: prior}
			r.Update(t.Context(), req, &resp)
			if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics), tc.diagnostic) || !resp.State.Raw.Equal(prior.Raw) {
				t.Fatalf("expected %q and unchanged state, got %v", tc.diagnostic, resp.Diagnostics)
			}
			if (reads.Load() == 0) != (tc.live == "") {
				t.Errorf("unexpected read count %d", reads.Load())
			}
		})
	}
}

// A voice status has its own PUT endpoint. Reject stale or unresolved
// channel flags before that side effect, without sending a channel PATCH.
func TestChannelFlagsVoiceStatus(t *testing.T) {
	for _, tc := range []struct {
		name, diagnostic string
		planned          types.Bool
		live             int64
	}{
		{"ignored", "", types.BoolValue(false), 0},
		{"stale", "Channel flags changed since planning", types.BoolValue(false), 1 << 21},
		{"unresolved", "Unknown channel flag", types.BoolUnknown(), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewVoiceChannelResource()
			var puts atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "GET /channels/8":
					fmt.Fprintf(w, `{"id":"8","guild_id":"3","type":2,"name":"voice","flags":%d}`, tc.live)
				case "PUT /channels/8/voice-status":
					puts.Add(1)
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			prior := resourceState(t, r, `{"id":"8","server_id":"3","name":"voice","is_spoiler_channel":false}`)
			after := resourceState(t, r, `{"id":"8","server_id":"3","name":"voice","status":"active","is_spoiler_channel":true}`)
			req := fwresource.UpdateRequest{State: prior, Config: tfsdk.Config(after), Plan: tfsdk.Plan(after)}
			if d := req.Plan.SetAttribute(t.Context(), path.Root("is_spoiler_channel"), tc.planned); d.HasError() {
				t.Fatal(d)
			}
			resp := fwresource.UpdateResponse{State: prior}
			r.Update(t.Context(), req, &resp)
			if tc.diagnostic == "" {
				if resp.Diagnostics.HasError() || puts.Load() != 1 {
					t.Fatalf("expected a single voice status change, got %d and %v", puts.Load(), resp.Diagnostics)
				}
			} else if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics), tc.diagnostic) ||
				puts.Load() != 0 || !resp.State.Raw.Equal(prior.Raw) {
				t.Fatalf("expected %q before PUT, got %d and %v", tc.diagnostic, puts.Load(), resp.Diagnostics)
			}
		})
	}
}

func TestAccChannelFlagsRespectPlan(t *testing.T) {
	m := newMockDiscord(t)
	const addr = "discord_media_channel.test"
	const other = 1 << 25
	var id string
	config := func(name string, spoiler, hide bool) string {
		return fmt.Sprintf(`
resource "discord_media_channel" "test" {
  server_id                   = "3"
  name                        = %q
  is_spoiler_channel          = %t
  hide_media_download_options = %t
  require_tag                 = true
  available_tags              = []
  lifecycle { ignore_changes = [require_tag] }
}
`, name, spoiler, hide)
	}
	renamed := config("renamed", true, false)
	changed := config("renamed", false, true)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config("original", true, false), Check: captureAttr(addr, "id", &id)},
			{
				Config:    renamed,
				PreConfig: func() { m.setChannelFlags(id, other|1<<21) },
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", "renamed"),
					resource.TestCheckResourceAttr(addr, "require_tag", "false"),
					func(*terraform.State) error {
						if sent := m.channelFlagsSent(id); len(sent) != 0 {
							return fmt.Errorf("a rename sent flags: %v", sent)
						}
						return nil
					},
				),
			},
			{Config: renamed, PlanOnly: true},
			{Config: changed, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "require_tag", "false"),
				resource.TestCheckResourceAttr(addr, "is_spoiler_channel", "false"),
				resource.TestCheckResourceAttr(addr, "hide_media_download_options", "true"),
				func(*terraform.State) error {
					if sent := m.channelFlagsSent(id); len(sent) != 1 || sent[0] != other|1<<15 {
						return fmt.Errorf("incorrect flags after a mixed update: %v", sent)
					}
					return nil
				},
			)},
			{Config: changed, PlanOnly: true},
		},
	})
}

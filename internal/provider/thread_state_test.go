package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestThreadCreateRetainsIdentity(t *testing.T) {
	for _, tc := range []struct{ name, reply, failure, stored string }{
		{"get", `{"id":"9","parent_id":"3","type":11}`, "Unable to read thread", "9"},
		{"patch", `{"id":"9","parent_id":"3","type":11}`, "Unable to apply initial", "9"},
		{"wrong_id", `{"id":"8","parent_id":"3","type":11}`, "Unexpected Discord thread ID", "8"},
		{"wrong_type", `{"id":"9","parent_id":"3","type":10}`, "Unexpected Discord thread type", "9"},
		{"wrong_parent", `{"id":"9","parent_id":"4","type":11}`, "unexpected parent", ""},
		{"non_thread", `{"id":"9","parent_id":"3","type":0}`, "invalid thread identity", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewThreadResource()
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "POST /channels/3/messages/9/threads":
					b := decodeObject(q)
					if _, ok := b["type"]; ok {
						t.Error("type assertion sent over the wire")
					}
					w.WriteHeader(201)
					fmt.Fprint(w, tc.reply)
				case "GET /channels/9":
					if tc.name != "get" {
						t.Errorf("unexpected GET for %s", tc.name)
					}
					w.WriteHeader(403)
				case "PATCH /channels/9":
					if tc.name != "patch" {
						t.Errorf("unexpected PATCH for %s", tc.name)
					}
					w.WriteHeader(403)
				default:
					t.Errorf("unexpected %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			config := fmt.Sprintf(`{"channel_id":"3","name":"support","type":11,"message_id":"9","locked":%t}`, tc.name != "get")
			planned := resourceState(t, r, config)
			resp := fwresource.CreateResponse{State: resourceState(t, r, "null")}
			r.Create(t.Context(), fwresource.CreateRequest{Plan: tfsdk.Plan(planned), Config: tfsdk.Config(planned)}, &resp)
			if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), tc.failure) {
				t.Fatalf("expected %q, got %v", tc.failure, resp.Diagnostics)
			}
			if tc.stored == "" {
				if !resp.State.Raw.IsNull() {
					t.Fatal("unrelated resource adopted")
				}
				return
			}
			var id types.String
			if diags := resp.State.GetAttribute(t.Context(), path.Root("id"), &id); diags.HasError() || id.ValueString() != tc.stored {
				t.Fatalf("expected saved ID %s, got %v, %v", tc.stored, id, diags)
			}
		})
	}
}

func TestThreadLegacyState(t *testing.T) {
	r := NewThreadResource()
	mockResource(t, r, lookupResponse(t, "/channels/9", `{"id":"9","type":11,"parent_id":"3","name":"existing","thread_metadata":{"archived":false,"locked":false,"auto_archive_duration":1440}}`))
	state := resourceState(t, r, `{"channel_id":"3","id":"9","name":"existing","rate_limit_per_user":0,"auto_archive_duration":1440,"archived":false,"locked":false,"invitable":false}`)
	read := fwresource.ReadResponse{State: state}
	r.Read(t.Context(), fwresource.ReadRequest{State: state}, &read)
	if read.Diagnostics.HasError() {
		t.Fatal(read.Diagnostics)
	}
	var prior, next threadResourceModel
	if d := state.Get(t.Context(), &prior); d.HasError() {
		t.Fatal(d)
	}
	if d := read.State.Get(t.Context(), &next); d.HasError() {
		t.Fatal(d)
	}
	if !next.MessageID.IsNull() || next.Type.ValueInt64() != 11 || len(threadPatch(next, prior)) != 0 {
		t.Fatalf("unexpected migrated state %v", next)
	}
}

func TestThreadArchivedUpdates(t *testing.T) {
	r := NewThreadResource()
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		t.Errorf("unexpected %s %s", q.Method, q.URL)
		w.WriteHeader(400)
	})
	prior := resourceState(t, r, `{"channel_id":"3","id":"9","type":11,"name":"old","archived":true}`)
	plan := resourceState(t, r, `{"channel_id":"3","id":"9","type":11,"name":"new","archived":true}`)
	resp := fwresource.UpdateResponse{State: prior}
	r.Update(t.Context(), fwresource.UpdateRequest{State: prior, Plan: tfsdk.Plan(plan)}, &resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), "archived = false") || !resp.State.Raw.Equal(prior.Raw) {
		t.Fatalf("expected archive diagnostic and unchanged state: %v", resp.Diagnostics)
	}
}

func TestThreadImportGuards(t *testing.T) {
	for _, kind := range []int{0, 15, 16} {
		t.Run(fmt.Sprint(kind), func(t *testing.T) {
			r := NewThreadResource()
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				if q.URL.Path == "/channels/3" {
					fmt.Fprintf(w, `{"id":"3","type":%d}`, kind)
					return
				}
				if kind == 0 {
					fmt.Fprint(w, `{"id":"9","type":0,"name":"chat"}`)
					return
				}
				fmt.Fprint(w, `{"id":"9","type":11,"parent_id":"3","name":"post","thread_metadata":{}}`)
			})
			state := resourceState(t, r, `{"id":"9"}`)
			resp := fwresource.ReadResponse{State: state}
			r.Read(t.Context(), fwresource.ReadRequest{State: state}, &resp)
			if !resp.Diagnostics.HasError() || kind != 0 && !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), "discord_forum_post") {
				t.Fatalf("unexpected import result %v", resp.Diagnostics)
			}
		})
	}
}

func TestThreadImportParentType(t *testing.T) {
	for _, tc := range []struct{ name, kind, problem string }{
		{"text", `,"type":0`, ""},
		{"missing", "", "missing or invalid parent channel type"},
		{"null", `,"type":null`, "missing or invalid parent channel type"},
		{"negative", `,"type":-2`, "missing or invalid parent channel type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewThreadResource()
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.RequestURI() {
				case "GET /channels/9":
					fmt.Fprint(w, `{"id":"9","type":11,"parent_id":"3","guild_id":"7","name":"topic","owner_id":"8","flags":0,"message_count":1,"member_count":1,"total_message_sent":1,
						"thread_metadata":{"archived":false,"locked":false,"auto_archive_duration":1440,"archive_timestamp":"2026-01-01T00:00:00Z"}}`)
				case "GET /channels/3":
					fmt.Fprintf(w, `{"id":"3","guild_id":"7","name":"private-parent","position":0,"flags":0%s}`, tc.kind)
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
				}
			})
			state := resourceState(t, r, `{"id":"9"}`)
			resp := fwresource.ReadResponse{State: state}
			r.Read(t.Context(), fwresource.ReadRequest{State: state}, &resp)
			if tc.problem != "" {
				text := fmt.Sprint(resp.Diagnostics.Errors())
				if !strings.Contains(text, tc.problem) || strings.Contains(text, "private-parent") || !resp.State.Raw.Equal(state.Raw) {
					t.Fatalf("import changed state=%v, diagnostics=%v", !resp.State.Raw.Equal(state.Raw), resp.Diagnostics)
				}
				return
			}
			var m threadResourceModel
			if resp.Diagnostics.HasError() || resp.State.Get(t.Context(), &m).HasError() || m.ChannelID.ValueString() != "3" || m.Type.ValueInt64() != 11 {
				t.Fatalf("could not import a public thread under a text channel: %v", resp.Diagnostics)
			}
		})
	}
}

func TestAccThreadImportRoundTrip(t *testing.T) {
	for _, kind := range []int{10, 11, 12} {
		t.Run(fmt.Sprint(kind), func(t *testing.T) {
			mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "GET /channels/9":
					fmt.Fprintf(w, `{"id":"9","type":%d,"parent_id":"3","name":"topic","thread_metadata":{"archived":true,"locked":false,"auto_archive_duration":1440}}`, kind)
				case "GET /channels/3":
					fmt.Fprint(w, `{"id":"3","type":0}`)
				case "DELETE /channels/9":
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected %s %s during import", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			cfg := fmt.Sprintf(`resource "discord_thread" "existing" {
 channel_id = "3"
 type = %d
 name = "topic"
 archived = true
}`, kind)
			const rn = "discord_thread.existing"
			steps := []resource.TestStep{
				{Config: cfg, ResourceName: rn, ImportState: true, ImportStateId: "9", ImportStatePersist: true},
				{Config: cfg, PlanOnly: true, Check: resource.TestCheckNoResourceAttr(rn, "message_id")},
			}
			if kind != 12 {
				withID := strings.Replace(cfg, `name = "topic"`, `name = "topic"
 message_id = "9"`, 1)
				steps = append(steps, resource.TestStep{Config: withID, Check: resource.TestCheckResourceAttr(rn, "message_id", "9")}, resource.TestStep{Config: withID, PlanOnly: true})
			}
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: steps})
		})
	}
}

func TestAccThreadNewAnnouncementRequiresMessage(t *testing.T) {
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		t.Errorf("unexpected %s %s", q.Method, q.URL)
		w.WriteHeader(400)
	})
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: `resource "discord_thread" "announcement" {
   channel_id = "3"
   name = "support"
   type = 10
  }`, PlanOnly: true, ExpectError: regexp.MustCompile("Missing announcement message")},
	}})
}

func TestAccThreadReplacementBoundaries(t *testing.T) {
	var creates, deletes int
	threads := map[string]map[string]any{}
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		parts := strings.Split(strings.Trim(q.URL.Path, "/"), "/")
		if len(parts) < 2 || parts[0] != "channels" {
			t.Errorf("unexpected route %s", q.URL)
			w.WriteHeader(400)
			return
		}
		switch q.Method {
		case "POST":
			creates++
			data := decodeObject(q)
			id := fmt.Sprint(100 + creates)
			kind := data["type"]
			if len(parts) == 5 && parts[2] == "messages" {
				id = parts[3]
				kind = 11
			}
			threads[id] = map[string]any{"id": id, "parent_id": parts[1], "type": kind, "name": "topic", "thread_metadata": map[string]any{"archived": false, "locked": false, "auto_archive_duration": 1440}}
			writeJSON(w, 201, threads[id])
		case "GET":
			if thread, ok := threads[parts[1]]; ok {
				writeJSON(w, 200, thread)
			} else {
				w.WriteHeader(404)
			}
		case "DELETE":
			deletes++
			delete(threads, parts[1])
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected update %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	config := func(parent, extra string) string {
		return fmt.Sprintf(`resource "discord_thread" "existing" {
 channel_id = %q
 name = "topic"
 %s
}`, parent, extra)
	}
	steps := []resource.TestStep{}
	for _, tc := range []struct{ parent, extra, id string }{
		{"3", "type = 11", "101"},
		{"3", "type = 12", "102"},
		{"3", `message_id = "9"`, "9"},
		{"3", `message_id = "10"`, "10"},
		{"4", "type = 11", "105"},
	} {
		cfg := config(tc.parent, tc.extra)
		steps = append(steps, resource.TestStep{Config: cfg, Check: resource.TestCheckResourceAttr("discord_thread.existing", "id", tc.id)}, resource.TestStep{Config: cfg, PlanOnly: true})
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: steps})
	if creates != 5 || deletes != 5 {
		t.Errorf("unexpected operations, %d creates and %d deletes", creates, deletes)
	}
}

// Exercise a v0 state from before type and message_id existed. Terraform
// upgrades the untyped JSON before refresh and uses computed values from
// that refresh in its proposed state. Neither step should cause a write.
func TestThreadLegacyProtocolPlan(t *testing.T) {
	const legacy = `{"channel_id":"3","id":"9","name":"existing","rate_limit_per_user":0,"auto_archive_duration":1440,"archived":false,"locked":false,"invitable":false}`
	const cfg = `{"channel_id":"3","name":"existing"}`
	for _, kind := range []int{10, 11, 12} {
		t.Run(fmt.Sprint(kind), func(t *testing.T) {
			ctx := t.Context()
			server := providerProtocol(t, lookupResponse(t, "/channels/9", fmt.Sprintf(`{"id":"9","type":%d,"parent_id":"3","name":"existing","thread_metadata":{"archived":false,"locked":false,"invitable":false,"auto_archive_duration":1440}}`, kind)))
			const name = "discord_thread"
			upgraded, err := server.UpgradeResourceState(ctx, &tfprotov6.UpgradeResourceStateRequest{TypeName: name, Version: 0, RawState: &tfprotov6.RawState{JSON: []byte(legacy)}})
			if err != nil {
				t.Fatal(err)
			}
			assertProtocolErrors(t, upgraded.Diagnostics, "")
			refreshed, err := server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{TypeName: name, CurrentState: upgraded.UpgradedState})
			if err != nil {
				t.Fatal(err)
			}
			assertProtocolErrors(t, refreshed.Diagnostics, "")
			plan, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
				TypeName: name, Config: protocolValue(cfg), PriorState: refreshed.NewState, ProposedNewState: refreshed.NewState, PriorPrivate: refreshed.Private,
			})
			if err != nil {
				t.Fatal(err)
			}
			assertProtocolErrors(t, plan.Diagnostics, "")
			typ := resourceState(t, NewThreadResource(), legacy).Schema.Type().TerraformType(ctx)
			before, err := refreshed.NewState.Unmarshal(typ)
			if err != nil {
				t.Fatal(err)
			}
			after, err := plan.PlannedState.Unmarshal(typ)
			if err != nil {
				t.Fatal(err)
			}
			if before.IsNull() || !before.Equal(after) || len(plan.RequiresReplace) > 0 {
				t.Errorf("legacy thread plan changed %v to %v, replace %v", before, after, plan.RequiresReplace)
			}
		})
	}
}

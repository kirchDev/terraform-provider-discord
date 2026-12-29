package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// The apply RPC can carry a shorter configuration than the effective plan.
// Compare the request itself, before Core can report an inconsistent result.
func TestApplicationUpdateUsesPlan(t *testing.T) {
	const settings = `"tags":["game","fun"],"event_webhooks_types":["APPLICATION_AUTHORIZED","APPLICATION_DEAUTHORIZED"],
		"event_webhooks_url":"https://events.example.invalid/path","event_webhooks_status":2,
		"gateway_presence_limited":true,"flags":8256,
		"install_params":{"scopes":["applications.commands","bot"],"permissions":"0"},
		"integration_types_config":{"0":{},"1":{}}`
	const short = `"tags":["game"],"event_webhooks_types":[],"event_webhooks_url":"","event_webhooks_status":1,
		"gateway_presence_limited":false,"install_params":{"scopes":["bot"],"permissions":"0"},
		"integration_types_config":{"0":{}}`
	const guild = `"integration_types_config":{"0":{"oauth2_install_params":{"scopes":["applications.commands","bot"],"permissions":"0"}}}`
	const changed = `"integration_types_config":{"0":{"oauth2_install_params":{"scopes":["applications.commands","bot"],"permissions":"9007199254740993"}}}`
	const one = `"integration_types_config":{"0":{}}`
	const both = `"integration_types_config":{"0":{},"1":{}}`
	const original = `"tags":["game","fun"]`
	const reduced = `"tags":["game"]`
	const extended = `"tags":["game","fun","new"]`
	const urls = `"event_webhooks_url":"https://events.example.invalid/path","event_webhooks_status":2`
	const cleared = `"event_webhooks_url":"","event_webhooks_status":1`
	const disabled = `"event_webhooks_url":null,"event_webhooks_status":1`
	const intent = `"gateway_presence_limited":true,"flags":8256`
	for _, tc := range []struct {
		name, prior, config, plan, live, patch string
		conflict                               bool
	}{
		{"ignored settings", settings, short, settings, settings, `{"description":"Edited"}`, false},
		{"ignored scopes", guild, strings.Replace(changed, `"applications.commands",`, "", 1), changed, guild, `{"description":"Edited",` + changed + `}`, false},
		{"planned removal", original, reduced, reduced, original, `{"description":"Edited",` + reduced + `}`, false},
		{"added context", one, one, one, both, "", true},
		{"changed permissions", guild, guild, guild, changed, "", true},
		{"new tag during removal", original, reduced, reduced, extended, "", true},
		{"new tag during unrelated edit", original, original, original, extended, "", true},
		{"already applied", original, reduced, reduced, reduced, "", false},
		{"events already disabled", urls, cleared, cleared, disabled, "", false},
		{"intent revoked", intent, intent, intent, `"flags":64`, "", true},
		{"intent already enabled", `"gateway_presence_limited":false,"flags":64`, intent, intent, intent, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			object := func(description, fields string) string {
				return fmt.Sprintf(`{"id":"30","description":%q,%s}`, description, fields)
			}
			description := "Before"
			if tc.patch == "" && !tc.conflict {
				description = "Edited"
			}
			var live, want map[string]any
			if err := json.Unmarshal([]byte(object(description, tc.live)), &live); err != nil {
				t.Fatal(err)
			}
			if tc.patch != "" {
				if err := json.Unmarshal([]byte(tc.patch), &want); err != nil {
					t.Fatal(err)
				}
			}
			var writes atomic.Int32
			server := providerProtocol(t, func(w http.ResponseWriter, req *http.Request) {
				switch req.Method + " " + req.URL.Path {
				case "GET /applications/@me":
					current := maps.Clone(live)
					if writes.Load() != 0 {
						maps.Copy(current, want)
					}
					writeJSON(w, http.StatusOK, current)
				case "PATCH /applications/@me":
					body := decodeObject(req)
					if writes.Add(1) != 1 || !reflect.DeepEqual(body, want) {
						t.Errorf("unexpected application PATCH: %v", body)
					}
					updated := maps.Clone(live)
					maps.Copy(updated, body)
					writeJSON(w, http.StatusOK, updated)
				default:
					t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			resp, err := server.ApplyResourceChange(t.Context(), &tfprotov6.ApplyResourceChangeRequest{
				TypeName: "discord_application", PriorState: protocolValue(object("Before", tc.prior)),
				Config: protocolValue(object("Edited", tc.config)), PlannedState: protocolValue(object("Edited", tc.plan)),
			})
			if err != nil {
				t.Fatal(err)
			}
			problem := ""
			if tc.conflict {
				problem = "changed since planning"
			}
			assertProtocolErrors(t, resp.Diagnostics, problem)
			if (writes.Load() == 0) != (tc.patch == "") {
				t.Fatalf("unexpected number of writes: %d", writes.Load())
			}
		})
	}
}

// Discord does not document how a subset of the supported contexts is
// applied. Even an echo of the PATCH is insufficient to confirm removal.
func TestApplicationUpdateConfirmsContexts(t *testing.T) {
	const both = `{"id":"30","integration_types_config":{"0":{},"1":{}}}`
	const guild = `{"id":"30","integration_types_config":{"0":{}}}`
	for _, tc := range []struct {
		name, readback, problem string
	}{
		{"replaced", guild, ""},
		{"merged", both, "Installation contexts not confirmed"},
		{"retained key", `{"id":"30","integration_types_config":{"0":{},"1":null}}`, "Installation contexts not confirmed"},
		{"wrong application", `{"id":"91","integration_types_config":{"0":{}}}`, "Unable to verify installation contexts"},
		{"denied", "", "Unable to verify installation contexts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewApplicationResource()
			var gets, writes atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, req *http.Request) {
				switch req.Method + " " + req.URL.Path {
				case "GET /applications/@me":
					if gets.Add(1) == 1 {
						fmt.Fprint(w, both)
					} else if tc.readback == "" {
						http.Error(w, `{"message":"private"}`, http.StatusForbidden)
					} else {
						fmt.Fprint(w, tc.readback)
					}
				case "PATCH /applications/@me":
					body := decodeObject(req)
					if writes.Add(1) != 1 || !reflect.DeepEqual(body, map[string]any{"integration_types_config": map[string]any{"0": map[string]any{}}}) {
						t.Error("only the requested subset may be written, once")
					}
					fmt.Fprint(w, guild)
				default:
					t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			ctx := t.Context()
			prior := resourceState(t, r, both)
			target := resourceState(t, r, guild)
			resp := resource.UpdateResponse{State: prior}
			r.Update(ctx, resource.UpdateRequest{State: prior, Config: tfsdk.Config(target), Plan: tfsdk.Plan(target)}, &resp)
			if gets.Load() != 2 || writes.Load() != 1 || len(resp.Diagnostics.Warnings()) != 1 {
				t.Fatalf("unexpected requests or missing omission warning: %v", resp.Diagnostics)
			}
			if tc.problem != "" {
				errs := resp.Diagnostics.Errors()
				if len(errs) != 1 || errs[0].Summary() != tc.problem || strings.Contains(errs[0].Detail(), "private") {
					t.Fatalf("unexpected verification diagnostic: %v", resp.Diagnostics)
				}
				target = prior
			} else if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			var got, want applicationResourceModel
			if resp.State.Get(ctx, &got).HasError() || target.Get(ctx, &want).HasError() || !got.ID.Equal(want.ID) || !got.IntegrationTypesConfig.Equal(want.IntegrationTypesConfig) {
				t.Error("state lost the last confirmed application or installation contexts")
			}
		})
	}
}

func TestApplicationUpdateInvalidInstallation(t *testing.T) {
	assertResourceValidation(t, "application", `{"integration_types_config":{}}`, "Missing installation context")
	assertResourceValidation(t, "application", `{"integration_types_config":{"0":null}}`, "Invalid installation configuration")
	assertResourceValidation(t, "application", `{"install_params":{"scopes":[],"permissions":"0"}}`, "Missing installation scope")
}

func TestApplicationUpdateRequiresCompleteInstallation(t *testing.T) {
	const app = `{"id":"30","description":"Before",
		"install_params":{"scopes":["bot","applications.commands"],"permissions":"0"},
		"integration_types_config":{"0":{"oauth2_install_params":{"scopes":["bot"],"permissions":"0"}},"1":{}}}`
	guild := path.Root("integration_types_config").AtMapKey("0")
	for _, tc := range []struct {
		field path.Path
		value attr.Value
	}{
		{path.Root("install_params").AtName("scopes"), types.SetValueMust(types.StringType, []attr.Value{types.StringValue("bot"), types.StringUnknown()})},
		{guild, types.ObjectUnknown(applicationIntegrationTypes)},
		{guild.AtName("oauth2_install_params").AtName("permissions"), types.StringUnknown()},
		{guild.AtName("oauth2_install_params").AtName("scopes"), types.SetUnknown(types.StringType)},
	} {
		t.Run(tc.field.String(), func(t *testing.T) {
			r := NewApplicationResource()
			mockResource(t, r, func(w http.ResponseWriter, req *http.Request) {
				if req.Method != "GET" || req.URL.Path != "/applications/@me" {
					t.Error("an unresolved installation reached PATCH")
				}
				fmt.Fprint(w, app)
			})
			ctx := t.Context()
			prior := resourceState(t, r, app)
			plan := tfsdk.Plan(resourceState(t, r, strings.Replace(app, "Before", "Edited", 1)))
			if d := plan.SetAttribute(ctx, tc.field, tc.value); d.HasError() {
				t.Fatal(d)
			}
			resp := resource.UpdateResponse{State: prior}
			r.Update(ctx, resource.UpdateRequest{State: prior, Config: tfsdk.Config(plan), Plan: plan}, &resp)
			if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) {
				t.Fatal("expected an error preserving the prior application state")
			}
		})
	}
}

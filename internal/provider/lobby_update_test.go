package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

func TestLobbyUpdateUsesPlan(t *testing.T) {
	const both = `{"a":"1","b":"2"}`
	const edited = `{"a":"4","b":"2"}`
	const extra = `{"a":"1","b":"2","c":"private"}`
	many := map[string]string{}
	for i := range 26 {
		many[fmt.Sprint(i)] = "1"
	}
	data, err := json.Marshal(many)
	if err != nil {
		t.Fatal(err)
	}
	tooMany := string(data)
	for _, kind := range []string{"discord_lobby", "discord_lobby_member"} {
		member := kind == "discord_lobby_member"
		for _, tc := range []struct {
			name, config, plan, live, metadata string
		}{
			{"ignored empty map", "{}", both, both, both},
			{"ignored identity", both, both, both, both},
			{"ignored key", `{"a":"4"}`, edited, both, edited},
			{"planned clear", "{}", "{}", both, "null"},
			{"null after clear", "{}", "{}", both, "null"},
			{"unconfirmed clear", "{}", "{}", both, "null"},
			{"new key", both, both, extra, ""},
			{"new key during clear", "{}", "{}", extra, ""},
			{"too many keys", tooMany, tooMany, both, ""},
			{"changed name", edited, edited, both, ""},
			{"changed event URL", both, both, both, ""},
		} {
			if tc.name == "changed name" && !member || tc.name == "changed event URL" && member {
				continue
			}
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				route := "PATCH /lobbies/7"
				identity := `"id":"7","application_id":"30"`
				before, after := `"idle_timeout_seconds":300`, `"idle_timeout_seconds":600`
				if member {
					route = "PUT /lobbies/7/members/2"
					identity = `"id":"7/2","application_id":"30","lobby_id":"7","user_id":"2"`
					before, after = `"additional_name":"Before"`, `"additional_name":"After"`
				}
				live := before
				switch tc.name {
				case "changed name":
					live, after = `"additional_name":"private"`, before
				case "changed event URL":
					const url = `"override_event_webhooks_url":"https://%s.example.invalid/hook"`
					before, after, live = fmt.Sprintf(url, "old"), fmt.Sprintf(url, "new"), fmt.Sprintf(url, "private")
				}
				state := func(fields, metadata string) string {
					return fmt.Sprintf(`{%s,%s,"metadata":%s}`, identity, fields, metadata)
				}
				var want map[string]any
				if tc.metadata != "" {
					fields := after
					if member || tc.plan != both {
						fields += `,"metadata":` + tc.metadata
					}
					if err := json.Unmarshal([]byte("{"+fields+"}"), &want); err != nil {
						t.Fatal(err)
					}
				}
				readback := tc.plan
				switch tc.name {
				case "null after clear":
					readback = "null"
				case "unconfirmed clear":
					readback = extra
				}
				var writes atomic.Int32
				server := providerProtocol(t, func(w http.ResponseWriter, req *http.Request) {
					switch req.Method + " " + req.URL.Path {
					case "GET /applications/@me":
						fmt.Fprint(w, `{"id":"30"}`)
					case "GET /lobbies/7":
						fmt.Fprintf(w, `{"id":"7","application_id":"30",%s,"metadata":%s,"members":[{"id":"2","flags":0,%s,"metadata":%s}]}`, live, tc.live, live, tc.live)
					case route:
						if writes.Add(1) != 1 || !reflect.DeepEqual(decodeObject(req), want) {
							t.Error("unplanned change to lobby data")
						}
						if member {
							fmt.Fprintf(w, `{"id":"2","flags":0,"additional_name":"After","metadata":%s}`, readback)
						} else {
							fmt.Fprintf(w, `{"id":"7","application_id":"30","members":[],"metadata":%s}`, readback)
						}
					default:
						t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
						w.WriteHeader(http.StatusBadRequest)
					}
				})
				config := state(after, tc.config)
				if tc.name == "ignored identity" {
					// Even a different raw owner or member must not change the route.
					if member {
						config = strings.NewReplacer(`"lobby_id":"7"`, `"lobby_id":"8"`, `"user_id":"2"`, `"user_id":"9"`).Replace(config)
					} else {
						config = strings.Replace(config, `"application_id":"30"`, `"application_id":"31"`, 1)
					}
				}
				resp, err := server.ApplyResourceChange(t.Context(), &tfprotov6.ApplyResourceChangeRequest{
					TypeName: kind, PriorState: protocolValue(state(before, both)),
					Config: protocolValue(config), PlannedState: protocolValue(state(after, tc.plan)),
				})
				if err != nil {
					t.Fatal(err)
				}
				problem := ""
				if tc.name == "too many keys" {
					problem = "Lobby metadata too large"
				} else if tc.metadata == "" {
					problem = "changed since planning"
				} else if tc.name == "unconfirmed clear" {
					problem = "metadata"
				}
				assertProtocolErrors(t, resp.Diagnostics, problem)
				if (writes.Load() == 0) != (tc.metadata == "") {
					t.Fatalf("unexpected number of writes: %d", writes.Load())
				}
				for _, d := range resp.Diagnostics {
					if strings.Contains(d.Summary+d.Detail, "private") {
						t.Error("sensitive metadata leaked in diagnostic")
					}
				}
			})
		}
	}
}

func TestLobbyUpdateRejectsDifferentMember(t *testing.T) {
	const member = `{"id":"7/2","application_id":"30","lobby_id":"7","user_id":"2"}`
	for _, field := range []struct{ name, kind, state, old, next string }{
		{"id", "discord_lobby_member", member, "7/2", "7/9"},
		{"application_id", "discord_lobby_member", member, "30", "31"},
		{"lobby_id", "discord_lobby_member", member, "7", "8"},
		{"user_id", "discord_lobby_member", member, "2", "9"},
		{"inconsistent state", "discord_lobby_member", strings.Replace(member, "7/2", "7/9", 1), "", ""},
		{"lobby", "discord_lobby", `{"id":"7","application_id":"30"}`, "7", "8"},
		{"application", "discord_application", `{"id":"30"}`, "30", "31"},
	} {
		t.Run(field.name, func(t *testing.T) {
			server := providerProtocol(t, func(w http.ResponseWriter, _ *http.Request) {
				t.Error("contacted Discord with an inconsistent identity")
				w.WriteHeader(http.StatusBadRequest)
			})
			plan := strings.Replace(field.state, `"`+field.old+`"`, `"`+field.next+`"`, 1)
			resp, err := server.ApplyResourceChange(t.Context(), &tfprotov6.ApplyResourceChangeRequest{
				TypeName: field.kind, PriorState: protocolValue(field.state),
				Config: protocolValue(field.state), PlannedState: protocolValue(plan),
			})
			if err != nil {
				t.Fatal(err)
			}
			assertProtocolErrors(t, resp.Diagnostics, "Unexpected ")
		})
	}
}

// The member endpoint is an upsert. Only a create may grant access.
func TestLobbyUpdateRequiresConfirmedMember(t *testing.T) {
	const prior = `{"id":"7/2","application_id":"30","lobby_id":"7","user_id":"2","additional_name":"Before","flags":0}`
	const config = `{"lobby_id":"7","user_id":"2","additional_name":"After"}`
	const other = `,"members":[{"id":"8","flags":1}]`
	for _, tc := range []struct {
		name, members, problem string
		create                 bool
	}{
		{"missing member", other, "cannot confirm", false},
		{"empty list", `,"members":[]`, "cannot confirm", false},
		{"missing list", "", "missing lobby members", false},
		{"null list", `,"members":null`, "missing lobby members", false},
		{"duplicate ID", `,"members":[{"id":"2","flags":0},{"id":"2","flags":1}]`, "duplicate lobby member ID", false},
		{"invalid ID", `,"members":[{"id":"2","flags":0},{}]`, "invalid or duplicate", false},
		{"explicit create", other, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var puts atomic.Int32
			server := providerProtocol(t, func(w http.ResponseWriter, req *http.Request) {
				switch req.Method + " " + req.URL.Path {
				case "GET /applications/@me":
					fmt.Fprint(w, `{"id":"30"}`)
				case "GET /lobbies/7":
					fmt.Fprintf(w, `{"id":"7","application_id":"30"%s}`, tc.members)
				case "PUT /lobbies/7/members/2":
					if puts.Add(1) != 1 || !tc.create || !reflect.DeepEqual(decodeObject(req), map[string]any{"additional_name": "After"}) {
						t.Error("unplanned membership grant")
					}
					fmt.Fprint(w, `{"id":"2","flags":0,"additional_name":"After"}`)
				default:
					t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			state := prior
			if tc.create {
				state = "null"
			}
			ctx := t.Context()
			resp, err := server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
				TypeName: "discord_lobby_member", PriorState: protocolValue(state),
				Config: protocolValue(config), PlannedState: protocolValue(config),
			})
			if err != nil {
				t.Fatal(err)
			}
			assertProtocolErrors(t, resp.Diagnostics, tc.problem)
			bound := resourceState(t, NewLobbyMemberResource(), prior)
			updated, err := resp.NewState.Unmarshal(bound.Schema.Type().TerraformType(ctx))
			if err != nil || updated.IsNull() || !tc.create && !updated.Equal(bound.Raw) || (puts.Load() == 1) != tc.create {
				t.Fatalf("unexpected state or PUT count %d: %v", puts.Load(), err)
			}
			if tc.create {
				bound.Raw = updated
				var m lobbyMemberModel
				if bound.Get(ctx, &m).HasError() || m.ID.ValueString() != "7/2" || m.ApplicationID.ValueString() != "30" {
					t.Error("the confirmed create did not bind the intended member")
				}
			} else if tc.problem != "cannot confirm" {
				read, err := server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{
					TypeName: "discord_lobby_member", CurrentState: protocolValue(prior),
				})
				if err != nil {
					t.Fatal(err)
				}
				assertProtocolErrors(t, read.Diagnostics, tc.problem)
				got, err := read.NewState.Unmarshal(bound.Schema.Type().TerraformType(ctx))
				if err != nil || !got.Equal(bound.Raw) {
					t.Error("an incomplete or ambiguous GET lost the membership")
				}
			}
		})
	}
}

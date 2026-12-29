package provider

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

const (
	lobbyCallback = "https://events.example.invalid/path-private?key=test-only"
	otherCallback = "https://other.example.invalid/another-private"
)

func checkLobbyDiagnostics(t *testing.T, d diag.Diagnostics) {
	t.Helper()
	for _, item := range d {
		message := item.Detail() + item.Summary()
		if strings.Contains(message, "-private") || strings.Contains(message, "example.invalid") || strings.Contains(message, "test-only") {
			t.Fatal("sensitive lobby URL appeared in a diagnostic")
		}
	}
}

func TestLobbyWebhookValidation(t *testing.T) {
	ctx := t.Context()
	var rs resource.SchemaResponse
	NewLobbyResource().Schema(ctx, resource.SchemaRequest{}, &rs)
	var ds datasource.SchemaResponse
	NewLobbyDataSource().Schema(ctx, datasource.SchemaRequest{}, &ds)
	resourceURL := rs.Schema.Attributes[lobbyWebhookKey]
	dataURL := ds.Schema.Attributes[lobbyWebhookKey]
	if !resourceURL.IsSensitive() || !resourceURL.IsOptional() || resourceURL.IsComputed() || !dataURL.IsSensitive() || !dataURL.IsComputed() || dataURL.IsOptional() {
		t.Fatal("unsafe URL schema")
	}
	assertResourceValidation(t, "lobby", `{"application_id":"30","override_event_webhooks_url":null}`, "")
	const host = "https://example.invalid/"
	for _, value := range []string{lobbyCallback, "http://example.invalid/callback", host + strings.Repeat("x", 512-len(host))} {
		assertResourceValidation(t, "lobby", fmt.Sprintf(`{"application_id":"30","override_event_webhooks_url":%q}`, value), "")
	}
	for _, value := range []string{"", "/relative", "file:///private", "https://", "https://:443/path-private", "https://example.invalid/path private", "https://example.invalid/%xx", host + strings.Repeat("x", 513-len(host))} {
		assertResourceValidation(t, "lobby", fmt.Sprintf(`{"application_id":"30","override_event_webhooks_url":%q}`, value), "Invalid lobby event URL")
		var d diag.Diagnostics
		checkLobbyWebhook(types.StringValue(value), false, &d)
		checkLobbyDiagnostics(t, d)
	}
	r := NewLobbyResource()
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		t.Error("unknown callback caused an API request")
		w.WriteHeader(400)
	})
	config := resourceState(t, r, `{"application_id":"30"}`)
	if d := config.SetAttribute(ctx, path.Root(lobbyWebhookKey), types.StringUnknown()); d.HasError() {
		t.Fatal(d)
	}
	var validation resource.ValidateConfigResponse
	r.(resource.ResourceWithValidateConfig).ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config(config)}, &validation)
	if validation.Diagnostics.HasError() {
		t.Fatal(validation.Diagnostics)
	}
	resp := resource.CreateResponse{State: resourceState(t, r, "null")}
	r.Create(ctx, resource.CreateRequest{Config: tfsdk.Config(config), Plan: tfsdk.Plan(config)}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("unresolved callback was silently omitted")
	}
}

func lobbyReply(extra string) string {
	return `{"id":"7","application_id":"30","metadata":{},"members":[],"flags":0` + extra + "}"
}

func lobbyEcho(value string) string {
	return fmt.Sprintf(`,"override_event_webhooks_url":%q`, value)
}

func TestLobbyWebhookPrivacy(t *testing.T) {
	for _, tc := range []struct {
		config, extra string
		want          types.String
	}{
		{`{"lobby_id":"7"}`, lobbyEcho(lobbyCallback), types.StringNull()},
		{`{"lobby_id":"7","include_metadata":true,"include_members":true,"include_override_event_webhooks_url":false}`, lobbyEcho(lobbyCallback), types.StringNull()},
		{`{"lobby_id":"7","include_override_event_webhooks_url":true}`, lobbyEcho(lobbyCallback), types.StringValue(lobbyCallback)},
		{`{"lobby_id":"7","include_override_event_webhooks_url":true}`, "", types.StringNull()},
		{`{"lobby_id":"7","include_override_event_webhooks_url":true}`, `,"override_event_webhooks_url":null`, types.StringNull()},
	} {
		get := func(w http.ResponseWriter, q *http.Request) {
			switch q.Method + " " + q.URL.RequestURI() {
			case "GET /applications/@me":
				fmt.Fprint(w, `{"id":"30"}`)
			case "GET /lobbies/7":
				fmt.Fprint(w, lobbyReply(tc.extra))
			default:
				t.Errorf("unexpected request %s %s", q.Method, q.URL)
				w.WriteHeader(400)
			}
		}
		got := readDataSource(t, NewLobbyDataSource(), tc.config, get, "")
		if !got[lobbyWebhookKey].Equal(tc.want) {
			t.Error("wrong lobby lookup opt-in behavior")
		}
		r := NewLobbyResource()
		mockResource(t, r, get)
		for _, state := range []string{`{"id":"7"}`, `{"id":"7","application_id":"30","metadata":{}}`} {
			prior := resourceState(t, r, state)
			resp := resource.ReadResponse{State: prior}
			r.Read(t.Context(), resource.ReadRequest{State: prior}, &resp)
			checkLobbyDiagnostics(t, resp.Diagnostics)
			var m lobbyModel
			if resp.Diagnostics.HasError() || resp.State.Get(t.Context(), &m).HasError() || !m.OverrideURL.IsNull() || !m.OverrideURLVerified.IsNull() {
				t.Fatal("import or legacy refresh retained an unrequested URL")
			}
		}
	}
}

func TestLobbyWebhookWriteConfirmation(t *testing.T) {
	config := fmt.Sprintf(`{"application_id":"30","override_event_webhooks_url":%q}`, lobbyCallback)
	const cleared = `,"override_event_webhooks_url":null`
	const malformed = `,"override_event_webhooks_url":{"url":"path-private"}`
	for _, tc := range []struct {
		name, echo, readback string
		value                types.String
		verified, failed     bool
		message              string
	}{
		{"reported", lobbyEcho(lobbyCallback), lobbyEcho(lobbyCallback), types.StringValue(lobbyCallback), true, false, ""},
		{"fresh GET", "", lobbyEcho(lobbyCallback), types.StringValue(lobbyCallback), true, false, ""},
		{"not reported", "", "", types.StringValue(lobbyCallback), false, false, "Unverified lobby event URL"},
		{"forbidden read", "", "forbidden", types.StringValue(lobbyCallback), false, false, "Unable to verify lobby event URL"},
		{"explicit null", cleared, "", types.StringNull(), false, true, "Conflicting lobby event URL"},
		{"different", lobbyEcho(otherCallback), "", types.StringValue(otherCallback), false, true, "Conflicting lobby event URL"},
		{"readback null", "", cleared, types.StringNull(), false, true, "Conflicting lobby event URL"},
		{"readback different", "", lobbyEcho(otherCallback), types.StringValue(otherCallback), false, true, "Conflicting lobby event URL"},
		{"unexpected owner", "", "foreign", types.StringValue(lobbyCallback), false, true, "Unexpected lobby"},
		{"unreadable lobby", "", "unreadable", types.StringValue(lobbyCallback), false, true, "did not return a readable lobby"},
		{"malformed", malformed, "", types.StringValue(lobbyCallback), false, false, "invalid type"},
		{"still malformed", malformed, malformed, types.StringValue(lobbyCallback), false, false, "invalid type"},
		{"malformed then confirmed", malformed, lobbyEcho(lobbyCallback), types.StringValue(lobbyCallback), true, false, ""},
		{"wrong then confirmed", lobbyEcho(otherCallback), lobbyEcho(lobbyCallback), types.StringValue(lobbyCallback), true, false, ""},
		{"null then confirmed", cleared, lobbyEcho(lobbyCallback), types.StringValue(lobbyCallback), true, false, ""},
		{"conflict then malformed", lobbyEcho(otherCallback), malformed, types.StringValue(otherCallback), false, true, "Conflicting lobby event URL"},
		{"conflict then forbidden", lobbyEcho(otherCallback), "forbidden", types.StringValue(otherCallback), false, true, "Conflicting lobby event URL"},
		{"malformed then null", malformed, cleared, types.StringNull(), false, true, "Conflicting lobby event URL"},
	} {
		for _, op := range []string{"POST", "PATCH"} {
			t.Run(op+"/"+tc.name, func(t *testing.T) {
				r := NewLobbyResource()
				var reads, writes atomic.Int32
				server := providerProtocol(t, func(w http.ResponseWriter, q *http.Request) {
					switch q.Method + " " + q.URL.RequestURI() {
					case "GET /applications/@me":
						fmt.Fprint(w, `{"id":"30"}`)
					case "GET /lobbies/7":
						if writes.Load() == 0 {
							fmt.Fprint(w, lobbyReply(lobbyEcho(otherCallback)))
							return
						}
						reads.Add(1)
						switch tc.readback {
						case "forbidden":
							http.Error(w, fmt.Sprintf(`{"message":%q,"code":50013}`, lobbyCallback), http.StatusForbidden)
						case "foreign":
							fmt.Fprint(w, strings.Replace(lobbyReply(lobbyEcho(otherCallback)), `"30"`, `"31"`, 1))
						case "unreadable":
							fmt.Fprintf(w, `{"members":%q}`, lobbyCallback)
						default:
							fmt.Fprint(w, lobbyReply(tc.readback))
						}
					case "POST /lobbies", "PATCH /lobbies/7":
						body := decodeObject(q)
						if q.Method != op || writes.Add(1) != 1 || len(body) != 1 || body[lobbyWebhookKey] != lobbyCallback {
							t.Error("unexpected or repeated mutation")
						}
						if op == "POST" {
							w.WriteHeader(201)
						}
						fmt.Fprint(w, lobbyReply(tc.echo))
					default:
						t.Errorf("unexpected request %s %s", q.Method, q.URL)
						w.WriteHeader(400)
					}
				})
				ctx := t.Context()
				prior := "null"
				if op == "PATCH" {
					prior = `{"id":"7","application_id":"30"}`
				}
				resp, err := server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
					TypeName: "discord_lobby", PriorState: protocolValue(prior),
					PlannedState: protocolValue(config), Config: protocolValue(config),
				})
				if err != nil {
					t.Fatal(err)
				}
				var failed bool
				var messages string
				for _, item := range resp.Diagnostics {
					failed = failed || item.Severity == tfprotov6.DiagnosticSeverityError
					messages += item.Summary + " " + item.Detail
				}
				if strings.Contains(messages, "-private") || strings.Contains(messages, "example.invalid") || strings.Contains(messages, "test-only") {
					t.Fatal("event URL in diagnostic")
				}
				if failed != tc.failed || !strings.Contains(messages, tc.message) || (tc.message == "" && len(resp.Diagnostics) > 0) {
					t.Fatalf("unexpected diagnostics %s", messages)
				}
				if writes.Load() != 1 || reads.Load() > 1 || (reads.Load() == 1) != (op == "POST" || tc.echo != lobbyEcho(lobbyCallback)) {
					t.Fatal("wrong number of write or confirmation requests")
				}
				pending := op == "POST" && (tc.readback == "forbidden" || tc.readback == "foreign" || tc.readback == "unreadable")
				if strings.Contains(messages, "state rm") != pending {
					t.Fatal("only a pending first read should suggest recovery after confirmed loss")
				}
				if strings.Contains(string(resp.Private), lobbyPendingRead) != pending || strings.Contains(string(resp.Private), "private") {
					t.Fatal("unexpected visibility marker or private data")
				}
				state := resourceState(t, r, prior)
				state.Raw, err = resp.NewState.Unmarshal(state.Schema.Type().TerraformType(ctx))
				if err != nil {
					t.Fatal(err)
				}
				var m lobbyModel
				if state.Get(ctx, &m).HasError() || m.ID.ValueString() != "7" || m.ApplicationID.ValueString() != "30" || !m.OverrideURL.Equal(tc.value) || !m.OverrideURLVerified.Equal(types.BoolValue(tc.verified)) {
					t.Fatal("lost lobby identity or incorrect webhook state")
				}
			})
		}
	}
}

func TestLobbyWebhookErrorRedaction(t *testing.T) {
	config := fmt.Sprintf(`{"application_id":"30","override_event_webhooks_url":%q}`, lobbyCallback)
	for _, op := range []string{"POST", "PATCH", "GET", "DELETE", "bot"} {
		t.Run(op, func(t *testing.T) {
			r := NewLobbyResource()
			handler := func(w http.ResponseWriter, q *http.Request) {
				if q.URL.Path == "/applications/@me" && op != "bot" {
					fmt.Fprint(w, `{"id":"30"}`)
					return
				}
				if q.URL.Path == "/lobbies/7" && q.Method == "GET" && op != "GET" {
					fmt.Fprint(w, lobbyReply(lobbyEcho(otherCallback)))
					return
				}
				http.Error(w, fmt.Sprintf(`{"code":50013,"message":"invalid private callback %s"}`, lobbyCallback), http.StatusForbidden)
			}
			mockResource(t, r, handler)
			ctx := t.Context()
			cfg := resourceState(t, r, config)
			prior := resourceState(t, r, `{"id":"7","application_id":"30"}`)
			var d diag.Diagnostics
			switch op {
			case "POST":
				resp := resource.CreateResponse{State: resourceState(t, r, "null")}
				r.Create(ctx, resource.CreateRequest{Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg)}, &resp)
				d = resp.Diagnostics
			case "PATCH":
				resp := resource.UpdateResponse{State: prior}
				r.Update(ctx, resource.UpdateRequest{Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg), State: prior}, &resp)
				d = resp.Diagnostics
			case "DELETE":
				resp := resource.DeleteResponse{State: prior}
				r.Delete(ctx, resource.DeleteRequest{State: prior}, &resp)
				d = resp.Diagnostics
			default:
				resp := resource.ReadResponse{State: prior}
				r.Read(ctx, resource.ReadRequest{State: prior}, &resp)
				if !resp.State.Raw.Equal(prior.Raw) {
					t.Error("read error dropped state")
				}
				d = resp.Diagnostics
				source := NewLobbyDataSource().(*lookupDataSource)
				err := source.read(ctx, r.(*lobbyResource).client, lookupFields{"lobby_id": types.StringValue("7")})
				if err == nil || strings.Contains(err.Error(), "example.invalid") || strings.Contains(err.Error(), "test-only") {
					t.Error("unsafe data source error")
				}
			}
			checkLobbyDiagnostics(t, d)
			if !d.HasError() || op != "bot" && !strings.Contains(fmt.Sprint(d), "50013") {
				t.Error("missing sanitized error or Discord code")
			}
		})
	}
}

func TestLobbyWebhookConditionalPatch(t *testing.T) {
	for _, tc := range []struct {
		name, live           string
		configured, previous bool
	}{
		{"unmanaged", lobbyEcho(otherCallback), false, false},
		{"stop managing", lobbyEcho(lobbyCallback), false, true},
		{"already set", lobbyEcho(lobbyCallback), true, false},
		{"omitted response", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewLobbyResource()
			var patches atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "GET /applications/@me":
					fmt.Fprint(w, `{"id":"30"}`)
					return
				case "GET /lobbies/7":
				case "PATCH /lobbies/7":
					body := decodeObject(q)
					if patches.Add(1) != 1 || len(body) != 1 || body["idle_timeout_seconds"] != float64(60) {
						t.Error("unrelated change touched a webhook, metadata or members")
					}
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
					return
				}
				fmt.Fprint(w, lobbyReply(tc.live))
			})
			fields := func(enabled bool) string {
				if enabled {
					return lobbyEcho(lobbyCallback)
				}
				return ""
			}
			cfg := resourceState(t, r, `{"application_id":"30","idle_timeout_seconds":60`+fields(tc.configured)+"}")
			prior := resourceState(t, r, `{"id":"7","application_id":"30","idle_timeout_seconds":30`+fields(tc.previous)+"}")
			resp := resource.UpdateResponse{State: prior}
			r.Update(t.Context(), resource.UpdateRequest{Config: tfsdk.Config(cfg), Plan: tfsdk.Plan(cfg), State: prior}, &resp)
			checkLobbyDiagnostics(t, resp.Diagnostics)
			var m lobbyModel
			if resp.Diagnostics.HasError() || patches.Load() != 1 || resp.State.Get(t.Context(), &m).HasError() || known(m.OverrideURL) != tc.configured || known(m.OverrideURLVerified) != tc.configured {
				t.Fatal("omission or URL ownership changed on an unrelated edit")
			}
		})
	}
}

func TestLobbyWebhookRefresh(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		want        types.String
		verified    types.Bool
		warn        bool
	}{
		{"unchanged", lobbyEcho(lobbyCallback), types.StringValue(lobbyCallback), types.BoolValue(true), false},
		{"external change", lobbyEcho(otherCallback), types.StringValue(otherCallback), types.BoolValue(true), false},
		{"external removal", `,"override_event_webhooks_url":null`, types.StringNull(), types.BoolNull(), false},
		{"unreported", "", types.StringValue(lobbyCallback), types.BoolValue(false), true},
		{"unreadable", `,"override_event_webhooks_url":true`, types.StringValue(lobbyCallback), types.BoolValue(false), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewLobbyResource()
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.RequestURI() {
				case "GET /applications/@me":
					fmt.Fprint(w, `{"id":"30"}`)
				case "GET /lobbies/7":
					fmt.Fprint(w, lobbyReply(tc.extra))
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			state := resourceState(t, r, `{"id":"7","application_id":"30","override_event_webhooks_url_verified":true`+lobbyEcho(lobbyCallback)+"}")
			for i := range 2 {
				resp := resource.ReadResponse{State: state}
				r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
				checkLobbyDiagnostics(t, resp.Diagnostics)
				var m lobbyModel
				if resp.Diagnostics.HasError() || (len(resp.Diagnostics) > 0) != tc.warn || resp.State.Get(t.Context(), &m).HasError() || !m.OverrideURL.Equal(tc.want) || !m.OverrideURLVerified.Equal(tc.verified) {
					t.Fatalf("unexpected URL or verification status after refresh %d", i+1)
				}
				state = resp.State
			}
		})
	}
}

func TestLobbyWebhookPendingVisibility(t *testing.T) {
	const (
		kind   = "discord_lobby"
		config = `{"application_id":"30","override_event_webhooks_url":"https://events.example.invalid/path-private?key=test-only"}`
	)
	for _, post := range []string{lobbyReply(""), lobbyReply(lobbyEcho(lobbyCallback)), `{"id":"7","application_id":"30","members":true}`} {
		var requests, mode atomic.Int32
		server := providerProtocol(t, func(w http.ResponseWriter, q *http.Request) {
			requests.Add(1)
			switch q.Method + " " + q.URL.RequestURI() {
			case "GET /applications/@me":
				fmt.Fprint(w, `{"id":"30"}`)
			case "POST /lobbies":
				fmt.Fprint(w, post)
			case "GET /lobbies/7":
				switch mode.Load() {
				case 0:
					http.Error(w, `{"code":10031,"message":"path-private"}`, 404)
				case 1:
					fmt.Fprint(w, `{"id":"7","application_id":"30","members":[{"id":"1"},{"id":"1"}]}`)
				case 2:
					fmt.Fprint(w, lobbyReply(""))
				}
			default:
				t.Errorf("unexpected request %s %s", q.Method, q.URL)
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
		want := ""
		if strings.Contains(post, `"members":true`) {
			want = "Unexpected lobby response"
		}
		assertProtocolErrors(t, created.Diagnostics, want)
		if !strings.Contains(string(created.Private), lobbyPendingRead) || strings.Contains(string(created.Private), "private") {
			t.Fatal("expected a non-sensitive visibility marker")
		}
		before := requests.Load()
		for _, planned := range []string{"null", config} {
			change, err := server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
				TypeName: kind, PriorState: created.NewState, PlannedState: protocolValue(planned), Config: protocolValue(planned), PlannedPrivate: created.Private,
			})
			if err != nil {
				t.Fatal(err)
			}
			assertProtocolErrors(t, change.Diagnostics, "not yet verified")
			if requests.Load() != before || !strings.Contains(string(change.Private), lobbyPendingRead) {
				t.Fatal("pending update or delete made a request or lost its marker")
			}
		}
		for i, tc := range []struct {
			response         int32
			problem          string
			pending, missing bool
		}{
			{0, "not yet verified", true, false}, {1, "not yet verified", true, false}, {2, "", false, false}, {0, "", false, true},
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
			for _, d := range read.Diagnostics {
				if strings.Contains(d.Detail, "path-private") {
					t.Fatal("private lobby data in diagnostic")
				}
			}
			state := resourceState(t, NewLobbyResource(), "null")
			state.Raw, err = read.NewState.Unmarshal(state.Schema.Type().TerraformType(ctx))
			if err != nil || state.Raw.IsNull() != tc.missing || strings.Contains(string(read.Private), lobbyPendingRead) != tc.pending {
				t.Fatalf("read %d dropped the identity or changed the marker prematurely: %v", i, err)
			}
			if !tc.missing {
				var m lobbyModel
				if state.Get(ctx, &m).HasError() || m.ID.ValueString() != "7" || m.ApplicationID.ValueString() != "30" {
					t.Fatal("lost the original lobby identity")
				}
			}
			created.NewState, created.Private = read.NewState, read.Private
		}
	}
}

func TestLobbyWebhookBotIdentity(t *testing.T) {
	for _, tc := range []struct {
		status        int
		body, problem string
	}{
		{200, `{"id":"31"}`, "configured bot token selects application"},
		{200, `{"id":"path-private"}`, "cannot verify the bot application"},
		{200, `{"id":"path-private"`, "cannot verify the bot application"},
		{401, `{"code":40001,"message":"path-private"}`, "status 401 (code 40001)"},
		{404, `{"code":10031,"message":"path-private"}`, "status 404 (code 10031)"},
		{403, `{"code":50013,"message":"path-private"}`, "status 403 (code 50013)"},
		{403, `path-private`, "status 403"},
	} {
		handler := func(w http.ResponseWriter, q *http.Request) {
			if q.Method != "GET" || q.URL.RequestURI() != "/applications/@me" {
				t.Errorf("unexpected request to %s %s", q.Method, q.URL)
			}
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}
		if tc.status != http.StatusOK {
			server := providerProtocol(t, handler)
			read, err := server.ReadDataSource(t.Context(), &tfprotov6.ReadDataSourceRequest{TypeName: "discord_lobby", Config: protocolValue(`{"lobby_id":"7"}`)})
			if err != nil {
				t.Fatal(err)
			}
			assertProtocolErrors(t, read.Diagnostics, tc.problem)
			for _, d := range read.Diagnostics {
				if strings.Contains(d.Summary+d.Detail, "path-private") {
					t.Fatal("bot lookup leaked a response on the lobby data source")
				}
			}
		}
		for _, obj := range []struct {
			r     resource.Resource
			state string
		}{
			{NewLobbyResource(), `{"id":"7","application_id":"30"}`},
			{NewLobbyMemberResource(), `{"id":"7/2","lobby_id":"7","user_id":"2","application_id":"30"}`},
		} {
			mockResource(t, obj.r, handler)
			state := resourceState(t, obj.r, obj.state)
			read := resource.ReadResponse{State: state}
			obj.r.Read(t.Context(), resource.ReadRequest{State: state}, &read)
			del := resource.DeleteResponse{State: state}
			obj.r.Delete(t.Context(), resource.DeleteRequest{State: state}, &del)
			for _, d := range []diag.Diagnostics{read.Diagnostics, del.Diagnostics} {
				checkLobbyDiagnostics(t, d)
				if !d.HasError() || !strings.Contains(fmt.Sprint(d), tc.problem) {
					t.Fatalf("unhelpful bot diagnostic %v", d)
				}
			}
			if !state.Raw.Equal(read.State.Raw) || !state.Raw.Equal(del.State.Raw) {
				t.Fatal("a bot lookup changed the resource binding")
			}
		}
	}
}

func TestLobbyWebhookDeleteChecks(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status       int
		reply        string
		fail, remove bool
	}{
		{"confirmed", 200, lobbyReply(""), false, true},
		{"known missing", 404, `{"code":10031}`, false, false},
		{"other resource", 404, `{"code":10003}`, true, false},
		{"proxy", 404, "upstream path-private", true, false},
		{"forbidden", 403, `{"code":50013,"message":"path-private"}`, true, false},
		{"foreign", 200, `{"id":"7","application_id":"31","members":[]}`, true, false},
		{"different ID", 200, `{"id":"8","application_id":"30","members":[]}`, true, false},
		{"incomplete", 200, `{"id":"7","application_id":"30"}`, true, false},
		{"broken", 200, "path-private", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bots, gets, deletes atomic.Int32
			r := NewLobbyResource()
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.RequestURI() {
				case "GET /applications/@me":
					bots.Add(1)
					fmt.Fprint(w, `{"id":"30"}`)
				case "GET /lobbies/7":
					if bots.Load() != 1 {
						t.Error("lobby read before bot verification")
					}
					gets.Add(1)
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.reply)
				case "DELETE /lobbies/7":
					if gets.Load() != 1 {
						t.Error("delete before verification")
					}
					deletes.Add(1)
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected %s %s", q.Method, q.URL)
				}
			})
			prior := resourceState(t, r, `{"id":"7","application_id":"30"}`)
			del := resource.DeleteResponse{State: prior}
			r.Delete(t.Context(), resource.DeleteRequest{State: prior}, &del)
			checkLobbyDiagnostics(t, del.Diagnostics)
			if del.Diagnostics.HasError() != tc.fail || bots.Load() != 1 || gets.Load() != 1 || (deletes.Load() == 1) != tc.remove || deletes.Load() > 1 {
				t.Fatalf("delete verification failed, GET %d DELETE %d diags %v", gets.Load(), deletes.Load(), del.Diagnostics)
			}
			if tc.fail && !del.State.Raw.Equal(prior.Raw) {
				t.Error("lost the original lobby binding")
			}
		})
	}
}

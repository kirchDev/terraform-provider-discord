package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func inviteTestClient(t *testing.T, handler http.HandlerFunc) *client.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return client.New(srv.URL, "mock", "")
}

func inviteTestSet(t *testing.T, ids ...string) types.Set {
	t.Helper()
	if ids == nil {
		ids = []string{}
	}
	set, diags := types.SetValueFrom(t.Context(), types.StringType, ids)
	if diags.HasError() {
		t.Fatal(diags)
	}
	return set
}

func TestInviteV10Schemas(t *testing.T) {
	ctx := t.Context()
	for _, r := range []resource.Resource{NewInviteResource(), NewInviteTargetUserResource()} {
		var resp resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &resp)
		if d := resp.Schema.ValidateImplementation(ctx); d.HasError() {
			t.Errorf("%T: %v", r, d)
		}
	}
	for _, ds := range []datasource.DataSource{NewInviteDataSource(), NewChannelInvitesDataSource(), NewGuildInvitesDataSource(), NewInviteTargetUsersDataSource()} {
		var resp datasource.SchemaResponse
		ds.Schema(ctx, datasource.SchemaRequest{}, &resp)
		if d := resp.Schema.ValidateImplementation(ctx); d.HasError() {
			t.Errorf("%T: %v", ds, d)
		}
	}
}

func TestInviteV10Validation(t *testing.T) {
	stream, app := types.Int64Value(1), types.Int64Value(2)
	id := types.StringValue(inviteBot)
	for _, tc := range []struct {
		name  string
		model inviteResourceModel
		valid bool
	}{
		{"stream", inviteResourceModel{TargetType: stream, TargetUserID: id}, true},
		{"application", inviteResourceModel{TargetType: app, TargetApplicationID: id}, true},
		{"unknown target", inviteResourceModel{TargetType: types.Int64Unknown(), TargetApplicationID: id}, true},
		{"unknown user", inviteResourceModel{TargetType: stream, TargetUserID: types.StringUnknown()}, true},
		{"missing stream user", inviteResourceModel{TargetType: stream}, false},
		{"missing application", inviteResourceModel{TargetType: app}, false},
		{"missing type", inviteResourceModel{TargetUserID: id}, false},
		{"both targets", inviteResourceModel{TargetType: app, TargetUserID: id, TargetApplicationID: id}, false},
		{"application on stream", inviteResourceModel{TargetType: stream, TargetApplicationID: id}, false},
		{"target list only", inviteResourceModel{TargetUserIDs: inviteTestSet(t, inviteBot)}, true},
		{"csv line break", inviteResourceModel{TargetUserIDs: inviteTestSet(t, "123\n456")}, false},
		{"overflow", inviteResourceModel{TargetUserIDs: inviteTestSet(t, "18446744073709551616")}, false},
		{"role", inviteResourceModel{RoleIDs: inviteTestSet(t, "abc")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var diags diag.Diagnostics
			tc.model.validateTargets(&diags)
			if tc.valid == diags.HasError() {
				t.Fatalf("valid = %t, diagnostics: %v", tc.valid, diags)
			}
		})
	}
	for _, id := range []string{"", "/123", "code", "code/123/456", "code/123?abc", "../123", "https://discord.gg/example/123"} {
		var resp resource.ImportStateResponse
		(&inviteTargetUserResource{}).ImportState(t.Context(), resource.ImportStateRequest{ID: id}, &resp)
		if !resp.Diagnostics.HasError() {
			t.Errorf("accepted malformed target user import ID %q", id)
		}
	}
}

func TestInviteTargetCSV(t *testing.T) {
	for _, raw := range []string{"", "user_ids\n123", "user_id,username\n123,test", "user_id\n123,456", "user_id\n-1", "user_id\n123\nno", "user_id\n\"123"} {
		if _, err := parseInviteTargets([]byte(raw)); err == nil {
			t.Errorf("accepted invalid CSV %q", raw)
		}
	}
	got, err := parseInviteTargets([]byte("\ufeffuser_id\r\n\"18446744073709551615\"\r\n111\r\n111\r\n"))
	if err != nil || !slices.Equal(got, []string{"111", "18446744073709551615"}) {
		t.Fatalf("CSV IDs = %v, %v", got, err)
	}
	got, err = parseInviteTargets([]byte("user_id\n"))
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty CSV returned %v, %v", got, err)
	}
}

func TestInviteV10Age(t *testing.T) {
	legacy := types.Int64Value(2592000)
	for _, tc := range []struct {
		name       string
		age, prior types.Int64
		fail, warn bool
	}{
		{"unlimited", types.Int64Value(0), types.Int64Null(), false, false},
		{"seven days", types.Int64Value(604800), types.Int64Null(), false, false},
		{"above limit", types.Int64Value(604801), types.Int64Null(), true, false},
		{"negative", types.Int64Value(-1), types.Int64Null(), true, false},
		{"unchanged", legacy, legacy, false, true},
		{"changed", types.Int64Value(604801), legacy, true, false},
		{"omitted", types.Int64Null(), legacy, false, false},
		{"deferred", types.Int64Unknown(), legacy, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var diags diag.Diagnostics
			validateInviteAge(tc.age, tc.prior, &diags)
			if tc.fail != diags.HasError() || tc.warn != (len(diags.Warnings()) != 0) {
				t.Fatalf("unexpected lifetime diagnostics: %v", diags)
			}
		})
	}
}

func TestInviteV10ImportLimits(t *testing.T) {
	c := inviteTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /invites/purchase":
			fmt.Fprint(w, `{"code":"purchase","channel":{"id":"111"},"target_type":3}`)
		case "GET /invites/upload":
			fmt.Fprint(w, `{"code":"upload","channel":{"id":"111"},"max_age":123,"max_uses":0,"temporary":false,"created_at":"2026-09-18T10:00:00Z"}`)
		case "GET /invites/upload/target-users":
			http.Error(w, `{"code":40115}`, http.StatusBadRequest)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	})
	r := &inviteResource{client: c}
	var diags diag.Diagnostics
	m := inviteResourceModel{Code: types.StringValue("purchase"), RoleIDs: types.SetNull(types.StringType), TargetUserIDs: types.SetNull(types.StringType)}
	if err := r.readInto(t.Context(), &m, &diags); err == nil || !strings.Contains(err.Error(), "target type 3") {
		t.Fatalf("unsupported invite import returned %v", err)
	}
	m.Code = types.StringValue("upload")
	if err := r.readInto(t.Context(), &m, &diags); err != nil || len(diags.Warnings()) != 1 || !m.TargetUserIDs.IsNull() {
		t.Fatalf("unprocessed invite targets were not reported on import: %v, %v", err, diags)
	}
}

func createTestInvite(t *testing.T, ctx context.Context, c *client.Client, m inviteResourceModel) resource.CreateResponse {
	t.Helper()
	r := &inviteResource{client: c}
	var schema resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schema)
	plan := tfsdk.Plan{Schema: schema.Schema}
	if d := plan.Set(ctx, &m); d.HasError() {
		t.Fatal(d)
	}
	resp := resource.CreateResponse{State: tfsdk.State{Schema: schema.Schema}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &resp)
	return resp
}

func TestInviteV10LargeCreation(t *testing.T) {
	ids := make([]string, 1001)
	for i := range ids {
		ids[i] = strconv.Itoa(10000 + i)
	}
	for _, outcome := range []string{"success", "denied", "cancelled"} {
		t.Run(outcome, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var mu sync.Mutex
			var requests []string
			added := false
			c := inviteTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				key := r.Method + " " + r.URL.Path
				requests = append(requests, key)
				switch key {
				case "POST /channels/123/invites":
					var body struct {
						Unique              bool     `json:"unique"`
						TargetType          int      `json:"target_type"`
						TargetApplicationID string   `json:"target_application_id"`
						Users               []string `json:"target_user_ids"`
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Header.Get("Content-Type") != "application/json" ||
						!body.Unique || body.TargetType != 2 || body.TargetApplicationID != "1234" || !slices.Equal(body.Users, ids[:1000]) {
						t.Errorf("unexpected create request (%d IDs): %v", len(body.Users), err)
					}
					fmt.Fprint(w, `{"code":"large","max_age":86400,"max_uses":0,"temporary":false}`)
				case "GET /invites/large":
					fmt.Fprint(w, `{"code":"large","channel":{"id":"123"},"target_type":2,"target_application":{"id":"1234"}}`)
				case "GET /invites/large/target-users":
					users := ids[:1000]
					if added {
						users = ids
					}
					fmt.Fprint(w, "user_id\n"+strings.Join(users, "\n"))
				case "POST /invites/large/target-users/bulk-add":
					raw, err := io.ReadAll(r.Body)
					if err != nil || string(raw) != `{"user_ids":["11000"]}` {
						t.Errorf("unexpected bulk-add body %q, %v", raw, err)
					}
					switch outcome {
					case "cancelled":
						cancel()
						http.Error(w, "cancelled", http.StatusBadRequest)
					case "denied":
						http.Error(w, `{"code":50013}`, http.StatusForbidden)
					default:
						added = true
						w.WriteHeader(http.StatusNoContent)
					}
				default:
					t.Errorf("unexpected request %s", key)
					http.NotFound(w, r)
				}
			})
			m := inviteResourceModel{
				ChannelID: types.StringValue("123"), TargetType: types.Int64Value(2), TargetApplicationID: types.StringValue("1234"),
				RoleIDs: types.SetNull(types.StringType), TargetUserIDs: inviteTestSet(t, ids...), Temporary: types.BoolValue(false),
			}
			resp := createTestInvite(t, ctx, c, m)
			success := outcome == "success"
			if success == resp.Diagnostics.HasError() {
				t.Fatalf("unexpected create diagnostics: %v", resp.Diagnostics)
			}
			mu.Lock()
			defer mu.Unlock()
			want := []string{"POST /channels/123/invites", "GET /invites/large", "GET /invites/large/target-users", "POST /invites/large/target-users/bulk-add"}
			wantIDs := ids[:1000]
			if success {
				want = append(want, "GET /invites/large/target-users")
				wantIDs = ids
			}
			if !slices.Equal(requests, want) {
				t.Fatalf("got %v, want %v", requests, want)
			}
			var got inviteResourceModel
			if d := resp.State.Get(t.Context(), &got); d.HasError() || got.Code.ValueString() != "large" || !got.TargetUserIDs.Equal(inviteTestSet(t, wantIDs...)) {
				t.Fatalf("create state: code=%v, target count=%d, %v", got.Code, len(got.TargetUserIDs.Elements()), d)
			}
		})
	}
}

func TestInviteV10CreateFailures(t *testing.T) {
	for _, tc := range []struct {
		name, summary string
		unique        types.Bool
		targets       types.Set
		age           types.Int64
		retain        bool
	}{
		{"reused", "Unable to read invite after create", types.BoolValue(false), types.SetNull(types.StringType), types.Int64Null(), false},
		{"unique", "Unable to read invite after create", types.BoolValue(true), types.SetNull(types.StringType), types.Int64Null(), true},
		{"clamped", "Unexpected Discord invite lifetime", types.BoolValue(true), types.SetNull(types.StringType), types.Int64Value(604800), true},
		{"unrestricted", "Unexpected Discord invite targets", types.BoolNull(), inviteTestSet(t, "111"), types.Int64Null(), true},
		{"empty", "Empty invite target list", types.BoolNull(), inviteTestSet(t), types.Int64Null(), false},
		{"unknown", "Unknown invite targets", types.BoolNull(), types.SetUnknown(types.StringType), types.Int64Null(), false},
		{"oversize", "Invalid Discord invite lifetime", types.BoolNull(), types.SetNull(types.StringType), types.Int64Value(604801), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := inviteTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.name == "empty" || tc.name == "unknown" || tc.name == "oversize" {
					t.Errorf("invalid input reached the API")
				}
				switch r.Method + " " + r.URL.Path {
				case "POST /channels/123/invites":
					fmt.Fprint(w, `{"code":"existing","max_age":86400}`)
				case "GET /invites/existing":
					if tc.name == "unrestricted" {
						fmt.Fprint(w, `{"code":"existing","channel":{"id":"123"}}`)
						return
					}
					http.Error(w, `{"code":50013}`, http.StatusForbidden)
				case "GET /invites/existing/target-users":
					http.Error(w, `{"code":10129}`, http.StatusNotFound)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			})
			m := inviteResourceModel{
				ChannelID: types.StringValue("123"), Unique: tc.unique, RoleIDs: types.SetNull(types.StringType),
				TargetUserIDs: tc.targets, MaxAge: tc.age,
			}
			resp := createTestInvite(t, t.Context(), c, m)
			if !resp.Diagnostics.HasError() || resp.Diagnostics[0].Summary() != tc.summary || resp.State.Raw.IsNull() == tc.retain {
				t.Fatalf("state retained = %v, diagnostics = %v", !resp.State.Raw.IsNull(), resp.Diagnostics)
			}
		})
	}
}

func TestInviteV10KeepsUnplannedUsers(t *testing.T) {
	c := inviteTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/invites/limited/target-users" {
			t.Errorf("unexpected write %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "user_id\n111\n222\n")
	})
	for _, before := range []types.Set{types.SetNull(types.StringType), inviteTestSet(t, "111")} {
		if err := updateInviteTargets(t.Context(), c, "limited", before, inviteTestSet(t, "333")); err == nil || !strings.Contains(err.Error(), "outside the plan") {
			t.Fatalf("unplanned user was not protected: %v", err)
		}
	}
}

func TestInviteV10UnconfirmedAddition(t *testing.T) {
	c := inviteTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /invites/club/target-users":
			fmt.Fprint(w, "user_id\n111\n")
		case "POST /invites/club/target-users/bulk-add":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request before confirming the addition: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	})
	err := updateInviteTargets(t.Context(), c, "club", inviteTestSet(t, "111"), inviteTestSet(t, "222"))
	if err == nil || !strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("missing addition went undetected: %v", err)
	}
}

func TestInviteV10BulkBoundaries(t *testing.T) {
	previous, next := make([]string, 1001), make([]string, 1001)
	for i := range previous {
		previous[i], next[i] = strconv.Itoa(10000+i), strconv.Itoa(20000+i)
	}
	expected := []struct {
		action string
		users  []string
	}{
		{"bulk-add", next[:1000]}, {"bulk-add", next[1000:]},
		{"bulk-delete", previous[:1000]}, {"bulk-delete", previous[1000:]},
	}
	var mu sync.Mutex
	writes := 0
	c := inviteTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "GET" && r.URL.Path == "/invites/bulk/target-users" {
			users := previous
			if writes == 2 {
				users = slices.Concat(previous, next)
			} else if writes == len(expected) {
				users = next
			}
			fmt.Fprint(w, "user_id\n999\n"+strings.Join(users, "\n"))
			return
		}
		if writes >= len(expected) || r.Method != "POST" || r.URL.Path != "/invites/bulk/target-users/"+expected[writes].action {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		var payload struct {
			IDs []string `json:"user_ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !slices.Equal(payload.IDs, expected[writes].users) {
			t.Errorf("invalid batch %d (%d users): %v", writes, len(payload.IDs), err)
		}
		writes++
		w.WriteHeader(http.StatusNoContent)
	})
	before := inviteTestSet(t, append(previous, "999")...)
	after := inviteTestSet(t, append(next, "999")...)
	if err := updateInviteTargets(t.Context(), c, "bulk", before, after); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if writes != len(expected) {
		t.Fatalf("received %d batches, want %d", writes, len(expected))
	}
}

func TestInviteV10DistinguishesMissingTargetsFromRevocation(t *testing.T) {
	ctx := t.Context()
	c := inviteTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/invites/revoked":
			http.Error(w, `{"code":10006}`, http.StatusNotFound)
		case "/invites/vanished/target-users":
			http.Error(w, `{"code":10006}`, http.StatusBadRequest)
		case "/invites/live/target-users":
			http.NotFound(w, r)
		case "/invites/empty/target-users":
			http.Error(w, `{"code":10129}`, http.StatusNotFound)
		case "/invites/empty400/target-users":
			http.Error(w, `{"code":10129}`, http.StatusBadRequest)
		default:
			fmt.Fprintf(w, `{"code":%q,"channel":{"id":"123"},"max_age":123,"max_uses":0,"temporary":false}`, strings.TrimPrefix(r.URL.Path, "/invites/"))
		}
	})
	r := &inviteResource{client: c}
	var schema resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schema)
	for _, code := range []string{"live", "revoked", "vanished", "empty", "empty400"} {
		state := tfsdk.State{Schema: schema.Schema}
		model := inviteResourceModel{Code: types.StringValue(code), ChannelID: types.StringValue("123"), RoleIDs: types.SetNull(types.StringType), TargetUserIDs: inviteTestSet(t, "111")}
		if d := state.Set(ctx, &model); d.HasError() {
			t.Fatal(d)
		}
		resp := resource.ReadResponse{State: state}
		r.Read(ctx, resource.ReadRequest{State: state}, &resp)
		removed := code == "revoked" || code == "vanished"
		if (code == "live") != resp.Diagnostics.HasError() || removed != resp.State.Raw.IsNull() {
			t.Fatalf("read %q: removed=%v, diagnostics=%v", code, resp.State.Raw.IsNull(), resp.Diagnostics)
		}
		if strings.HasPrefix(code, "empty") {
			var got inviteResourceModel
			if d := resp.State.Get(ctx, &got); d.HasError() || !got.TargetUserIDs.Equal(inviteTestSet(t)) {
				t.Fatalf("expected existing invite with no target users, got %v, %v", got.TargetUserIDs, d)
			}
		}
	}
}

func TestInviteV10ImportGuildMetadata(t *testing.T) {
	c := inviteTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /invites/club":
			fmt.Fprint(w, `{"code":"club","channel":{"id":"111"},"guild":{"id":"222"},"max_age":123,"target_type":2,"target_application":{"id":"333"}}`)
		case "GET /channels/111/invites", "GET /invites/club/target-users":
			http.Error(w, `{"code":50013,"message":"Missing Permissions"}`, http.StatusForbidden)
		case "GET /guilds/222/invites":
			fmt.Fprint(w, `[{"code":"other","max_age":999},{"code":"club","uses":0,"max_uses":0,"temporary":true}]`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	})
	r := &inviteResource{client: c}
	m := inviteResourceModel{Code: types.StringValue("club"), RoleIDs: types.SetNull(types.StringType), TargetUserIDs: types.SetNull(types.StringType)}
	var diags diag.Diagnostics
	if err := r.readInto(t.Context(), &m, &diags); err != nil || diags.HasError() || len(diags.Warnings()) != 1 {
		t.Fatalf("import target warning: %v, %v", err, diags)
	}
	if m.MaxAge.ValueInt64() != 123 || m.MaxUses.IsNull() || m.MaxUses.ValueInt64() != 0 || !m.Temporary.ValueBool() ||
		m.TargetType.ValueInt64() != 2 || m.TargetApplicationID.ValueString() != "333" || !m.TargetUserIDs.IsNull() {
		t.Fatalf("unexpected imported invite: %+v", m)
	}
}

func TestInviteV10JSONTargetBoundary(t *testing.T) {
	for _, size := range []int{1, 1000} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			ctx := t.Context()
			ids := make([]string, size)
			for i := range ids {
				ids[i] = strconv.Itoa(10000 + i)
			}
			c := inviteTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST /channels/123/invites":
					var body struct {
						IDs []string `json:"target_user_ids"`
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.IDs == nil || len(body.IDs) != size || r.Header.Get("Content-Type") != "application/json" {
						t.Errorf("expected a JSON array with %d user IDs, got %v (%v)", size, body.IDs, err)
					}
					fmt.Fprint(w, `{"code":"json"}`)
				case "GET /invites/json":
					fmt.Fprint(w, `{"code":"json","channel":{"id":"123"}}`)
				case "GET /invites/json/target-users":
					fmt.Fprint(w, "user_id\n"+strings.Join(ids, "\n"))
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			})
			m := inviteResourceModel{
				ChannelID: types.StringValue("123"), RoleIDs: types.SetNull(types.StringType),
				TargetUserIDs: inviteTestSet(t, ids...), Temporary: types.BoolValue(false),
				MaxAge: types.Int64Unknown(), MaxUses: types.Int64Unknown(), CreatedAt: types.StringUnknown(),
			}
			resp := createTestInvite(t, ctx, c, m)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			var got inviteResourceModel
			if d := resp.State.Get(ctx, &got); d.HasError() || got.MaxAge.ValueInt64() != 86400 || got.MaxUses.IsUnknown() || !got.CreatedAt.IsNull() || !got.TargetUserIDs.Equal(m.TargetUserIDs) {
				t.Fatalf("unexpected state after JSON invite creation, %v", d)
			}
		})
	}
}

func TestInviteV10ResumesPartialUpdate(t *testing.T) {
	steps := []struct {
		method, path, body, response string
		status                       int
	}{
		{"GET", "", "", "user_id\n111", 200},
		{"POST", "/bulk-add", `{"user_ids":["222"]}`, "", 204},
		{"GET", "", "", "user_id\n111\n222", 200},
		{"POST", "/bulk-delete", `{"user_ids":["111"]}`, `{"code":50013}`, 403},
		// A retry observes the first successful addition and only removes 111.
		{"GET", "", "", "user_id\n111\n222", 200},
		{"POST", "/bulk-delete", `{"user_ids":["111"]}`, "", 204},
		{"GET", "", "", "user_id\n222", 200},
	}
	var mu sync.Mutex
	c := inviteTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if len(steps) == 0 {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		want := steps[0]
		steps = steps[1:]
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != want.method || r.URL.Path != "/invites/club/target-users"+want.path || string(body) != want.body {
			t.Errorf("got %s %s %s, expected %+v (%v)", r.Method, r.URL, body, want, err)
		}
		w.WriteHeader(want.status)
		fmt.Fprint(w, want.response)
	})
	before, after := inviteTestSet(t, "111"), inviteTestSet(t, "222")
	if err := updateInviteTargets(t.Context(), c, "club", before, after); err == nil || !strings.Contains(err.Error(), "50013") {
		t.Fatalf("partial update error = %v", err)
	}
	if err := updateInviteTargets(t.Context(), c, "club", before, after); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(steps) != 0 {
		t.Fatalf("missing %d requests", len(steps))
	}
}

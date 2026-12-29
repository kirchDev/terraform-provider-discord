package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestGuildAuditTargetFilter(t *testing.T) {
	const target = "18446744073709551615"
	const cfg = `{"server_id":"3","target_id":"18446744073709551615","user_id":"5","action_type":11,"before":"88","limit":2}`
	const route = "/guilds/3/audit-logs?action_type=11&before=88&limit=2&target_id=" + target + "&user_id=5"
	const entry = `{"id":"87","user_id":"5","action_type":11,"target_id":"18446744073709551615"}`
	const match = `{"id":"86","user_id":"5","action_type":11,"target_id":"18446744073709551615"}`
	for _, tc := range []struct {
		entries, err string
		count        int
	}{
		{`[]`, "", 0},
		{"[" + entry + "," + match + "]", "", 2},
		{"[" + entry + `,{"id":"86","target_id":"5"}]`, "did not confirm", 0},
		{"[" + entry + `,{"id":"86","target_id":null}]`, "did not confirm", 0},
		{"[" + entry + `,{"id":"86"}]`, "did not confirm", 0},
		{`[{"id":"87","target_id":""}]`, "did not confirm", 0},
		{`[null]`, "did not confirm", 0},
		{`null`, "missing guild audit entries", 0},
	} {
		body := `{"audit_log_entries":` + tc.entries + `,"users":[{"id":"5"}]}`
		data := readDataSource(t, NewGuildAuditLogDataSource(), cfg, lookupResponse(t, route, body), tc.err)
		if tc.err != "" {
			continue
		}
		if !data["target_id"].Equal(types.StringValue(target)) || len(data["entries"].(types.List).Elements()) != tc.count {
			t.Fatal("wrong audit window")
		}
		for i := 0; i < tc.count; i++ {
			row := lookupRow(t, data, "entries", i)
			if !row["id"].Equal(types.StringValue(fmt.Sprint(87-i))) || !row["user_id"].Equal(types.StringValue("5")) || !row["target_id"].Equal(data["target_id"]) {
				t.Fatal("changed entry order, actor or target")
			}
		}
	}
	noFilter := readDataSource(t, NewGuildAuditLogDataSource(), `{"server_id":"3","target_id":null}`, lookupResponse(t, "/guilds/3/audit-logs", `{"audit_log_entries":[{"id":"1","target_id":null},{"id":"2","target_id":"9"}]}`), "")
	if !noFilter["target_id"].IsNull() || !lookupRow(t, noFilter, "entries", 0)["target_id"].IsNull() || !lookupRow(t, noFilter, "entries", 1)["target_id"].Equal(types.StringValue("9")) {
		t.Fatal("unfiltered entries changed")
	}
	readDataSource(t, NewGuildAuditLogDataSource(), cfg, func(w http.ResponseWriter, _ *http.Request) { http.Error(w, `{"code":50013}`, http.StatusForbidden) }, "50013")
}

func TestGuildAuditTargetValidation(t *testing.T) {
	server, err := testAccProtoV6ProviderFactories()["discord"]()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "0", "01", "-2", "@me", "../../bad", "18446744073709551616"} {
		resp, err := server.ValidateDataResourceConfig(t.Context(), &tfprotov6.ValidateDataResourceConfigRequest{
			TypeName: "discord_guild_audit_log",
			Config:   &tfprotov6.DynamicValue{JSON: []byte(fmt.Sprintf(`{"server_id":"3","target_id":%q}`, id))},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(resp.Diagnostics, func(d *tfprotov6.Diagnostic) bool {
			return d.Severity == tfprotov6.DiagnosticSeverityError && d.Summary == "Invalid Discord ID"
		}) {
			t.Errorf("accepted target_id %q", id)
		}
	}
	ds := NewGuildAuditLogDataSource().(*lookupDataSource)
	if err := ds.read(t.Context(), nil, lookupFields{"target_id": types.StringUnknown()}); err == nil || !strings.Contains(err.Error(), "must be a known") {
		t.Fatalf("unknown target was silently omitted: %v", err)
	}
}

func TestInviteTargetIDs(t *testing.T) {
	for _, tc := range []struct {
		extra            string
		channel, message types.String
	}{
		{"", types.StringNull(), types.StringNull()},
		{`,"target_message_id":null,"target_channel_id":null`, types.StringNull(), types.StringNull()},
		{`,"target_message_id":"9007199254740993"`, types.StringNull(), types.StringValue("9007199254740993")},
		{`,"target_channel_id":"18446744073709551615"`, types.StringValue("18446744073709551615"), types.StringNull()},
		{`,"target_channel_id":"8","target_message_id":"9"`, types.StringValue("8"), types.StringValue("9")},
	} {
		reply := `{"code":"abc","type":0,"guild_id":"3","channel":{"id":"7"}` + tc.extra + "}"
		single := readDataSource(t, NewInviteDataSource(), `{"code":"abc","with_counts":false}`, lookupResponse(t, "/invites/abc?with_counts=false", reply), "")
		guild := readDataSource(t, NewGuildInvitesDataSource(), `{"server_id":"3"}`, lookupResponse(t, "/guilds/3/invites", "["+reply+"]"), "")
		channel := readDataSource(t, NewChannelInvitesDataSource(), `{"channel_id":"7"}`, lookupResponse(t, "/channels/7/invites", "["+reply+"]"), "")
		for _, row := range []lookupFields{single, lookupRow(t, guild, "invites", 0), lookupRow(t, channel, "invites", 0)} {
			if !row["channel_id"].Equal(types.StringValue("7")) || !row["target_channel_id"].Equal(tc.channel) || !row["target_message_id"].Equal(tc.message) {
				t.Errorf("incorrect target projection for %s", reply)
			}
		}
	}
	var rs fwresource.SchemaResponse
	NewInviteResource().Schema(t.Context(), fwresource.SchemaRequest{}, &rs)
	for _, name := range []string{"target_channel_id", "target_message_id"} {
		if _, ok := rs.Schema.Attributes[name]; ok {
			t.Errorf("invite creation does not support %s", name)
		}
	}
}

// A metadata lookup may use a different endpoint and omit the original
// fields. Keep the resolved invite and each inventory's reported IDs separate.
func TestAccInviteAndAuditTargetIDs(t *testing.T) {
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.RequestURI() {
		case "GET /invites/abc?with_counts=true":
			fmt.Fprint(w, `{"code":"abc","type":0,"guild_id":"3","channel":{"id":"7"},"target_channel_id":"8","target_message_id":"9"}`)
		case "GET /channels/7/invites":
			fmt.Fprint(w, `[{"code":"abc","type":0,"uses":1,"target_channel_id":"10","target_message_id":"11"}]`)
		case "GET /guilds/3/invites":
			fmt.Fprint(w, `[{"code":"abc","type":0,"target_channel_id":"12","target_message_id":"13"}]`)
		case "GET /guilds/3/audit-logs?target_id=8&user_id=5", "GET /guilds/3/audit-logs?target_id=9&user_id=5":
			fmt.Fprint(w, `{"audit_log_entries":[{"id":"1","user_id":"5","target_id":"8","action_type":11}]}`)
		default:
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	const config = `
data "discord_invite" "one" {
  code = "abc"
  with_metadata = true
}
data "discord_channel_invites" "all" { channel_id = "7" }
data "discord_guild_invites" "all" { server_id = "3" }
data "discord_guild_audit_log" "entries" {
  server_id = "3"
  user_id = "5"
  target_id = data.discord_invite.one.target_channel_id
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.discord_invite.one", "target_channel_id", "8"),
				resource.TestCheckResourceAttr("data.discord_invite.one", "target_message_id", "9"),
				resource.TestCheckResourceAttr("data.discord_invite.one", "uses", "1"),
				resource.TestCheckResourceAttr("data.discord_channel_invites.all", "invites.0.target_channel_id", "10"),
				resource.TestCheckResourceAttr("data.discord_channel_invites.all", "invites.0.target_message_id", "11"),
				resource.TestCheckResourceAttr("data.discord_guild_invites.all", "invites.0.target_channel_id", "12"),
				resource.TestCheckResourceAttr("data.discord_guild_invites.all", "invites.0.target_message_id", "13"),
				resource.TestCheckResourceAttr("data.discord_guild_audit_log.entries", "entries.0.target_id", "8"),
			)},
			{Config: config, PlanOnly: true},
			{Config: strings.Replace(config, "one.target_channel_id", "one.target_message_id", 1), PlanOnly: true, ExpectError: regexp.MustCompile("did not confirm")},
		},
	})
}

func TestInviteTargetIDsDoNotAffectManagedInvites(t *testing.T) {
	const wire = `{"code":"abc","type":0,"guild_id":"3","channel":{"id":"7"},"max_age":86400,"max_uses":0,"temporary":false,"target_channel_id":42,"target_message_id":{"changed":true}}`
	c := inviteTestClient(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "POST /channels/7/invites", "GET /invites/abc":
			fmt.Fprint(w, wire)
		default:
			t.Errorf("unexpected request %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	ctx := t.Context()
	m := inviteResourceModel{
		ChannelID: types.StringValue("7"), Unique: types.BoolValue(true),
		RoleIDs: types.SetNull(types.StringType), TargetUserIDs: types.SetNull(types.StringType),
		Temporary: types.BoolValue(false),
	}
	created := createTestInvite(t, ctx, c, m)
	read := fwresource.ReadResponse{State: created.State}
	r := &inviteResource{client: c}
	r.Read(ctx, fwresource.ReadRequest{State: created.State}, &read)
	if created.Diagnostics.HasError() || read.Diagnostics.HasError() || read.State.Get(ctx, &m).HasError() || m.Code.ValueString() != "abc" || m.ChannelID.ValueString() != "7" {
		t.Fatalf("preview field affected invite lifecycle: %v / %v", created.Diagnostics, read.Diagnostics)
	}
}

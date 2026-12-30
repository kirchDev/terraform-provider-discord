package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestGatewayDiscovery(t *testing.T) {
	bot := readDataSource(t, NewGatewayDataSource(), `{}`, lookupResponse(t, "/gateway/bot", `{"url":"wss://gateway.example/","shards":8,"session_start_limit":{"total":1000,"remaining":0,"max_concurrency":4,"reset_after":2500}}`), "")
	if !bot["shards"].Equal(types.Int64Value(8)) || !bot["session_start_remaining"].Equal(types.Int64Value(0)) || !bot["reset_after_ms"].Equal(types.Int64Value(2500)) {
		t.Fatal(bot)
	}
	public := readDataSource(t, NewGatewayDataSource(), `{"public":true}`, lookupResponse(t, "/gateway", `{"url":"wss://gateway.example/"}`), "")
	if !public["shards"].IsNull() || !public["session_start_total"].IsNull() {
		t.Fatal(public)
	}
	readDataSource(t, NewGatewayDataSource(), `{}`, lookupResponse(t, "/gateway/bot", `{"url":"wss://gateway.example/"}`), "incomplete Gateway")
}

func TestGuildAdminReadOnly(t *testing.T) {
	result := readDataSource(t, NewGuildPruneCountDataSource(), `{"server_id":"3","days":30,"include_roles":["6","4"]}`, lookupResponse(t, "/guilds/3/prune?days=30&include_roles=4%2C6", `{"pruned":0}`), "")
	if !result["pruned"].Equal(types.Int64Value(0)) {
		t.Fatal(result)
	}
	readDataSource(t, NewGuildPruneCountDataSource(), `{"server_id":"3"}`, lookupResponse(t, "/guilds/3/prune", `{"pruned":null}`), "missing guild prune count")
	readDataSource(t, NewGuildPruneCountDataSource(), `{"server_id":"3","include_roles":["bad"]}`, lookupResponse(t, "/never", ""), "invalid role")
	widget := readDataSource(t, NewGuildWidgetDataSource(), `{"server_id":"3"}`, lookupResponse(t, "/guilds/3/widget", `{"enabled":true,"channel_id":"8"}`), "")
	urls := widget["image_urls"].(types.Map).Elements()
	if len(urls) != 5 || !strings.HasSuffix(urls["banner4"].(types.String).ValueString(), "/guilds/3/widget.png?style=banner4") || !strings.HasSuffix(widget["widget_url"].(types.String).ValueString(), "/guilds/3/widget.json") {
		t.Fatal(widget)
	}
}

func TestGuildAuditLogFilters(t *testing.T) {
	const reply = `{"audit_log_entries":[{"user_id":"5","target_id":"3","id":"90","action_type":1,"reason":"controlled reason","changes":[{"key":"description","old_value":"secret fixture","new_value":"secret fixture"}]}],"webhooks":[{"id":"7","token":"secret fixture"}],"users":[{"id":"5","username":"secret fixture"}]}`
	for _, reasons := range []bool{false, true} {
		cfg := fmt.Sprintf(`{"server_id":"3","after":"0","action_type":1,"limit":1,"user_id":"5","include_reasons":%t}`, reasons)
		v := readDataSource(t, NewGuildAuditLogDataSource(), cfg, lookupResponse(t, "/guilds/3/audit-logs?action_type=1&after=0&limit=1&user_id=5", reply), "")
		entry := lookupRow(t, v, "entries", 0)
		if !entry["change_keys"].Equal(stringSetValue([]string{"description"})) || !v["webhook_ids"].Equal(stringSetValue([]string{"7"})) || strings.Contains(fmt.Sprint(v), "secret fixture") {
			t.Fatal("unexpected audit log projection")
		}
		if entry["reason"].IsNull() == reasons || reasons && !entry["reason"].Equal(types.StringValue("controlled reason")) {
			t.Fatal("incorrect audit reason handling")
		}
	}
	readDataSource(t, NewGuildAuditLogDataSource(), `{"server_id":"3","before":"3","after":"1"}`, lookupResponse(t, "/never", ""), "choose either before or after")
}

func TestGuildGuideAndJoinRequests(t *testing.T) {
	const guide = `{"guild_id":"3","enabled":true,"welcome_message":{"message":"Hello","author_ids":["11","12"]},"new_member_actions":[{"channel_id":"4","action_type":0,"title":"Read","description":"Rules","emoji":{"id":null,"name":"📖","animated":false}}],"resource_channels":[{"channel_id":"5","title":"Help","description":"Support","icon":"icon"}]}`
	v := readDataSource(t, NewGuildHomeSettingsDataSource(), `{"server_id":"3"}`, lookupResponse(t, "/guilds/3/new-member-welcome", guide), "")
	row := lookupRow(t, v, "new_member_actions", 0)
	if !v["welcome_author_ids"].Equal(stringSetValue([]string{"11", "12"})) || !row["action_type"].Equal(types.Int64Value(0)) || !row["emoji_animated"].Equal(types.BoolValue(false)) || !lookupRow(t, v, "resource_channels", 0)["icon"].Equal(types.StringValue("icon")) {
		t.Fatal(v)
	}
	const requests = `{"total":7,"guild_join_requests":[{"id":"7","guild_id":"3","user_id":"9","application_status":"REJECTED","reviewed_at":"2026-02-01T10:00:00Z","created_at":"2026-02-01T09:00:00Z","rejection_reason":"sensitive fixture","actioned_by_user":{"id":"11","username":"sensitive fixture"},"form_responses":[{"response":"sensitive fixture"}]}]}`
	v = readDataSource(t, NewGuildJoinRequestsDataSource(), `{"server_id":"3","status":"REJECTED","before":"12","limit":5}`, lookupResponse(t, "/guilds/3/requests?before=12&limit=5&status=REJECTED", requests), "")
	if !v["total"].Equal(types.Int64Value(7)) || !lookupRow(t, v, "requests", 0)["reviewer_id"].Equal(types.StringValue("11")) || strings.Contains(fmt.Sprint(v), "sensitive fixture") {
		t.Fatal("unexpected join request metadata")
	}
	readDataSource(t, NewGuildJoinRequestsDataSource(), `{"server_id":"3","status":"bad"}`, lookupResponse(t, "/never", ""), "invalid application status")
	readDataSource(t, NewGuildJoinRequestsDataSource(), `{"server_id":"4"}`, lookupResponse(t, "/guilds/4/requests", requests), "unexpected join request identity")
}

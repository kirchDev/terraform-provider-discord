package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestModerationDeadlines(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	later := "2026-01-01T10:30:00Z"
	prior := types.StringValue("2026-01-01T11:30:00+01:00")
	for _, current := range []*string{nil, &later} {
		body := map[string]any{}
		expired := types.StringValue("2025-01-01T00:00:00Z")
		if err := addDeadline(body, "field", expired, current, incidentLimit, now); err != nil || len(body) != 0 {
			t.Fatal("elapsed deadline wrote to Discord")
		}
		got, active, err := refreshDeadline(expired, current, now)
		if err != nil || !got.Equal(expired) || active.ValueBool() != (current != nil) {
			t.Fatalf("elapsed deadline drifted %v %v %v", got, active, err)
		}
	}
	body := map[string]any{}
	if err := addDeadline(body, "field", prior, &later, timeoutLimit, now); err != nil || len(body) != 0 {
		t.Fatal("timezone reformat caused a write")
	}
	got, active, err := refreshDeadline(prior, &later, now)
	if err != nil || !got.Equal(prior) || !active.ValueBool() {
		t.Fatal(got, active, err)
	}
	got, active, err = refreshDeadline(prior, nil, now)
	if err != nil || !got.Equal(types.StringValue("")) || active.ValueBool() {
		t.Fatal("missed early clearance")
	}
	invalid := "invalid"
	if _, _, err := refreshDeadline(prior, &invalid, now); err == nil {
		t.Error("accepted invalid Discord timestamp")
	}
	assertResourceValidation(t, "guild_incident_actions", `{"server_id":"3"}`, "Missing incident action")
	assertResourceValidation(t, "guild_incident_actions", `{"server_id":"3","dms_disabled_until":"not a date"}`, "Invalid expiry time")
	assertResourceValidation(t, "guild_incident_actions", fmt.Sprintf(`{"server_id":"3","invites_disabled_until":%q}`, time.Now().Add(25*time.Hour).Format(time.RFC3339)), "Expiry exceeds")
	assertResourceValidation(t, "member_timeout", fmt.Sprintf(`{"server_id":"3","user_id":"4","communication_disabled_until":%q}`, time.Now().Add(29*24*time.Hour).Format(time.RFC3339)), "Expiry exceeds")
	assertResourceValidation(t, "member_timeout", `{"server_id":"3","user_id":"4","communication_disabled_until":"","reason":"`+strings.Repeat("x", 513)+`"}`, "Invalid string length")
	assertReadStatus(t, NewGuildIncidentActionsResource, `{"server_id":"3","dms_disabled_until":""}`, "/guilds/3")
	assertReadStatus(t, NewMemberTimeoutResource, `{"server_id":"3","user_id":"4","communication_disabled_until":""}`, "/guilds/3/members/4")
}

func TestAccGuildIncidentActions(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	invites := now.Add(time.Hour).Format(time.RFC3339)
	dms := now.Add(2 * time.Hour).Format(time.RFC3339)
	live := map[string]any{"invites_disabled_until": nil, "dms_disabled_until": dms}
	writes := 0
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /guilds/3":
			writeJSON(w, 200, map[string]any{"id": "3", "incidents_data": live})
		case "PUT /guilds/3/incident-actions":
			body := decodeObject(q)
			writes++
			value, ok := body["invites_disabled_until"]
			if len(body) != 1 || !ok || writes == 1 && value != invites || writes == 2 && value != nil || writes > 2 {
				t.Errorf("unexpected incident change %v", body)
			}
			live["invites_disabled_until"] = value
			writeJSON(w, 200, live)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	config := func(expiry string) string {
		return fmt.Sprintf(`resource "discord_guild_incident_actions" "incident" {
 server_id = "3"
 invites_disabled_until = %q
}`, expiry)
	}
	const rn = "discord_guild_incident_actions.incident"
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: config(invites), Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "invites_disabled", "true"), resource.TestCheckResourceAttr(rn, "current_dms_disabled_until", dms), resource.TestCheckNoResourceAttr(rn, "dms_disabled_until"))},
		{Config: config(invites), PlanOnly: true},
		{Config: config(invites), ResourceName: rn, ImportState: true, ImportStateId: "3", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "server_id", ImportStateVerifyIgnore: []string{"dms_disabled_until"}},
		{Config: config(""), Check: resource.TestCheckResourceAttr(rn, "invites_disabled", "false")},
		{Config: config(""), PlanOnly: true},
	}})
	if writes != 2 || live["dms_disabled_until"] != dms {
		t.Fatal("modified an unmanaged incident action")
	}
}

func TestAccMemberTimeout(t *testing.T) {
	start := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	when := start.In(time.FixedZone("one", 3600)).Format(time.RFC3339)
	member := map[string]any{"user": map[string]string{"id": "4"}, "communication_disabled_until": nil}
	patches := 0
	mockProviderAPI(t, func(w http.ResponseWriter, q *http.Request) {
		switch q.Method + " " + q.URL.Path {
		case "GET /guilds/3/members/4":
			writeJSON(w, 200, member)
		case "PATCH /guilds/3/members/4":
			body := decodeObject(q)
			value, present := body["communication_disabled_until"]
			patches++
			if !present || len(body) != 1 || patches == 1 && value != start.Format(time.RFC3339) || patches == 2 && value != nil || patches > 2 {
				t.Errorf("unexpected member patch %v", body)
			}
			reason := q.Header.Get("X-Audit-Log-Reason")
			if patches == 1 && reason != "review%20%2B%20%C3%A4" || patches == 2 && reason != "" {
				t.Errorf("wrong audit reason %s", reason)
			}
			member["communication_disabled_until"] = value
			writeJSON(w, 200, member)
		default:
			t.Errorf("unexpected %s %s", q.Method, q.URL)
			w.WriteHeader(400)
		}
	})
	config := func(expiry, reason string) string {
		return fmt.Sprintf(`resource "discord_member_timeout" "pause" {
 server_id = "3"
 user_id = "4"
 communication_disabled_until = %q
 reason = %q
}`, expiry, reason)
	}
	const rn = "discord_member_timeout.pause"
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: config(when, "review + ä"), Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "active", "true"), resource.TestCheckResourceAttr(rn, "communication_disabled_until", when))},
		{Config: config(when, "review + ä"), PlanOnly: true},
		{Config: config(when, "review + ä"), ResourceName: rn, ImportState: true, ImportStateId: "3/4", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "user_id", ImportStateVerifyIgnore: []string{"reason", "communication_disabled_until"}},
		{Config: config(when, "new reason")},
		{Config: config("", ""), Check: resource.TestCheckResourceAttr(rn, "active", "false")},
		{Config: config("2000-01-01T00:00:00Z", "")},
		{Config: config("2000-01-01T00:00:00Z", ""), PlanOnly: true},
	}})
	if patches != 2 {
		t.Fatalf("unexpected timeout writes %d", patches)
	}
}

package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestApplicationSKUsAndActivities(t *testing.T) {
	const sku = `{"id":"70","application_id":"30","type":5,"name":"Guild","flags":132}`
	data := readDataSource(t, NewApplicationSKUsDataSource(), `{"application_id":"30"}`, lookupResponse(t, "/applications/30/skus", "["+sku+`,{"id":"71","application_id":"30","type":6,"flags":256}]`), "")
	row := lookupRow(t, data, "skus", 0)
	if !row["guild_subscription"].Equal(types.BoolValue(true)) || !row["available"].Equal(types.BoolValue(true)) || !lookupRow(t, data, "skus", 1)["user_subscription"].Equal(types.BoolValue(true)) {
		t.Error(data)
	}
	readDataSource(t, NewApplicationSKUsDataSource(), `{"application_id":"31"}`, lookupResponse(t, "/applications/31/skus", "["+sku+"]"), "unexpected SKU identity")
	data = readDataSource(t, NewApplicationActivityInstanceDataSource(), `{"application_id":"30","instance_id":"i-21?a"}`, lookupResponse(t, "/applications/30/activity-instances/i-21%3Fa", `{"application_id":"30","instance_id":"i-21?a","launch_id":"21","location":{"kind":"pc","id":"pc-55","channel_id":"55"},"users":["9007199254740993"]}`), "")
	if !data["guild_id"].IsNull() || !data["user_ids"].Equal(stringSetValue([]string{"9007199254740993"})) {
		t.Error(data)
	}
	readDataSource(t, NewApplicationActivityInstanceDataSource(), `{"application_id":"30","instance_id":".."}`, lookupResponse(t, "/never", ""), "invalid activity instance")
}

func TestApplicationEntitlements(t *testing.T) {
	const row = `{"id":"51","application_id":"30","sku_id":"7","type":99,"user_id":"2","guild_id":"11","deleted":false,"starts_at":null,"fulfilled_at":"2026-12-01T10:00:00Z","parent_id":"12","fulfillment_status":1}`
	data := readDataSource(t, NewApplicationEntitlementDataSource(), `{"application_id":"30","entitlement_id":"51"}`, lookupResponse(t, "/applications/30/entitlements/51", row), "")
	if !data["type"].Equal(types.Int64Value(99)) || !data["starts_at"].IsNull() || !data["consumed"].IsNull() || !data["parent_id"].Equal(types.StringValue("12")) {
		t.Error(data)
	}
	readDataSource(t, NewApplicationEntitlementDataSource(), `{"application_id":"31","entitlement_id":"51"}`, lookupResponse(t, "/applications/31/entitlements/51", row), "unexpected entitlement identity")
	data = readDataSource(t, NewApplicationEntitlementsDataSource(), `{"application_id":"30","before":"52","user_id":"2","guild_id":"11","sku_ids":["8","7"],"exclude_deleted":false,"only_active":true,"exclude_ended":true,"limit":1}`,
		lookupResponse(t, "/applications/30/entitlements?before=52&exclude_deleted=false&exclude_ended=true&guild_id=11&limit=1&only_active=true&sku_ids=7%2C8&user_id=2", "["+row+"]"), "")
	if !lookupRow(t, data, "entitlements", 0)["sku_id"].Equal(types.StringValue("7")) {
		t.Error(data)
	}
	readDataSource(t, NewApplicationEntitlementsDataSource(), `{"application_id":"30","sku_ids":["7/8"]}`, lookupResponse(t, "/never", ""), "invalid SKU ID")
	readDataSource(t, NewApplicationEntitlementsDataSource(), `{"application_id":"30","limit":1,"all_pages":true}`, lookupResponse(t, "/never", ""), "all_pages conflicts")
}

func TestSKUSubscriptions(t *testing.T) {
	const row = `{"id":"78","user_id":"2","sku_ids":["7"],"entitlement_ids":[],"renewal_sku_ids":null,"current_period_start":"2026-12-01T10:00:00Z","current_period_end":"2027-01-01T10:00:00Z","status":2,"canceled_at":"2026-12-24T10:00:00Z","country":"private"}`
	data := readDataSource(t, NewSKUSubscriptionDataSource(), `{"sku_id":"7","subscription_id":"78"}`, lookupResponse(t, "/skus/7/subscriptions/78", row), "")
	if data["canceled_at"].IsNull() || !data["renewal_sku_ids"].IsNull() || !data["entitlement_ids"].Equal(stringSetValue(nil)) || !data["status"].Equal(types.Int64Value(2)) || strings.Contains(fmt.Sprint(data), "private") {
		t.Error(data)
	}
	readDataSource(t, NewSKUSubscriptionDataSource(), `{"sku_id":"6","subscription_id":"78"}`, lookupResponse(t, "/skus/6/subscriptions/78", row), "unexpected subscription identity")
	data = readDataSource(t, NewSKUSubscriptionsDataSource(), `{"sku_id":"7","user_id":"2","after":"70"}`, lookupResponse(t, "/skus/7/subscriptions?after=70&user_id=2", "["+strings.Replace(row, "null", "[]", 1)+"]"), "")
	if !lookupRow(t, data, "subscriptions", 0)["renewal_sku_ids"].Equal(stringSetValue(nil)) {
		t.Error(data)
	}
	readDataSource(t, NewSKUSubscriptionsDataSource(), `{"sku_id":"7","user_id":"3"}`, lookupResponse(t, "/skus/7/subscriptions?user_id=3", "["+row+"]"), "unexpected subscription identity")
}

func TestCommercePaging(t *testing.T) {
	for _, subscriptions := range []bool{false, true} {
		d := NewApplicationEntitlementsDataSource()
		cfg := `{"application_id":"30","all_pages":true,"user_id":"2"}`
		route := "/applications/30/entitlements"
		field := "entitlements"
		if subscriptions {
			d = NewSKUSubscriptionsDataSource()
			route = "/skus/7/subscriptions"
			cfg = `{"sku_id":"7","all_pages":true,"user_id":"2"}`
			field = "subscriptions"
		}
		calls := 0
		data := readDataSource(t, d, cfg, func(w http.ResponseWriter, q *http.Request) {
			cursor := "0"
			if calls == 1 {
				cursor = "100"
			}
			calls++
			if calls > 2 || q.Method != "GET" || q.URL.RequestURI() != route+"?after="+cursor+"&limit=100&user_id=2" {
				t.Errorf("unexpected request %s %s", q.Method, q.URL)
				w.WriteHeader(400)
				return
			}
			var rows []string
			for i := 1; i <= 100; i++ {
				if calls == 2 {
					i = 101
				}
				rows = append(rows, fmt.Sprintf(`{"id":"%d","sku_id":"7","sku_ids":["7"],"user_id":"2","application_id":"30","type":8,"deleted":false}`, i))
			}
			fmt.Fprint(w, "["+strings.Join(rows, ",")+"]")
		}, "")
		if calls != 2 || !lookupRow(t, data, field, 100)["id"].Equal(types.StringValue("101")) {
			t.Errorf("%s pagination failed", field)
		}
	}
}

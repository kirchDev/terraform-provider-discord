package provider

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestChannelPins(t *testing.T) {
	const cursor = "2026-03-01T10:00:00.123+00:00"
	data := readDataSource(t, NewChannelPinsDataSource(), `{"channel_id":"3"}`, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/channels/3/messages/pins" || r.URL.Query().Get("limit") != "50" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		switch r.URL.Query().Get("before") {
		case "":
			fmt.Fprintf(w, `{"has_more":true,"items":[{"pinned_at":%q,"message":{"id":"3","content":"do not persist","author":{"id":"5"}}}]}`, cursor)
		case cursor:
			fmt.Fprint(w, `{"has_more":false,"items":[{"pinned_at":"2026-02-01T00:00:00Z","message":{"id":"4","type":19}}]}`)
		default:
			w.WriteHeader(400)
		}
	}, "")
	if strings.Contains(fmt.Sprint(data), "do not persist") || !lookupRow(t, data, "pins", 0)["author_id"].Equal(types.StringValue("5")) || !lookupRow(t, data, "pins", 1)["message_id"].Equal(types.StringValue("4")) {
		t.Fatal(data)
	}
	readDataSource(t, NewChannelPinsDataSource(), `{"channel_id":"3"}`, func(w http.ResponseWriter, r *http.Request) {
		id := "5"
		if r.URL.Query().Has("before") {
			id = "6"
		}
		fmt.Fprintf(w, `{"has_more":true,"items":[{"pinned_at":%q,"message":{"id":%q}}]}`, cursor, id)
	}, "non-advancing timestamp")
}

func TestAccMessagePin(t *testing.T) {
	var pinned atomic.Bool
	var writes atomic.Int64
	mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "PUT /channels/3/messages/pins/4":
			pinned.Store(true)
			writes.Add(1)
			w.WriteHeader(204)
		case "GET /channels/3/messages/4":
			fmt.Fprintf(w, `{"id":"4","channel_id":"3","pinned":%t}`, pinned.Load())
		case "DELETE /channels/3/messages/pins/4":
			pinned.Store(false)
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected pin operation %s %s", r.Method, r.URL)
			w.WriteHeader(400)
		}
	})
	const cfg = `resource "discord_message_pin" "rules" {
  channel_id = "3"
  message_id = "4"
 }`
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{
		{Config: cfg},
		{ResourceName: "discord_message_pin.rules", ImportState: true, ImportStateId: "3/4", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "message_id"},
		{Config: cfg, PlanOnly: true},
		{Config: cfg, PreConfig: func() { pinned.Store(false) }},
		{Config: cfg, PlanOnly: true},
	}})
	if pinned.Load() || writes.Load() != 2 {
		t.Fatalf("expected one repair and final unpin. Pinned=%t, writes=%d", pinned.Load(), writes.Load())
	}
}

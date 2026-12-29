package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// Drive the real resource methods against a loopback handler without a CLI.
// Decode JSON against the live protocol schema, including omitted old fields.
func mockResource(t *testing.T, r resource.Resource, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	var response resource.ConfigureResponse
	r.(resource.ResourceWithConfigure).Configure(t.Context(), resource.ConfigureRequest{ProviderData: client.New(srv.URL, "test", "")}, &response)
	if response.Diagnostics.HasError() {
		t.Fatal(response.Diagnostics)
	}
}

func resourceState(t *testing.T, r resource.Resource, input string) tfsdk.State {
	t.Helper()
	var sr resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
	if sr.Diagnostics.HasError() {
		t.Fatal(sr.Diagnostics)
	}
	raw, err := (&tfprotov6.DynamicValue{JSON: []byte(input)}).Unmarshal(sr.Schema.Type().TerraformType(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	return tfsdk.State{Schema: sr.Schema, Raw: raw}
}

func assertReadStatus(t *testing.T, newResource func() resource.Resource, input, route string) {
	t.Helper()
	for _, code := range []int{403, 404} {
		t.Run(fmt.Sprintf("%s/%d", route, code), func(t *testing.T) {
			r := newResource()
			mockResource(t, r, func(w http.ResponseWriter, req *http.Request) {
				if req.Method != "GET" || req.URL.RequestURI() != route {
					t.Errorf("unexpected request %s %s", req.Method, req.URL)
				}
				http.Error(w, `{"message":"test error"}`, code)
			})
			prior := resourceState(t, r, input)
			resp := resource.ReadResponse{State: prior}
			r.Read(t.Context(), resource.ReadRequest{State: prior}, &resp)
			if code == 404 {
				if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
					t.Fatalf("expected 404 to drop state: %v", resp.Diagnostics)
				}
			} else if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) || !strings.Contains(fmt.Sprint(resp.Diagnostics.Errors()), "403") {
				t.Fatalf("expected failure preserving state: %v", resp.Diagnostics)
			}
		})
	}
}

func TestResourceReadStatus(t *testing.T) {
	assertReadStatus(t, NewThreadResource, `{"id":"7","channel_id":"3"}`, "/channels/7")
	assertReadStatus(t, NewThreadMemberResource, `{"thread_id":"3","user_id":"7"}`, "/channels/3/thread-members/7")
	assertReadStatus(t, NewMessagePinResource, `{"channel_id":"3","message_id":"7"}`, "/channels/3/messages/7")
	assertReadStatus(t, NewChannelFollowResource, `{"channel_id":"3","webhook_channel_id":"2","id":"7"}`, "/webhooks/7")
	assertReadStatus(t, NewWebhookResource, `{"id":"7","channel_id":"3"}`, "/webhooks/7")
}

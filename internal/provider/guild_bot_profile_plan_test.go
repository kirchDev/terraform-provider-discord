package provider

import (
	"fmt"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestGuildBotProfileUpdateUsesPlan(t *testing.T) {
	const image = "data:image/png;base64,Qg=="
	for _, tc := range []struct {
		name, config, plan string
		patch              map[string]any
	}{
		{
			"ignore bio and avatar while resetting banner",
			`{"server_id":"3","bio":"Ignored","avatar_data_uri":"","banner_data_uri":""}`,
			`{"server_id":"3","bio":"Before","avatar_data_uri":"` + image + `","banner_data_uri":""}`,
			map[string]any{"banner": nil},
		},
		{
			"ignore a banner upload while resetting bio and dropping the avatar input",
			`{"server_id":"3","bio":"","banner_data_uri":"data:image/png;base64,QQ=="}`,
			`{"server_id":"3","bio":"","banner_data_uri":"` + image + `"}`,
			map[string]any{"bio": nil},
		},
		{
			"ignore the configured guild while editing bio",
			`{"server_id":"4","bio":"After"}`,
			`{"server_id":"3","bio":"After"}`,
			map[string]any{"bio": "After"},
		},
		{
			"ignore the guild and bio omission while dropping both images",
			`{"server_id":"4","bio":null}`,
			`{"server_id":"3","bio":"Before"}`,
			nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewGuildBotProfileResource()
			var patches atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.RequestURI() {
				case "GET /users/@me":
					fmt.Fprint(w, `{"id":"7"}`)
					return
				case "PATCH /guilds/3/members/@me":
					if patches.Add(1) != 1 || !reflect.DeepEqual(decodeObject(q), tc.patch) {
						t.Error("the guild profile PATCH must contain only the planned edit")
					}
				case "GET /guilds/3/members/7":
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
					return
				}
				// Only the member identity and a hash are returned.
				fmt.Fprint(w, `{"user":{"id":"7"},"avatar":"hash"}`)
			})
			before := resourceState(t, r, `{"server_id":"3","user_id":"7","bio":"Before","avatar_data_uri":"`+image+`","banner_data_uri":"`+image+`"}`)
			plan := tfsdk.Plan(resourceState(t, r, tc.plan))
			req := resource.UpdateRequest{State: before, Config: tfsdk.Config(resourceState(t, r, tc.config)), Plan: plan}
			resp := resource.UpdateResponse{State: before}
			r.Update(t.Context(), req, &resp)
			if resp.Diagnostics.HasError() || (patches.Load() == 0) != (tc.patch == nil) {
				t.Fatalf("unexpected profile update result: %v", resp.Diagnostics)
			}
			var want, got guildBotProfileModel
			if plan.Get(t.Context(), &want).HasError() || resp.State.Get(t.Context(), &got).HasError() ||
				!got.ServerID.Equal(want.ServerID) || got.UserID.ValueString() != "7" ||
				!got.Bio.Equal(want.Bio) || !got.AvatarDataURI.Equal(want.AvatarDataURI) ||
				!got.BannerDataURI.Equal(want.BannerDataURI) || !got.AvatarHash.Equal(types.StringValue("hash")) {
				t.Fatal("state must retain the bound guild, bot ID and planned inputs and refresh the member data")
			}
		})
	}
}

func TestGuildBotProfileRejectsDifferentPlannedGuild(t *testing.T) {
	r := NewGuildBotProfileResource()
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		t.Errorf("a mismatched in-place update must not access the API: %s %s", q.Method, q.URL)
		w.WriteHeader(400)
	})
	before := resourceState(t, r, `{"server_id":"3","user_id":"7","bio":"Before"}`)
	other := resourceState(t, r, `{"server_id":"4","user_id":"7","bio":"After"}`)
	resp := resource.UpdateResponse{State: before}
	r.Update(t.Context(), resource.UpdateRequest{State: before, Config: tfsdk.Config(other), Plan: tfsdk.Plan(other)}, &resp)
	if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(before.Raw) {
		t.Fatal("a change of guild requires replacement and must preserve the previous binding")
	}
}

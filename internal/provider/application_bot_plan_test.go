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

func TestApplicationBotUpdateUsesPlan(t *testing.T) {
	const (
		image = "data:image/png;base64,Qg=="
		other = "data:image/png;base64,QQ=="
	)
	for _, tc := range []struct {
		name, config, plan string
		patch              map[string]any
	}{
		{
			"ignore username and avatar while resetting banner",
			`{"username":"Ignored","avatar_data_uri":"` + other + `","banner_data_uri":""}`,
			`{"id":"7","username":"Before","avatar_data_uri":"` + image + `","banner_data_uri":""}`,
			map[string]any{"username": "Before", "banner": nil},
		},
		{
			"ignore a banner reset while renaming and dropping the avatar input",
			`{"username":"After","banner_data_uri":""}`,
			`{"id":"7","username":"After","banner_data_uri":"` + image + `"}`,
			map[string]any{"username": "After"},
		},
		{
			"ignore an upload while relinquishing the other image",
			`{"username":"Before","avatar_data_uri":"` + other + `"}`,
			`{"id":"7","username":"Before","avatar_data_uri":"` + image + `"}`,
			nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewApplicationBotResource()
			var patches atomic.Int32
			mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.RequestURI() {
				case "GET /users/@me":
					fmt.Fprint(w, `{"id":"7","username":"Before","avatar":"hash","banner":"original"}`)
				case "PATCH /users/@me":
					body := decodeObject(q)
					if patches.Add(1) != 1 || !reflect.DeepEqual(body, tc.patch) {
						t.Error("the bot PATCH must contain only the planned edit and required username")
					}
					writeJSON(w, 200, map[string]any{"id": "7", "username": body["username"], "avatar": "hash"})
				default:
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
					w.WriteHeader(400)
				}
			})
			before := resourceState(t, r, `{"id":"7","username":"Before","avatar_data_uri":"`+image+`","banner_data_uri":"`+image+`"}`)
			plan := tfsdk.Plan(resourceState(t, r, tc.plan))
			req := resource.UpdateRequest{State: before, Config: tfsdk.Config(resourceState(t, r, tc.config)), Plan: plan}
			resp := resource.UpdateResponse{State: before}
			r.Update(t.Context(), req, &resp)
			if resp.Diagnostics.HasError() || (patches.Load() == 0) != (tc.patch == nil) {
				t.Fatalf("unexpected bot update result: %v", resp.Diagnostics)
			}
			var want, got applicationBotResourceModel
			if plan.Get(t.Context(), &want).HasError() || resp.State.Get(t.Context(), &got).HasError() ||
				!got.Username.Equal(want.Username) || !got.AvatarDataURI.Equal(want.AvatarDataURI) ||
				!got.BannerDataURI.Equal(want.BannerDataURI) || !got.AvatarHash.Equal(types.StringValue("hash")) {
				t.Fatal("state must retain the planned image inputs and refresh bot data")
			}
		})
	}
}

func TestApplicationBotUnchangedUsernameDrift(t *testing.T) {
	r := NewApplicationBotResource()
	mockResource(t, r, func(w http.ResponseWriter, q *http.Request) {
		if q.Method != "GET" || q.URL.RequestURI() != "/users/@me" {
			t.Errorf("a stale username must stop the update before writing: %s %s", q.Method, q.URL)
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `{"id":"7","username":"Concurrent"}`)
	})
	before := resourceState(t, r, `{"id":"7","username":"Before"}`)
	config := resourceState(t, r, `{"username":"Ignored","avatar_data_uri":"data:image/png;base64,QQ=="}`)
	plan := resourceState(t, r, `{"id":"7","username":"Before","avatar_data_uri":"data:image/png;base64,QQ=="}`)
	resp := resource.UpdateResponse{State: before}
	r.Update(t.Context(), resource.UpdateRequest{State: before, Config: tfsdk.Config(config), Plan: tfsdk.Plan(plan)}, &resp)
	if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(before.Raw) {
		t.Fatal("an unchanged username that drifted after planning needs a fresh plan")
	}
}

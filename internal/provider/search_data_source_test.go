package provider

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestGuildMessageSearchWindow(t *testing.T) {
	calls := 0
	const config = `{"server_id":"3","channel_ids":["4","6"],"author_types":["bot","-webhook"],"has":["file"],"content":"rules & notes","pinned":false,"include_nsfw":false,"limit":1,"offset":25,"min_id":"8","sort_by":"timestamp","sort_order":"asc","slop":0}`
	data := readDataSource(t, NewGuildMessageSearchDataSource(), config, func(w http.ResponseWriter, q *http.Request) {
		calls++
		params := q.URL.Query()
		ids := params["channel_id"]
		slices.Sort(ids)
		if q.Method != "GET" || q.URL.Path != "/guilds/3/messages/search" || !slices.Equal(ids, []string{"4", "6"}) || len(params["author_type"]) != 2 || params.Get("content") != "rules & notes" || params.Get("offset") != "25" || params.Get("slop") != "0" || params.Get("pinned") != "false" || params.Get("include_nsfw") != "false" || params.Get("min_id") != "8" {
			t.Errorf("unexpected query %s", q.URL)
		}
		if calls == 1 {
			w.WriteHeader(202)
			fmt.Fprint(w, `{"code":110000,"retry_after":0.001,"documents_indexed":5}`)
			return
		}
		fmt.Fprint(w, `{"messages":[[{"id":"11","channel_id":"4","author":{"id":"3"},"content":"redacted fixture"}]],"total_results":50,"doing_deep_historical_index":true,"documents_indexed":99,"threads":[{"id":"7","type":11,"parent_id":"4"}],"members":[{"id":"7","user_id":"2","join_timestamp":"2026-01-01T10:00:00Z"}]}`)
	}, "")
	if calls != 2 || !data["total_results"].Equal(types.Int64Value(50)) || !lookupRow(t, data, "messages", 0)["id"].Equal(types.StringValue("11")) || lookupRow(t, data, "threads", 0)["bot_join_timestamp"].IsNull() || strings.Contains(fmt.Sprint(data), "redacted fixture") {
		t.Fatal("unexpected guild search result")
	}
}

func TestGuildMessageSearchErrors(t *testing.T) {
	const cfg = `{"server_id":"3","content":"private fixture"}`
	calls := 0
	readDataSource(t, NewGuildMessageSearchDataSource(), cfg, func(w http.ResponseWriter, q *http.Request) {
		calls++
		w.WriteHeader(202)
		fmt.Fprint(w, `{"code":110000,"retry_after":0.001}`)
	}, "index is not ready")
	if calls != 3 {
		t.Fatalf("expected 3 attempts, got %d", calls)
	}
	readDataSource(t, NewGuildMessageSearchDataSource(), cfg, lookupResponse(t, "/guilds/3/messages/search?content=private+fixture", `{"documents_indexed":12}`), "incomplete search")
	readDataSource(t, NewGuildMessageSearchDataSource(), `{"server_id":"3","author_ids":["invalid"]}`, lookupResponse(t, "/never", ""), "invalid value in author_ids")
	readDataSource(t, NewGuildMessageSearchDataSource(), `{"server_id":"3","content":"`+strings.Repeat("x", 1025)+`"}`, lookupResponse(t, "/never", ""), "search text exceeds")
	if got := searchError(fmt.Errorf("GET /messages?content=private")).Error(); strings.Contains(got, "private") {
		t.Error("search error exposed user query")
	}
}

func TestThreadSearchWindow(t *testing.T) {
	data := readDataSource(t, NewThreadSearchDataSource(), `{"channel_id":"3","name":"Rules","tag_ids":["9","10"],"tag_setting":"match_some","archived":false,"sort_by":"creation_time"}`, func(w http.ResponseWriter, q *http.Request) {
		params := q.URL.Query()
		if q.URL.Path != "/channels/3/threads/search" || params.Get("name") != "Rules" || len(params["tag"]) != 2 || params.Get("tag_setting") != "match_some" || params.Get("archived") != "false" {
			t.Errorf("wrong query %s", q.URL)
		}
		fmt.Fprint(w, `{"threads":[{"id":"8","type":11,"parent_id":"3","name":"Rules","applied_tags":["9"]}],"members":[],"has_more":true,"total_results":7,"first_messages":[{"id":"8","channel_id":"8","content":"redacted fixture"}]}`)
	}, "")
	if !data["has_more"].Equal(types.BoolValue(true)) || !lookupRow(t, data, "threads", 0)["name"].Equal(types.StringValue("Rules")) || !lookupRow(t, data, "first_messages", 0)["id"].Equal(types.StringValue("8")) || strings.Contains(fmt.Sprint(data), "redacted fixture") {
		t.Fatal("wrong thread search result")
	}
	readDataSource(t, NewThreadSearchDataSource(), `{"channel_id":"3","sort_by":"bad"}`, lookupResponse(t, "/never", ""), "sort_by")
	readDataSource(t, NewThreadSearchDataSource(), `{"channel_id":"3"}`, lookupResponse(t, "/channels/3/threads/search", `{"threads":[{"id":"8","type":11,"parent_id":"4"}],"has_more":false,"total_results":1}`), "different parent")
}

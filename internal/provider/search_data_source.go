package provider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func optionalLookupNumber(description string, minValue, maxValue int64) schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, MarkdownDescription: description, Validators: []validator.Int64{int64Between(minValue, maxValue)}}
}

func searchColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"limit":  optionalLookupNumber("Maximum results in this window, 1–25.", 1, 25),
		"offset": optionalLookupNumber("Result offset, 0–9975.", 0, 9975),
		"slop":   optionalLookupNumber("Maximum number of words to skip between matching tokens, 0–100.", 0, 100),
		"min_id": optionalLookupID("Find entries after this ID."), "max_id": optionalLookupID("Find entries before this ID."),
		"sort_order":    schema.StringAttribute{Optional: true, MarkdownDescription: "Sort direction, `asc` or `desc`. Ignored for relevance."},
		"total_results": lookupInt("Total results reported by Discord, which may change between calls."),
		"threads":       lookupRows("Matching or associated threads and the bot's memberships.", channelColumns()),
	}
}

func queryFields(v lookupFields, keys ...string) url.Values {
	params := url.Values{}
	for _, name := range keys {
		value := v[name]
		if value == nil || !known(value) {
			continue
		}
		switch field := value.(type) {
		case types.String:
			params.Set(name, field.ValueString())
		case types.Int64:
			params.Set(name, strconv.FormatInt(field.ValueInt64(), 10))
		case types.Bool:
			params.Set(name, strconv.FormatBool(field.ValueBool()))
		}
	}
	return params
}

func withQuery(route string, params url.Values) string {
	if len(params) == 0 {
		return route
	}
	return route + "?" + params.Encode()
}

func searchParams(v lookupFields, sortModes ...string) (url.Values, error) {
	params := queryFields(v, "limit", "offset", "min_id", "max_id", "slop", "sort_order", "sort_by", "name", "content", "tag_setting", "archived", "include_nsfw", "pinned", "mention_everyone")
	if params.Has("sort_order") && !slices.Contains([]string{"asc", "desc"}, params.Get("sort_order")) {
		return nil, fmt.Errorf("sort_order must be asc or desc")
	}
	if params.Has("sort_by") && !slices.Contains(sortModes, params.Get("sort_by")) {
		return nil, fmt.Errorf("sort_by must be one of %s", strings.Join(sortModes, ", "))
	}
	if params.Has("tag_setting") && !slices.Contains([]string{"match_all", "match_some"}, params.Get("tag_setting")) {
		return nil, fmt.Errorf("tag_setting must be match_all or match_some")
	}
	if utf8.RuneCountInString(params.Get("name")) > 100 || utf8.RuneCountInString(params.Get("content")) > 1024 {
		return nil, fmt.Errorf("search text exceeds the Discord limit")
	}
	return params, nil
}

type searchFilter struct {
	name, wire, description string
	limit, maxChars         int
	ids                     bool
}

var messageSearchFilters = []searchFilter{
	{"channel_ids", "channel_id", "Channel IDs.", 500, 0, true},
	{"author_ids", "author_id", "User IDs of authors.", 100, 0, true},
	{"author_types", "author_type", "Author kinds (user, bot, webhook). Prefix a kind with a minus sign to exclude it.", 6, 0, false},
	{"mentions", "mentions", "Mentioned user IDs.", 100, 0, true},
	{"mentions_role_ids", "mentions_role_id", "Mentioned role IDs.", 100, 0, true},
	{"replied_to_user_ids", "replied_to_user_id", "User IDs targeted by replies.", 100, 0, true},
	{"replied_to_message_ids", "replied_to_message_id", "Message IDs targeted by replies.", 100, 0, true},
	{"has", "has", "Message features (image, sound, video, file, sticker, embed, link, poll or snapshot). Prefix with a minus sign to exclude.", 18, 0, false},
	{"embed_types", "embed_type", "Embed kinds (image, video, gif, sound or article).", 5, 0, false},
	{"embed_providers", "embed_provider", "Case-sensitive embed providers.", 100, 256, false},
	{"link_hostnames", "link_hostname", "Link hostnames.", 100, 256, false},
	{"attachment_filenames", "attachment_filename", "Attachment filenames.", 100, 1024, false},
	{"attachment_extensions", "attachment_extension", "Attachment extensions without a dot.", 100, 256, false},
}

func (filter searchFilter) add(params url.Values, v lookupFields) error {
	values := v[filter.name].(types.Set).Elements()
	if len(values) > filter.limit {
		return fmt.Errorf("%s accepts at most %d entries", filter.name, filter.limit)
	}
	for _, item := range values {
		text := item.(types.String).ValueString()
		if text == "" || filter.ids && !validSnowflake(text) || filter.maxChars > 0 && utf8.RuneCountInString(text) > filter.maxChars {
			return fmt.Errorf("invalid value in %s", filter.name)
		}
		// Discord encodes array query parameters by repeating the field.
		params.Add(filter.wire, text)
	}
	return nil
}

// Suppress both the query string and any echo of a search phrase in the
// response body. Neither should be included in a Terraform diagnostic.
func searchError(err error) error {
	var api *client.APIError
	if errors.As(err, &api) {
		return fmt.Errorf("search request failed with HTTP %d (Discord code %d)", api.StatusCode, api.Code)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("search interrupted")
	}
	return fmt.Errorf("could not retrieve search results from Discord")
}

type messageSearchResult struct {
	Messages   [][]messageInfo    `json:"messages"`
	Threads    []channelDetails   `json:"threads"`
	Members    []threadMembership `json:"members"`
	Total      *int64             `json:"total_results"`
	Deep       bool               `json:"doing_deep_historical_index"`
	Documents  *int64             `json:"documents_indexed"`
	Code       int                `json:"code"`
	RetryAfter float64            `json:"retry_after"`
}

func searchGuildMessages(ctx context.Context, c *client.Client, route string) (messageSearchResult, error) {
	for attempt := 0; ; attempt++ {
		var result messageSearchResult
		if err := c.Get(ctx, route, &result); err != nil {
			return result, searchError(err)
		}
		if result.Code != 110000 {
			if result.Messages == nil || result.Total == nil {
				return result, fmt.Errorf("incomplete search response from Discord")
			}
			return result, nil
		}
		// HTTP 202 is a successful HTTP response but an incomplete search.
		if attempt >= 2 || result.RetryAfter > 30 {
			return result, fmt.Errorf("the guild index is not ready (Discord code 110000). Try again later")
		}
		delay := time.Duration(result.RetryAfter * float64(time.Second))
		if delay <= 0 {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func NewGuildMessageSearchDataSource() datasource.DataSource {
	fields := searchColumns()
	fields["server_id"] = lookupID("guild")
	fields["content"] = schema.StringAttribute{Optional: true, Sensitive: true, MarkdownDescription: "Search text, up to 1024 characters. The query remains in state."}
	fields["sort_by"] = schema.StringAttribute{Optional: true, MarkdownDescription: "Sort by `timestamp` or `relevance`."}
	fields["include_nsfw"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Include age-restricted channels, disabled by default."}
	fields["pinned"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Filter by pin status."}
	fields["mention_everyone"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Filter by whether the message mentions everyone."}
	fields["documents_indexed"] = lookupInt("Indexed document count, when available.")
	fields["doing_deep_historical_index"] = lookupBool("Whether historical indexing is ongoing.")
	fields["messages"] = lookupRows("Matching message metadata. Message bodies, snapshots and attachment data are excluded.", messageColumns())
	for _, f := range messageSearchFilters {
		fields[f.name] = schema.SetAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: fmt.Sprintf("%s Maximum %d entries.", f.description, f.limit)}
	}
	return &lookupDataSource{name: "guild_message_search", description: "Returns one bounded window of [guild message search results](https://docs.discord.com/developers/resources/message#search-guild-messages). Requires Read Message History and access to the Message Content intent. Indexing and active edits can affect results. A short page does not mean the final page.",
		attributes: fields, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			params, err := searchParams(v, "timestamp", "relevance")
			if err != nil {
				return err
			}
			for _, filter := range messageSearchFilters {
				if err := filter.add(params, v); err != nil {
					return err
				}
			}
			result, err := searchGuildMessages(ctx, c, withQuery("/guilds/"+v.text("server_id")+"/messages/search", params))
			if err != nil {
				return err
			}
			rows := make([]messageInfo, 0, len(result.Messages))
			for _, group := range result.Messages {
				for _, item := range group {
					if !validSnowflake(item.ID) || !validSnowflake(item.ChannelID) {
						return fmt.Errorf("missing message identity in guild search")
					}
					rows = append(rows, item)
				}
			}
			v["messages"], err = lookupList(messageColumns(), rows, messageInfoValues)
			if err != nil {
				return err
			}
			v["total_results"] = types.Int64PointerValue(result.Total)
			v["documents_indexed"] = types.Int64PointerValue(result.Documents)
			v["doing_deep_historical_index"] = types.BoolValue(result.Deep)
			mergeThreadMembership(result.Threads, result.Members)
			v["threads"], err = channelRows(result.Threads)
			return err
		}}
}

func NewThreadSearchDataSource() datasource.DataSource {
	fields := searchColumns()
	fields["channel_id"] = lookupID("parent channel")
	fields["name"] = schema.StringAttribute{Optional: true, MarkdownDescription: "Thread name search, up to 100 characters."}
	fields["tag_ids"] = schema.SetAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Up to 20 forum or media tag IDs."}
	fields["tag_setting"] = schema.StringAttribute{Optional: true, MarkdownDescription: "Tag matching mode, `match_all` or `match_some`."}
	fields["archived"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Filter by whether the thread is archived."}
	fields["sort_by"] = schema.StringAttribute{Optional: true, MarkdownDescription: "Sort by `creation_time`, `last_message_time`, `archive_time` or `relevance`."}
	fields["has_more"] = lookupBool("Whether Discord reports another window.")
	fields["first_messages"] = lookupRows("First message metadata, when available.", messageColumns())
	return &lookupDataSource{name: "thread_search", description: "Queries one window of threads or posts in a parent channel. This read-only endpoint is defined in [Discord's v10 OpenAPI specification](https://github.com/discord/discord-api-spec/blob/main/specs/openapi.json) and can vary with API availability.",
		attributes: fields, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			params, err := searchParams(v, "creation_time", "last_message_time", "archive_time", "relevance")
			if err != nil {
				return err
			}
			tags := searchFilter{name: "tag_ids", wire: "tag", limit: 20, ids: true}
			if err := tags.add(params, v); err != nil {
				return err
			}
			var result struct {
				Threads []channelDetails   `json:"threads"`
				Members []threadMembership `json:"members"`
				First   []messageInfo      `json:"first_messages"`
				More    *bool              `json:"has_more"`
				Total   *int64             `json:"total_results"`
			}
			if err := c.Get(ctx, withQuery(channelPath(v.text("channel_id"))+"/threads/search", params), &result); err != nil {
				return searchError(err)
			}
			if result.Threads == nil || result.More == nil || result.Total == nil {
				return fmt.Errorf("incomplete thread search response")
			}
			for _, item := range result.Threads {
				if item.ParentID == nil || *item.ParentID != v.text("channel_id") {
					return fmt.Errorf("returned thread belongs to a different parent")
				}
			}
			mergeThreadMembership(result.Threads, result.Members)
			v["threads"], err = channelRows(result.Threads)
			if err != nil {
				return err
			}
			v["has_more"] = types.BoolPointerValue(result.More)
			v["total_results"] = types.Int64PointerValue(result.Total)
			v["first_messages"], err = lookupList(messageColumns(), result.First, messageInfoValues)
			return err
		}}
}

package provider

import (
	"context"
	"fmt"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func threadPage(ctx context.Context, c *client.Client, route string) ([]channelDetails, *bool, error) {
	var response struct {
		Threads []channelDetails   `json:"threads"`
		Members []threadMembership `json:"members"`
		HasMore *bool              `json:"has_more"`
	}
	if err := c.Get(ctx, route, &response); err != nil {
		return nil, nil, err
	}
	if response.Threads == nil {
		return nil, nil, fmt.Errorf("missing threads in Discord response")
	}
	mergeThreadMembership(response.Threads, response.Members)
	return response.Threads, response.HasMore, nil
}

func mergeThreadMembership(threads []channelDetails, members []threadMembership) {
	membership := make(map[string]*threadMembership, len(members))
	for i := range members {
		m := &members[i]
		membership[m.ID] = m
	}
	for i := range threads {
		ch := &threads[i]
		if m := membership[ch.ID]; m != nil {
			ch.Member = m
		}
	}
}

func NewActiveThreadsDataSource() datasource.DataSource {
	return &lookupDataSource{
		name: "active_threads", description: "Lists [active public and private threads](https://docs.discord.com/developers/resources/guild#list-active-guild-threads) visible to the bot, including forum and media posts. Membership fields describe the bot when it has joined.",
		attributes: map[string]schema.Attribute{"server_id": lookupID("guild"), "threads": lookupRows("Active threads, newest first.", threadView.columns())},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			threads, more, err := threadPage(ctx, c, "/guilds/"+v.text("server_id")+"/threads/active")
			if err != nil {
				return err
			}
			if more != nil && *more {
				return fmt.Errorf("incomplete active threads response. Discord does not document pagination for this route")
			}
			v["threads"], err = threadView.rows(threads, nil)
			return err
		},
	}
}

func NewArchivedThreadsDataSource() datasource.DataSource {
	return &lookupDataSource{
		name: "archived_threads", description: "Lists all pages of [archived threads](https://docs.discord.com/developers/resources/channel#list-public-archived-threads) in one channel. Requires `READ_MESSAGE_HISTORY`. To list all private threads the bot must also have `MANAGE_THREADS`.",
		attributes: map[string]schema.Attribute{
			"channel_id": lookupID("parent channel"),
			"visibility": schema.StringAttribute{Optional: true, MarkdownDescription: "Choose `public` (default), `private` or `joined_private`. The last option is limited to private threads the bot joined.", Validators: []validator.String{stringOneOf("public", "private", "joined_private")}},
			"threads":    lookupRows("Archived threads in descending archive time, or descending ID for joined private threads.", threadView.columns()),
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			route := channelPath(v.text("channel_id"))
			timestamp := func(t channelDetails) string {
				if t.ThreadMetadata == nil {
					return ""
				}
				return t.ThreadMetadata.ArchiveTimestamp
			}
			switch v.text("visibility") {
			case "", "public":
				route += "/threads/archived/public"
			case "private":
				route += "/threads/archived/private"
			case "joined_private":
				route += "/users/@me/threads/archived/private"
				timestamp = nil
			default:
				return fmt.Errorf("unknown archive visibility")
			}
			threads, err := listBefore(route, 100, func(url string) ([]channelDetails, *bool, error) { return threadPage(ctx, c, url) }, func(t channelDetails) string { return t.ID }, timestamp)
			if err != nil {
				return err
			}
			v["threads"], err = threadView.rows(threads, nil)
			return err
		},
	}
}

type threadMemberDetails struct {
	threadMembership
	Member *memberAttributes `json:"member"`
}

func threadMemberColumns() map[string]schema.Attribute {
	cols := memberColumns()
	cols["member_flags"] = cols["flags"]
	cols["flags"] = lookupInt("Thread membership flags.")
	cols["join_timestamp"] = lookupString("Time the user last joined the thread.")
	return cols
}

func threadMemberValues(row threadMemberDetails) lookupFields {
	m := *row.Member
	v := memberValues(m)
	v["member_flags"] = v["flags"]
	v["flags"] = types.Int64Value(row.Flags)
	v["join_timestamp"] = types.StringValue(row.JoinTimestamp)
	v["user_id"] = types.StringValue(row.UserID)
	return v
}

func (m threadMemberDetails) check(id string) error {
	if !validSnowflake(m.UserID) || m.ID != id || m.Member == nil || m.Member.User.ID != "" && m.Member.User.ID != m.UserID {
		return fmt.Errorf("unexpected or incomplete thread member from Discord")
	}
	return nil
}

func threadMembersPath(threadID string) string { return channelPath(threadID) + "/thread-members" }

func NewThreadMemberDataSource() datasource.DataSource {
	attrs := threadMemberColumns()
	attrs["thread_id"] = lookupID("thread")
	attrs["user_id"] = lookupID("user")
	return &lookupDataSource{
		name: "thread_member", description: "Reads a [thread member](https://docs.discord.com/developers/resources/channel#get-thread-member) with the corresponding guild profile. The guild join time and thread join time can differ.",
		attributes: attrs, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var row threadMemberDetails
			if err := c.Get(ctx, threadMembersPath(v.text("thread_id"))+"/"+v.text("user_id")+"?with_member=true", &row); err != nil {
				return err
			}
			if err := row.check(v.text("thread_id")); err != nil {
				return err
			}
			if row.UserID != v.text("user_id") {
				return fmt.Errorf("received a different user ID from Discord")
			}
			maps.Copy(v, threadMemberValues(row))
			return nil
		},
	}
}

func NewThreadMembersDataSource() datasource.DataSource {
	columns := threadMemberColumns()
	return &lookupDataSource{
		name: "thread_members", description: "Lists [thread members](https://docs.discord.com/developers/resources/channel#list-thread-members) and their guild profiles using `with_member=true` and user ID pagination. Results depend on the bot's `GUILD_MEMBERS` privileged intent.",
		attributes: map[string]schema.Attribute{"thread_id": lookupID("thread"), "members": lookupRows("Members of the thread.", columns)},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			rows, err := listAfter(ctx, c, threadMembersPath(v.text("thread_id"))+"?with_member=true", 100, func(m threadMemberDetails) string { return m.UserID })
			if err != nil {
				return err
			}
			for _, row := range rows {
				if err := row.check(v.text("thread_id")); err != nil {
					return err
				}
			}
			v["members"], err = lookupList(columns, rows, threadMemberValues)
			return err
		},
	}
}

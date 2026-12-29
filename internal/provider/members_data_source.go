package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func NewMembersDataSource() datasource.DataSource {
	columns := memberColumns()
	return &lookupDataSource{
		name:        "members",
		description: "Lists guild members across all pages. Requires the bot's `GUILD_MEMBERS` privileged intent. Use `query` for a limited prefix search. The results are stored in state.",
		attributes: map[string]schema.Attribute{
			"server_id": lookupID("guild"),
			"query":     schema.StringAttribute{Optional: true, MarkdownDescription: "Match the start of a username or nickname. Discord limits search results to 1,000 members. Omit to read all pages."},
			"members":   lookupRows("Members of the guild.", columns),
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			route := "/guilds/" + v.text("server_id") + "/members"
			var members []memberAttributes
			var err error
			if known(v["query"]) {
				if v.text("query") == "" {
					return fmt.Errorf("query cannot be empty. Omit it to list all members")
				}
				err = c.Get(ctx, route+"/search?limit=1000&query="+url.QueryEscape(v.text("query")), &members)
			} else {
				members, err = listAfter(ctx, c, route, 1000, func(m memberAttributes) string { return m.User.ID })
			}
			if err != nil {
				return err
			}
			v["members"], err = lookupList(columns, members, memberValues)
			return err
		},
	}
}

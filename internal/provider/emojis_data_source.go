package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func NewEmojisDataSource() datasource.DataSource {
	columns := emojiColumns()
	return &lookupDataSource{name: "emojis", description: "Lists [custom emojis of a guild](https://docs.discord.com/developers/resources/emoji#list-guild-emojis).",
		attributes: map[string]schema.Attribute{"server_id": lookupID("guild"), "emojis": lookupRows("Custom emojis of the guild.", columns)},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var items []emojiAttributes
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/emojis", &items); err != nil {
				return err
			}
			var err error
			v["emojis"], err = lookupList(columns, items, emojiValues)
			return err
		}}
}

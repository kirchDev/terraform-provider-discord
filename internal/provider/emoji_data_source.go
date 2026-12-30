package provider

import (
	"context"
	"fmt"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func emojiColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": lookupString("Custom emoji ID."), "name": lookupString("Emoji name."),
		"animated": lookupBool("Whether the emoji is animated."), "managed": lookupBool("Whether an integration manages the emoji."),
		"available": lookupBool("Whether this emoji can currently be used."), "require_colons": lookupBool("Whether the emoji requires colons."),
		"creator_id": lookupString("Uploader ID when visible to the bot."),
		"roles":      schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Roles allowed to use the emoji. An empty set means unrestricted."},
	}
}

func emojiValues(a emojiAttributes) lookupFields {
	return lookupFields{"id": types.StringValue(a.ID), "name": types.StringValue(a.Name), "animated": types.BoolValue(a.Animated), "managed": types.BoolValue(a.Managed),
		"available": types.BoolValue(a.Available), "require_colons": types.BoolPointerValue(a.RequireColons), "creator_id": types.StringPointerValue(a.User.ID), "roles": stringSetValue(a.Roles)}
}

func NewEmojiDataSource() datasource.DataSource {
	fields := emojiColumns()
	fields["server_id"] = lookupID("guild")
	fields["emoji_id"] = lookupID("emoji")
	return &lookupDataSource{name: "emoji", description: "Fetches one [custom guild emoji](https://docs.discord.com/developers/resources/emoji#get-guild-emoji).", attributes: fields,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var a emojiAttributes
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/emojis/"+v.text("emoji_id"), &a); err != nil {
				return err
			}
			if a.ID != v.text("emoji_id") {
				return fmt.Errorf("received a different emoji")
			}
			maps.Copy(v, emojiValues(a))
			return nil
		}}
}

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

const webhookChannelFollower = 2

// Webhook reads can return execution credentials. List and follower
// resources deliberately decode metadata only.
type webhookInfo struct {
	ID            string  `json:"id"`
	Type          int64   `json:"type"`
	Name          *string `json:"name"`
	Avatar        *string `json:"avatar"`
	ChannelID     string  `json:"channel_id"`
	GuildID       string  `json:"guild_id"`
	ApplicationID *string `json:"application_id"`
	User          struct {
		ID *string `json:"id"`
	} `json:"user"`
	SourceChannel struct {
		ID   *string `json:"id"`
		Name *string `json:"name"`
	} `json:"source_channel"`
	SourceGuild struct {
		ID   *string `json:"id"`
		Name *string `json:"name"`
		Icon *string `json:"icon"`
	} `json:"source_guild"`
}

func webhookColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": lookupString("Webhook ID."), "type": lookupInt("Webhook type (1 incoming, 2 channel follower, 3 application)."),
		"name": lookupString("Default webhook name."), "avatar_hash": lookupString("Default avatar hash."),
		"channel_id": lookupString("Destination channel ID."), "guild_id": lookupString("Destination guild ID."),
		"application_id": lookupString("Application that created the webhook."), "user_id": lookupString("User who created the webhook."),
		"source_channel_id": lookupString("Followed announcement channel ID, if visible."), "source_channel_name": lookupString("Followed channel name."),
		"source_guild_id": lookupString("Followed guild ID, if visible."), "source_guild_name": lookupString("Followed guild name."), "source_guild_icon": lookupString("Followed guild icon hash."),
	}
}

func webhookValues(w webhookInfo) lookupFields {
	return lookupFields{
		"id": types.StringValue(w.ID), "type": types.Int64Value(w.Type), "name": types.StringPointerValue(w.Name), "avatar_hash": types.StringPointerValue(w.Avatar),
		"channel_id": nullIfEmpty(&w.ChannelID), "guild_id": nullIfEmpty(&w.GuildID), "application_id": types.StringPointerValue(w.ApplicationID), "user_id": types.StringPointerValue(w.User.ID),
		"source_channel_id": types.StringPointerValue(w.SourceChannel.ID), "source_channel_name": types.StringPointerValue(w.SourceChannel.Name),
		"source_guild_id": types.StringPointerValue(w.SourceGuild.ID), "source_guild_name": types.StringPointerValue(w.SourceGuild.Name), "source_guild_icon": types.StringPointerValue(w.SourceGuild.Icon),
	}
}

func NewWebhookDataSource() datasource.DataSource {
	attrs := webhookColumns()
	attrs["webhook_id"] = lookupID("webhook")
	attrs["url"] = schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Execution URL of an incoming webhook when Discord returns its token. Treat this URL as a secret."}
	return &lookupDataSource{
		name: "webhook", description: "Reads [webhook metadata](https://docs.discord.com/developers/resources/webhook#get-webhook) including the sensitive execution URL when available. It is stored in state. Mark outputs that expose it as sensitive. The channel and guild lists exclude these URLs. Requires `MANAGE_WEBHOOKS` unless the application owns the webhook.",
		attributes: attrs, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var w webhookAttributes
			if err := c.Get(ctx, "/webhooks/"+v.text("webhook_id"), &w); err != nil {
				return err
			}
			if w.ID != v.text("webhook_id") {
				return fmt.Errorf("received a different webhook ID from Discord")
			}
			maps.Copy(v, webhookValues(w.webhookInfo))
			v["url"] = w.executionURL()
			return nil
		},
	}
}

func NewGuildWebhooksDataSource() datasource.DataSource { return webhookList("guild", "server_id") }
func NewChannelWebhooksDataSource() datasource.DataSource {
	return webhookList("channel", "channel_id")
}

func webhookList(scope, id string) datasource.DataSource {
	cols := webhookColumns()
	return &lookupDataSource{
		name: scope + "_webhooks", description: "Lists webhooks in a " + scope + " without storing tokens or execution URLs. Requires `MANAGE_WEBHOOKS`. Discord can omit follower source details if the creator loses access.",
		attributes: map[string]schema.Attribute{id: lookupID(scope), "webhooks": lookupRows("Webhook metadata.", cols)},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var hooks []webhookInfo
			if err := c.Get(ctx, "/"+scope+"s/"+v.text(id)+"/webhooks", &hooks); err != nil {
				return err
			}
			if hooks == nil {
				return fmt.Errorf("expected a list of webhooks")
			}
			list, err := lookupList(cols, hooks, webhookValues)
			v["webhooks"] = list
			return err
		},
	}
}

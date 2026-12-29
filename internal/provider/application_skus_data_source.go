package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type applicationSKU struct {
	ID            string `json:"id"`
	ApplicationID string `json:"application_id"`
	Type          int64  `json:"type"`
	Name          string `json:"name"`
	Slug          string `json:"slug"`
	Flags         int64  `json:"flags"`
}

const (
	skuSubscription      = 5
	skuGuildSubscription = 1 << 7
	skuUserSubscription  = 1 << 8
)

func applicationSKUs(ctx context.Context, c *client.Client, id string) ([]applicationSKU, error) {
	var items []applicationSKU
	if err := c.Get(ctx, "/applications/"+id+"/skus", &items); err != nil {
		return nil, err
	}
	if items == nil {
		return nil, fmt.Errorf("missing application SKUs")
	}
	for _, item := range items {
		if item.ApplicationID != id || !validSnowflake(item.ID) {
			return nil, fmt.Errorf("unexpected SKU identity")
		}
	}
	return items, nil
}

func NewApplicationSKUsDataSource() datasource.DataSource {
	columns := map[string]schema.Attribute{
		"id": lookupString("SKU ID."), "application_id": lookupString("Owning application ID."),
		"type": lookupInt("SKU type (2 durable, 3 consumable, 5 subscription, 6 subscription group)."),
		"name": lookupString("Displayed offering name."), "slug": lookupString("Generated URL slug."), "flags": lookupInt("All SKU flags."),
		"available": lookupBool("Whether this offering is available."), "guild_subscription": lookupBool("Whether a subscription applies to a guild."), "user_subscription": lookupBool("Whether a subscription applies to one user."),
	}
	return &lookupDataSource{name: "application_skus", description: "Lists [SKUs](https://docs.discord.com/developers/resources/sku#list-skus) of the bot's application. Use type 5 for subscriptions. Type 6 is an automatically created group.",
		attributes: map[string]schema.Attribute{"application_id": lookupID("application"), "skus": lookupRows("All SKUs including subscription groups.", columns)},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			items, err := applicationSKUs(ctx, c, v.text("application_id"))
			if err != nil {
				return err
			}
			v["skus"], err = lookupList(columns, items, func(a applicationSKU) lookupFields {
				return lookupFields{"id": types.StringValue(a.ID), "application_id": types.StringValue(a.ApplicationID), "type": types.Int64Value(a.Type), "name": types.StringValue(a.Name), "slug": types.StringValue(a.Slug), "flags": types.Int64Value(a.Flags),
					"available": types.BoolValue(a.Flags&4 != 0), "guild_subscription": types.BoolValue(a.Flags&skuGuildSubscription != 0), "user_subscription": types.BoolValue(a.Flags&skuUserSubscription != 0)}
			})
			return err
		}}
}

func NewApplicationActivityInstanceDataSource() datasource.DataSource {
	return &lookupDataSource{name: "application_activity_instance", description: "Looks up one running [application activity instance](https://docs.discord.com/developers/resources/application#get-application-activity-instance). Activity instances and their participants can change between refreshes.",
		attributes: map[string]schema.Attribute{
			"application_id": lookupID("application"), "instance_id": schema.StringAttribute{Required: true, MarkdownDescription: "Opaque activity instance identifier."},
			"launch_id": lookupString("Activity launch ID."), "location_id": lookupString("Activity location identifier."), "location_kind": lookupString("Location kind (`gc` guild channel or `pc` private channel)."),
			"channel_id": lookupString("Channel ID."), "guild_id": lookupString("Guild ID, absent for private channels."),
			"user_ids": schema.SetAttribute{Computed: true, Sensitive: true, ElementType: types.StringType, MarkdownDescription: "IDs of connected users. Stored in state."},
		}, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			id := v.text("instance_id")
			if !validOpaqueSegment(id) {
				return fmt.Errorf("invalid activity instance ID")
			}
			var instance struct {
				ApplicationID string `json:"application_id"`
				InstanceID    string `json:"instance_id"`
				LaunchID      string `json:"launch_id"`
				Location      struct {
					ID        string  `json:"id"`
					Kind      string  `json:"kind"`
					ChannelID string  `json:"channel_id"`
					GuildID   *string `json:"guild_id"`
				} `json:"location"`
				Users []string `json:"users"`
			}
			if err := c.Get(ctx, "/applications/"+v.text("application_id")+"/activity-instances/"+url.PathEscape(id), &instance); err != nil {
				return err
			}
			if instance.InstanceID != id || instance.ApplicationID != v.text("application_id") || !validSnowflake(instance.LaunchID) || !validSnowflake(instance.Location.ChannelID) {
				return fmt.Errorf("invalid activity instance identity")
			}
			v["launch_id"] = types.StringValue(instance.LaunchID)
			v["location_id"] = types.StringValue(instance.Location.ID)
			v["location_kind"] = types.StringValue(instance.Location.Kind)
			v["channel_id"] = types.StringValue(instance.Location.ChannelID)
			v["guild_id"] = types.StringPointerValue(instance.Location.GuildID)
			v["user_ids"] = stringSetValue(instance.Users)
			return nil
		}}
}

package provider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func (view channelView) rows(channels []channelDetails, diags *diag.Diagnostics) (types.List, error) {
	rows := make([]lookupFields, 0, len(channels))
	for _, ch := range channels {
		row, err := ch.fields(view, diags)
		if err != nil {
			return types.List{}, err
		}
		rows = append(rows, row)
	}
	return lookupList(view.columns(), rows, func(row lookupFields) lookupFields { return row })
}

type guildChannelInventory struct {
	channels []channelDetails
}

func (inv *guildChannelInventory) UnmarshalJSON(data []byte) error {
	// Count the objects first so each starts with an invalid type. Zero is
	// GUILD_TEXT. Leave null elements and decoding errors to the usual decoder.
	var objects []*struct{}
	if err := json.Unmarshal(data, &objects); err == nil {
		inv.channels = make([]channelDetails, len(objects))
		for i, obj := range objects {
			if obj != nil {
				inv.channels[i].Type = -1
			}
		}
	}
	return json.Unmarshal(data, &inv.channels)
}

func NewChannelsDataSource() datasource.DataSource {
	return &lookupDataSource{
		name:        "channels",
		description: "Reads [guild channels](https://docs.discord.com/developers/resources/guild#get-guild-channels) visible to the bot. Discord omits inaccessible channels and threads. Grant `VIEW_CHANNEL` before using this inventory to drive `for_each`. Use `discord_active_threads` and `discord_archived_threads` to list threads.",
		attributes:  map[string]schema.Attribute{"server_id": lookupID("guild"), "channels": lookupRows("Visible channels in this guild.", channelViewWithParents.columns())},
		readWithDiagnostics: func(ctx context.Context, c *client.Client, v lookupFields, diags *diag.Diagnostics) error {
			var inventory guildChannelInventory
			if err := c.Get(ctx, guildChannelsPath(v.text("server_id")), &inventory); err != nil {
				return err
			}
			channels := inventory.channels
			if channels == nil {
				return fmt.Errorf("expected a list of guild channels")
			}
			for i := range channels {
				if channels[i].Type < 0 {
					return fmt.Errorf("missing or invalid channel type in Discord response")
				}
				if channels[i].GuildID == nil {
					channels[i].GuildID = v["server_id"].(types.String).ValueStringPointer()
				}
			}
			list, err := channelViewWithParents.rows(channels, diags)
			v["channels"] = list
			return err
		},
	}
}

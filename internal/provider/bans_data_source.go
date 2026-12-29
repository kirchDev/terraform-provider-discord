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

type guildBan struct {
	Reason *string        `json:"reason"`
	User   userAttributes `json:"user"`
}

func banColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"user_id":     lookupString("Banned user ID."),
		"username":    lookupString("Account username."),
		"global_name": lookupString("Global display name."),
		"reason":      lookupString("Recorded reason for the ban, if any."),
	}
}

func banValues(ban guildBan) lookupFields {
	return lookupFields{
		"user_id":     types.StringValue(ban.User.ID),
		"username":    types.StringValue(ban.User.Username),
		"global_name": types.StringPointerValue(ban.User.GlobalName),
		"reason":      types.StringPointerValue(ban.Reason),
	}
}

func NewBansDataSource() datasource.DataSource {
	columns := banColumns()
	return &lookupDataSource{
		name: "bans", description: "Lists all bans in a guild, following pagination. Requires `BAN_MEMBERS` or `VIEW_AUDIT_LOG`. The results are stored in state.",
		attributes: map[string]schema.Attribute{
			"server_id": lookupID("guild"),
			"bans":      lookupRows("Bans in ascending user ID order.", columns),
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			bans, err := listAfter(ctx, c, "/guilds/"+v.text("server_id")+"/bans", 1000, func(b guildBan) string { return b.User.ID })
			if err != nil {
				return err
			}
			v["bans"], err = lookupList(columns, bans, banValues)
			return err
		},
	}
}

func NewGuildBanDataSource() datasource.DataSource {
	columns := banColumns()
	columns["server_id"] = lookupID("guild")
	columns["user_id"] = lookupID("banned user")
	return &lookupDataSource{
		name: "guild_ban", description: "Looks up one guild ban. Requires `BAN_MEMBERS` or `VIEW_AUDIT_LOG`. The user must be banned.", attributes: columns,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var ban guildBan
			if err := c.Get(ctx, banPath(v.text("server_id"), v.text("user_id")), &ban); err != nil {
				return err
			}
			if ban.User.ID != v.text("user_id") {
				return fmt.Errorf("received a different banned user ID")
			}
			maps.Copy(v, banValues(ban))
			return nil
		},
	}
}

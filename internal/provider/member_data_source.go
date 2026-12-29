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

func memberColumns() map[string]schema.Attribute {
	columns := map[string]schema.Attribute{
		"user_id":                      lookupString("User ID."),
		"username":                     lookupString("Account username."),
		"global_name":                  lookupString("Global display name."),
		"bot":                          lookupBool("Whether this account is a bot."),
		"nick":                         lookupString("Guild nickname."),
		"roles":                        schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Assigned role IDs, excluding `@everyone`."},
		"avatar_hash":                  lookupString("Guild-specific avatar hash."),
		"banner_hash":                  lookupString("Guild-specific banner hash."),
		"joined_at":                    lookupString("Time the member joined the guild."),
		"premium_since":                lookupString("Time the member started boosting this guild."),
		"deaf":                         lookupBool("Whether the member is deafened in voice channels."),
		"mute":                         lookupBool("Whether the member is muted in voice channels."),
		"flags":                        lookupInt("Guild member flags."),
		"bypasses_verification":        lookupBool("Whether this member is exempt from guild verification."),
		"pending":                      lookupBool("Whether membership screening is pending."),
		"communication_disabled_until": lookupString("Timeout expiration. A past timestamp or null means no active timeout."),
	}
	addCollectibleColumns(columns)
	return columns
}

func memberValues(m memberAttributes) lookupFields {
	v := lookupFields{
		"user_id":                      types.StringValue(m.User.ID),
		"username":                     types.StringValue(m.User.Username),
		"global_name":                  types.StringPointerValue(m.User.GlobalName),
		"bot":                          types.BoolValue(m.User.Bot),
		"nick":                         types.StringPointerValue(m.Nick),
		"roles":                        stringSetValue(m.Roles),
		"avatar_hash":                  types.StringPointerValue(m.Avatar),
		"banner_hash":                  types.StringPointerValue(m.Banner),
		"joined_at":                    types.StringPointerValue(m.JoinedAt),
		"premium_since":                types.StringPointerValue(m.PremiumSince),
		"deaf":                         types.BoolValue(m.Deaf),
		"mute":                         types.BoolValue(m.Mute),
		"flags":                        types.Int64Value(m.Flags),
		"bypasses_verification":        types.BoolValue(m.Flags&memberFlagBypassesVerification != 0),
		"pending":                      types.BoolPointerValue(m.Pending),
		"communication_disabled_until": types.StringPointerValue(m.CommunicationDisabledUntil),
	}
	addCollectibleValues(v, m.Decoration, m.Collectibles)
	return v
}

func NewMemberDataSource() datasource.DataSource {
	columns := memberColumns()
	columns["server_id"] = lookupID("guild")
	columns["user_id"] = lookupID("user")
	return &lookupDataSource{
		name: "member", description: "Fetches one guild member by user ID. Avatar and banner hashes refer to the guild profile.", attributes: columns,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var m memberAttributes
			if err := c.Get(ctx, memberPath(v.text("server_id"), v.text("user_id")), &m); err != nil {
				return err
			}
			if m.User.ID != v.text("user_id") {
				return fmt.Errorf("received a different guild member ID")
			}
			maps.Copy(v, memberValues(m))
			return nil
		},
	}
}

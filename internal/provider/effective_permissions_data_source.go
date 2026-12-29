package provider

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func NewGuildMemberPermissionsDataSource() datasource.DataSource {
	return permissionsLookup("guild", "member")
}

func NewGuildRolePermissionsDataSource() datasource.DataSource {
	return permissionsLookup("guild", "role")
}

func NewChannelMemberPermissionsDataSource() datasource.DataSource {
	return permissionsLookup("channel", "member")
}

func NewChannelRolePermissionsDataSource() datasource.DataSource {
	return permissionsLookup("channel", "role")
}

func permissionsLookup(scope, subject string) datasource.DataSource {
	containerID, targetID := "server_id", "user_id"
	description := "Reads the member's " + scope + " permissions, including assigned roles and `@everyone`."
	if subject == "role" {
		targetID = "role_id"
		description = "Reads the " + scope + " permissions of the selected role together with `@everyone`. Excludes other roles and member-specific overrides."
	}
	attributes := map[string]schema.Attribute{
		targetID:      lookupID(subject),
		"permissions": schema.StringAttribute{Computed: true, MarkdownDescription: "Decimal permission bitfield computed by Discord."},
		"keys":        schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Permission keys from `discord_permission`. Unknown bits are named `unknown_<n>`."},
	}
	if scope == "channel" {
		containerID = "channel_id"
		description += " Includes channel overwrites. Threads inherit their parent's overwrites. Requires `VIEW_CHANNEL` and, for voice and stage channels, `CONNECT`."
		attributes["implicit"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Apply implicit masking when the target lacks `VIEW_CHANNEL` or voice/stage `CONNECT`. Discord defaults to true and skips masking for bots."}
	}
	attributes[containerID] = lookupID(scope)
	return &lookupDataSource{
		name:        scope + "_" + subject + "_permissions",
		description: description,
		attributes:  attributes,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			route := "/" + scope + "s/" + v.text(containerID) + "/permissions/" + subject + "/" + v.text(targetID)
			if implicit := v["implicit"]; known(implicit) {
				route += "?implicit=" + strconv.FormatBool(implicit.(types.Bool).ValueBool())
			}
			var response struct {
				Permissions string `json:"permissions"`
			}
			if err := c.Get(ctx, route, &response); err != nil {
				return err
			}
			if response.Permissions == "" {
				return fmt.Errorf("response omitted the permissions bitfield")
			}
			bits, err := parseBits(response.Permissions)
			if err != nil {
				return err
			}
			v["permissions"] = types.StringValue(response.Permissions)
			v["keys"] = keySet(bits)
			return nil
		},
	}
}

func NewRoleMemberCountsDataSource() datasource.DataSource {
	return &lookupDataSource{
		name:        "role_member_counts",
		description: "Reads the number of guild members per role. Discord excludes `@everyone`.",
		attributes: map[string]schema.Attribute{
			"server_id": lookupID("guild"),
			"counts":    schema.MapAttribute{Computed: true, ElementType: types.Int64Type, MarkdownDescription: "Member counts keyed by role ID."},
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var counts map[string]int64
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/roles/member-counts", &counts); err != nil {
				return err
			}
			if counts == nil {
				return fmt.Errorf("response omitted the role member counts")
			}
			result, diags := types.MapValueFrom(ctx, types.Int64Type, counts)
			if diags.HasError() {
				return fmt.Errorf("decoding role member counts: %v", diags.Errors())
			}
			v["counts"] = result
			return nil
		},
	}
}

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func NewLobbyDataSource() datasource.DataSource {
	metadata := schema.MapAttribute{Computed: true, Sensitive: true, ElementType: types.StringType, MarkdownDescription: "Metadata when include_metadata is enabled."}
	columns := map[string]schema.Attribute{
		"user_id": lookupString("Lobby member's user ID."), "flags": lookupInt("Lobby member flags, if present."),
		"can_link_lobby":  lookupBool("Whether this user may link a text channel, if reported."),
		"additional_name": lookupString("Additional display name, if metadata is requested."), "metadata": metadata,
	}
	members := lookupRows("Members when `include_members` is enabled. Membership persists across client disconnects until removal or lobby expiry.", columns)
	members.Sensitive = true
	return &lookupDataSource{name: "lobby", description: "Reads a [lobby](https://docs.discord.com/developers/resources/lobby#get-lobby) owned by the bot's application. Keep the state containing member IDs and any optional metadata private.",
		attributes: map[string]schema.Attribute{
			"lobby_id": lookupID("lobby"), "application_id": lookupString("Owning application ID."),
			"linked_channel_id": lookupString("Linked guild channel ID, if present."), "flags": lookupInt("Lobby flags, when included by the API."),
			"include_override_event_webhooks_url": schema.BoolAttribute{Optional: true, MarkdownDescription: "Store the sensitive lobby event webhook override in state if Discord returns it. Defaults to false."},
			lobbyWebhookKey:                       schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Lobby event webhook override from the [v10 OpenAPI](https://github.com/discord/discord-api-spec#spec-conventions), when requested and reported. The URL can contain private credentials. Secure the state and any saved plans."},
			"include_members":                     schema.BoolAttribute{Optional: true, MarkdownDescription: "Store member IDs and flags in state. Defaults to false."},
			"include_metadata":                    schema.BoolAttribute{Optional: true, MarkdownDescription: "Store lobby metadata and, with `include_members`, member metadata and additional names. Defaults to false."},
			"metadata":                            metadata, "members": members,
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			l, err := readLobby(ctx, c, v.text("lobby_id"), types.StringNull())
			if err != nil {
				return err
			}
			v["application_id"] = types.StringValue(l.ApplicationID)
			v["linked_channel_id"] = l.linkedID()
			v["flags"] = types.Int64PointerValue(l.Flags)
			if v["include_override_event_webhooks_url"].(types.Bool).ValueBool() {
				value, _, err := l.webhook()
				if err != nil {
					return err
				}
				v[lobbyWebhookKey] = value
			}
			include := v["include_metadata"].(types.Bool).ValueBool()
			if include {
				v["metadata"] = lobbyMetadataValue(l.Metadata)
			}
			if !v["include_members"].(types.Bool).ValueBool() {
				return nil
			}
			v["members"], err = lookupList(columns, l.Members, func(member lobbyMemberWire) lookupFields {
				item := lookupFields{"user_id": types.StringValue(member.ID), "flags": types.Int64PointerValue(member.Flags), "can_link_lobby": lobbyCanLink(member.Flags), "additional_name": types.StringNull(), "metadata": types.MapNull(types.StringType)}
				if include {
					item["additional_name"] = types.StringPointerValue(member.Name)
					item["metadata"] = lobbyMetadataValue(member.Metadata)
				}
				return item
			})
			return err
		}}
}

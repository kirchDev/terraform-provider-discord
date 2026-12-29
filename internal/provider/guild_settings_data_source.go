package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func NewWelcomeScreenDataSource() datasource.DataSource {
	return &lookupDataSource{
		name: "welcome_screen", description: "Reads a guild's welcome screen and checks the `WELCOME_SCREEN_ENABLED` guild feature. A disabled screen requires `MANAGE_GUILD`.",
		attributes: map[string]schema.Attribute{
			"server_id":   lookupID("guild"),
			"enabled":     lookupBool("Whether the welcome screen is enabled."),
			"description": lookupString("Welcome screen description."),
			"welcome_channels": lookupRows("Featured channels.", map[string]schema.Attribute{
				"channel_id":  lookupString("Channel ID."),
				"description": lookupString("Description shown to new members."),
				"emoji_id":    lookupString("Custom emoji ID."),
				"emoji_name":  lookupString("Unicode emoji or custom emoji name."),
			}),
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			r := welcomeScreenResource{client: c}
			m := welcomeScreenResourceModel{ServerID: v["server_id"].(types.String)}
			if err := r.readInto(ctx, &m); err != nil {
				return err
			}
			v["enabled"] = m.Enabled
			v["description"] = m.Description
			v["welcome_channels"] = m.WelcomeChannels
			return nil
		},
	}
}

func NewServerOnboardingDataSource() datasource.DataSource {
	optionColumns := map[string]schema.Attribute{
		"id":             lookupString("Option ID."),
		"title":          lookupString("Option title."),
		"description":    lookupString("Option description."),
		"emoji_id":       lookupString("Custom emoji ID."),
		"emoji_name":     lookupString("Unicode emoji or custom emoji name."),
		"emoji_animated": lookupBool("Whether the emoji is animated."),
		"channel_ids":    schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "IDs of assigned channels."},
		"role_ids":       schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "IDs of assigned roles."},
	}
	promptColumns := map[string]schema.Attribute{
		"id":            lookupString("Prompt ID."),
		"type":          lookupInt("Prompt type."),
		"title":         lookupString("Prompt title."),
		"single_select": lookupBool("Whether only one option can be selected."),
		"required":      lookupBool("Whether an answer is required."),
		"in_onboarding": lookupBool("Whether the prompt is in the onboarding flow."),
		"options":       lookupRows("Choices in display order.", optionColumns),
	}
	return &lookupDataSource{
		name: "server_onboarding", description: "Reads guild onboarding settings, including Discord's prompt and option IDs. Resource configuration keys exist only in the resource state.",
		attributes: map[string]schema.Attribute{
			"server_id":           lookupID("guild"),
			"enabled":             lookupBool("Whether onboarding is enabled."),
			"mode":                lookupInt("Onboarding mode (0 default, 1 advanced)."),
			"default_channel_ids": schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Default channel IDs."},
			"prompts":             lookupRows("Onboarding prompts in display order.", promptColumns),
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var settings onboardingWire
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/onboarding", &settings); err != nil {
				return err
			}
			v["enabled"] = types.BoolValue(settings.Enabled)
			v["mode"] = types.Int64Value(settings.Mode)
			v["default_channel_ids"] = stringSetValue(settings.DefaultChannelIDs)
			prompts := make([]lookupFields, 0, len(settings.Prompts))
			for _, p := range settings.Prompts {
				options, err := lookupList(optionColumns, p.Options, func(o onboardingOptionWire) lookupFields {
					emoji := onboardingEmojiWire{}
					if o.Emoji != nil {
						emoji = *o.Emoji
					}
					return lookupFields{
						"id": types.StringValue(o.ID), "title": types.StringValue(o.Title), "description": types.StringPointerValue(o.Description),
						"emoji_id": nullIfEmpty(emoji.ID), "emoji_name": nullIfEmpty(emoji.Name), "emoji_animated": types.BoolValue(emoji.Animated),
						"channel_ids": stringSetValue(o.ChannelIDs), "role_ids": stringSetValue(o.RoleIDs),
					}
				})
				if err != nil {
					return err
				}
				prompts = append(prompts, lookupFields{
					"id": types.StringValue(p.ID), "type": types.Int64Value(p.Type), "title": types.StringValue(p.Title),
					"single_select": types.BoolValue(p.SingleSelect), "required": types.BoolValue(p.Required),
					"in_onboarding": types.BoolValue(p.InOnboarding), "options": options,
				})
			}
			list, err := lookupList(promptColumns, prompts, func(row lookupFields) lookupFields { return row })
			v["prompts"] = list
			return err
		},
	}
}

type guildIntegration struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Type              string  `json:"type"`
	Enabled           bool    `json:"enabled"`
	Syncing           *bool   `json:"syncing"`
	RoleID            *string `json:"role_id"`
	EnableEmoticons   *bool   `json:"enable_emoticons"`
	ExpireBehavior    *int64  `json:"expire_behavior"`
	ExpireGracePeriod *int64  `json:"expire_grace_period"`
	SyncedAt          *string `json:"synced_at"`
	SubscriberCount   *int64  `json:"subscriber_count"`
	Revoked           *bool   `json:"revoked"`
	User              struct {
		ID *string `json:"id"`
	} `json:"user"`
	Account struct {
		ID   *string `json:"id"`
		Name *string `json:"name"`
	} `json:"account"`
	Application struct {
		ID   *string `json:"id"`
		Name *string `json:"name"`
	} `json:"application"`
	Scopes []string `json:"scopes"`
}

func NewGuildIntegrationsDataSource() datasource.DataSource {
	columns := map[string]schema.Attribute{
		"id":                  lookupString("Integration ID."),
		"name":                lookupString("Integration name."),
		"type":                lookupString("Type of service."),
		"enabled":             lookupBool("Whether the integration is enabled."),
		"syncing":             lookupBool("Whether the integration is syncing."),
		"role_id":             lookupString("Subscriber role ID."),
		"enable_emoticons":    lookupBool("Whether emoticons are synchronized."),
		"expire_behavior":     lookupInt("Expired subscriber behavior."),
		"expire_grace_period": lookupInt("Grace period in days."),
		"user_id":             lookupString("Associated Discord user ID, if any."),
		"account_id":          lookupString("Linked service account ID."),
		"account_name":        lookupString("Linked service account name."),
		"application_id":      lookupString("Discord application ID."),
		"application_name":    lookupString("Discord application name."),
		"synced_at":           lookupString("Last synchronization time."),
		"subscriber_count":    lookupInt("Number of subscribers."),
		"revoked":             lookupBool("Whether access was revoked."),
		"scopes":              schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Authorized OAuth2 scopes."},
	}
	return &lookupDataSource{
		name: "guild_integrations", description: "Lists the integrations visible to the bot. Requires `MANAGE_GUILD`. Discord returns at most 50 integrations and offers no pagination for this route.",
		attributes: map[string]schema.Attribute{"server_id": lookupID("guild"), "integrations": lookupRows("Guild integrations.", columns)},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var integrations []guildIntegration
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/integrations", &integrations); err != nil {
				return err
			}
			list, err := lookupList(columns, integrations, func(i guildIntegration) lookupFields {
				return lookupFields{
					"id": types.StringValue(i.ID), "name": types.StringValue(i.Name), "type": types.StringValue(i.Type),
					"enabled": types.BoolValue(i.Enabled), "syncing": types.BoolPointerValue(i.Syncing), "role_id": types.StringPointerValue(i.RoleID),
					"enable_emoticons": types.BoolPointerValue(i.EnableEmoticons), "expire_behavior": types.Int64PointerValue(i.ExpireBehavior),
					"expire_grace_period": types.Int64PointerValue(i.ExpireGracePeriod), "user_id": types.StringPointerValue(i.User.ID),
					"account_id": types.StringPointerValue(i.Account.ID), "account_name": types.StringPointerValue(i.Account.Name),
					"application_id": types.StringPointerValue(i.Application.ID), "application_name": types.StringPointerValue(i.Application.Name),
					"synced_at": types.StringPointerValue(i.SyncedAt), "subscriber_count": types.Int64PointerValue(i.SubscriberCount),
					"revoked": types.BoolPointerValue(i.Revoked), "scopes": stringSetValue(i.Scopes),
				}
			})
			v["integrations"] = list
			return err
		},
	}
}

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

func autoModColumns() map[string]schema.Attribute {
	stringSet := func(description string) schema.SetAttribute {
		return schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: description}
	}
	return map[string]schema.Attribute{
		"id":                              lookupString("Rule ID."),
		"name":                            lookupString("Rule name."),
		"creator_id":                      lookupString("User ID of the rule creator."),
		"enabled":                         lookupBool("Whether the rule is enabled."),
		"event_type":                      lookupInt("Event type (1 message, 2 member update)."),
		"trigger_type":                    lookupInt("Trigger type (1 keyword, 3 spam, 4 preset, 5 mentions, 6 member profile)."),
		"keyword_filter":                  stringSet("Keywords matched by the rule."),
		"regex_patterns":                  stringSet("Regular expressions matched by the rule."),
		"allow_list":                      stringSet("Keywords exempted by the rule."),
		"presets":                         schema.SetAttribute{Computed: true, ElementType: types.Int64Type, MarkdownDescription: "Preset IDs."},
		"mention_total_limit":             lookupInt("Allowed unique mentions per message."),
		"mention_raid_protection_enabled": lookupBool("Whether mention raid detection is enabled."),
		"exempt_roles":                    stringSet("Exempt role IDs."),
		"exempt_channels":                 stringSet("Exempt channel IDs."),
		"actions": lookupRows("Actions taken when the rule matches.", map[string]schema.Attribute{
			"type":             lookupInt("Action type."),
			"channel_id":       lookupString("Alert channel ID."),
			"duration_seconds": lookupInt("Timeout duration in seconds."),
			"custom_message":   lookupString("Explanation displayed to the member."),
		}),
	}
}

func autoModValues(m autoModerationRuleResourceModel) lookupFields {
	return lookupFields{
		"id": m.ID, "name": m.Name, "creator_id": m.CreatorID, "enabled": m.Enabled,
		"event_type": m.EventType, "trigger_type": m.TriggerType, "keyword_filter": m.KeywordFilter,
		"regex_patterns": m.RegexPatterns, "allow_list": m.AllowList, "presets": m.Presets,
		"mention_total_limit": m.MentionTotalLimit, "mention_raid_protection_enabled": m.MentionRaidProtectionEnabled,
		"exempt_roles": m.ExemptRoles, "exempt_channels": m.ExemptChannels, "actions": m.Actions,
	}
}

func NewAutoModerationRuleDataSource() datasource.DataSource {
	columns := autoModColumns()
	columns["server_id"] = lookupID("guild")
	columns["rule_id"] = lookupID("AutoMod rule")
	return &lookupDataSource{
		name: "auto_moderation_rule", description: "Fetches one AutoMod rule. Requires `MANAGE_GUILD`.", attributes: columns,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var rule automodRuleWire
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/auto-moderation/rules/"+v.text("rule_id"), &rule); err != nil {
				return err
			}
			if v.text("rule_id") != rule.ID || v.text("server_id") != rule.GuildID {
				return fmt.Errorf("received a different AutoMod rule")
			}
			var m autoModerationRuleResourceModel
			if err := rule.state(ctx, &m); err != nil {
				return err
			}
			maps.Copy(v, autoModValues(m))
			return nil
		},
	}
}

func NewAutoModerationRulesDataSource() datasource.DataSource {
	columns := autoModColumns()
	return &lookupDataSource{
		name: "auto_moderation_rules", description: "Lists the guild's AutoMod rules. Requires `MANAGE_GUILD`.",
		attributes: map[string]schema.Attribute{"server_id": lookupID("guild"), "rules": lookupRows("AutoMod rules in this guild.", columns)},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var rules []automodRuleWire
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/auto-moderation/rules", &rules); err != nil {
				return err
			}
			models := make([]autoModerationRuleResourceModel, len(rules))
			for i, rule := range rules {
				if err := rule.state(ctx, &models[i]); err != nil {
					return err
				}
			}
			list, err := lookupList(columns, models, autoModValues)
			v["rules"] = list
			return err
		},
	}
}

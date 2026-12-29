package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func NewGatewayDataSource() datasource.DataSource {
	return &lookupDataSource{name: "gateway", description: "Reads [Gateway discovery information](https://docs.discord.com/developers/events/gateway#get-gateway-bot) for sizing a deployment. It does not start a Gateway session.",
		attributes: map[string]schema.Attribute{
			"public": schema.BoolAttribute{Optional: true, MarkdownDescription: "Use the public endpoint for the URL only. Bot-specific values will be null."},
			"url":    lookupString("Gateway WebSocket URL."), "shards": lookupInt("Recommended shard count for this bot."),
			"session_start_total": lookupInt("Session starts allowed within the current window."), "session_start_remaining": lookupInt("Session starts left in the current window."),
			"reset_after_ms": lookupInt("Milliseconds until the session start limit resets."), "max_concurrency": lookupInt("Maximum Identify requests per five seconds."),
		}, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var gateway struct {
				URL    string `json:"url"`
				Shards *int64 `json:"shards"`
				Limits struct {
					Total          *int64 `json:"total"`
					Remaining      *int64 `json:"remaining"`
					ResetAfter     *int64 `json:"reset_after"`
					MaxConcurrency *int64 `json:"max_concurrency"`
				} `json:"session_start_limit"`
			}
			route := "/gateway/bot"
			public := v["public"].(types.Bool).ValueBool()
			if public {
				route = "/gateway"
			}
			if err := c.Get(ctx, route, &gateway); err != nil {
				return err
			}
			if gateway.URL == "" || !public && (gateway.Shards == nil || gateway.Limits.Total == nil || gateway.Limits.Remaining == nil || gateway.Limits.ResetAfter == nil || gateway.Limits.MaxConcurrency == nil) {
				return fmt.Errorf("incomplete Gateway discovery response")
			}
			v["url"] = types.StringValue(gateway.URL)
			v["shards"] = types.Int64PointerValue(gateway.Shards)
			v["session_start_total"] = types.Int64PointerValue(gateway.Limits.Total)
			v["session_start_remaining"] = types.Int64PointerValue(gateway.Limits.Remaining)
			v["reset_after_ms"] = types.Int64PointerValue(gateway.Limits.ResetAfter)
			v["max_concurrency"] = types.Int64PointerValue(gateway.Limits.MaxConcurrency)
			return nil
		}}
}

func NewGuildPruneCountDataSource() datasource.DataSource {
	return &lookupDataSource{name: "guild_prune_count", description: "Reads Discord's [inactivity estimate](https://docs.discord.com/developers/resources/guild#get-guild-prune-count) without removing members. Requires MANAGE_GUILD and KICK_MEMBERS, or ADMINISTRATOR in guilds with PRUNE_REQUIRES_ADMIN.",
		attributes: map[string]schema.Attribute{
			"server_id":     lookupID("guild"),
			"days":          optionalLookupNumber("Number of inactive days, from 1 to 30. Discord defaults to 7.", 1, 30),
			"include_roles": schema.SetAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Also include inactive members whose roles are a subset of these role IDs."},
			"pruned":        lookupInt("Number of members that would be removed. This data source never starts a prune."),
		}, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			query := queryFields(v, "days")
			roles, _, err := strSet(ctx, v["include_roles"].(types.Set))
			if err != nil {
				return err
			}
			for _, id := range roles {
				if !validSnowflake(id) {
					return fmt.Errorf("invalid role ID in include_roles")
				}
			}
			if len(roles) > 0 {
				slices.Sort(roles)
				query.Set("include_roles", strings.Join(roles, ","))
			}
			var result struct {
				Pruned *int64 `json:"pruned"`
			}
			if err := c.Get(ctx, withQuery("/guilds/"+v.text("server_id")+"/prune", query), &result); err != nil {
				return err
			}
			if result.Pruned == nil {
				return fmt.Errorf("missing guild prune count")
			}
			v["pruned"] = types.Int64PointerValue(result.Pruned)
			return nil
		}}
}

type auditEntry struct {
	ID      string  `json:"id"`
	Actor   *string `json:"user_id"`
	Target  *string `json:"target_id"`
	Action  int64   `json:"action_type"`
	Reason  *string `json:"reason"`
	Changes []struct {
		Key string `json:"key"`
	} `json:"changes"`
}

func NewGuildAuditLogDataSource() datasource.DataSource {
	columns := map[string]schema.Attribute{
		"id": lookupString("Audit entry ID."), "user_id": lookupString("Actor ID, when available."), "target_id": lookupString("Affected object ID, when applicable."),
		"action_type": lookupInt("Audit event type."), "change_keys": schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Names of changed properties. Old and new values are not stored."},
		"reason": schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Audit reason if requested and visible."},
	}
	attrs := map[string]schema.Attribute{
		"server_id":       lookupID("guild"),
		"user_id":         optionalLookupID("Filter by acting user or application ID."),
		"target_id":       optionalLookupID("Filter by affected object ID. Only the [v10 OpenAPI](https://github.com/discord/discord-api-spec#spec-conventions) defines this query parameter. The read fails if any entry has a different or missing target."),
		"action_type":     schema.Int64Attribute{Optional: true, MarkdownDescription: "Filter by audit event number."},
		"before":          optionalLookupID("Fetch newer-first entries below this entry ID."),
		"after":           schema.StringAttribute{Optional: true, MarkdownDescription: "Fetch older-first entries above this ID. Use `0` to start at the oldest available entry."},
		"limit":           optionalLookupNumber("Window size, 1–100. Discord defaults to 50.", 1, 100),
		"include_reasons": schema.BoolAttribute{Optional: true, MarkdownDescription: "Store sensitive, free-form audit reasons in state. Disabled by default."},
		"entries":         lookupRows("Matching audit entries in server order.", columns),
	}
	for name, description := range map[string]string{
		"application_command_ids": "Application commands", "auto_moderation_rule_ids": "AutoMod rules", "scheduled_event_ids": "Scheduled events", "integration_ids": "Integrations", "thread_ids": "Threads", "user_ids": "Users", "webhook_ids": "Webhooks",
	} {
		attrs[name] = schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: description + " referenced by this window, as IDs only."}
	}
	return &lookupDataSource{name: "guild_audit_log", description: "Reads one filtered window of the [guild audit log](https://docs.discord.com/developers/resources/audit-log#get-guild-audit-log). Requires VIEW_AUDIT_LOG. Entries expire after 45 days. Before and after are mutually exclusive.", attributes: attrs,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			if id := v["target_id"]; id != nil && (id.IsUnknown() || known(id) && !validSnowflake(v.text("target_id"))) {
				return fmt.Errorf("target_id must be a known Discord snowflake before reading the audit log")
			}
			query := queryFields(v, "user_id", "target_id", "action_type", "before", "after", "limit")
			if query.Has("before") && query.Has("after") {
				return fmt.Errorf("choose either before or after")
			}
			if after := v.text("after"); known(v["after"]) && after != "0" && !validSnowflake(after) {
				return fmt.Errorf("after must be an audit entry ID or 0")
			}
			var result struct {
				Entries      []auditEntry   `json:"audit_log_entries"`
				Commands     []guildAssetID `json:"application_commands"`
				Rules        []guildAssetID `json:"auto_moderation_rules"`
				Events       []guildAssetID `json:"guild_scheduled_events"`
				Integrations []guildAssetID `json:"integrations"`
				Threads      []guildAssetID `json:"threads"`
				Users        []guildAssetID `json:"users"`
				Webhooks     []guildAssetID `json:"webhooks"`
			}
			if err := c.Get(ctx, withQuery("/guilds/"+v.text("server_id")+"/audit-logs", query), &result); err != nil {
				return err
			}
			if result.Entries == nil {
				return fmt.Errorf("missing guild audit entries")
			}
			// Filtering locally could return a truncated window and unrelated
			// users or webhooks. Reject the entire response before projection.
			if target := query.Get("target_id"); target != "" {
				for _, entry := range result.Entries {
					if entry.Target == nil || *entry.Target != target {
						return fmt.Errorf("audit log entry did not confirm the requested target_id. Discord may have ignored this OpenAPI filter")
					}
				}
			}
			v["application_command_ids"] = assetIDs(result.Commands)
			v["auto_moderation_rule_ids"] = assetIDs(result.Rules)
			v["scheduled_event_ids"] = assetIDs(result.Events)
			v["integration_ids"] = assetIDs(result.Integrations)
			v["thread_ids"] = assetIDs(result.Threads)
			v["user_ids"] = assetIDs(result.Users)
			v["webhook_ids"] = assetIDs(result.Webhooks)
			include := v["include_reasons"].(types.Bool).ValueBool()
			var err error
			v["entries"], err = lookupList(columns, result.Entries, func(a auditEntry) lookupFields {
				keys := make([]string, 0, len(a.Changes))
				for _, change := range a.Changes {
					keys = append(keys, change.Key)
				}
				reason := types.StringNull()
				if include {
					reason = types.StringPointerValue(a.Reason)
				}
				return lookupFields{"id": types.StringValue(a.ID), "user_id": types.StringPointerValue(a.Actor), "target_id": types.StringPointerValue(a.Target), "action_type": types.Int64Value(a.Action), "change_keys": stringSetValue(keys), "reason": reason}
			})
			return err
		}}
}

package provider

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

const guildSpecURL = "https://github.com/discord/discord-api-spec/blob/main/specs/openapi.json"

type guildGuideItem struct {
	ChannelID   string  `json:"channel_id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Icon        *string `json:"icon"`
	Action      *int64  `json:"action_type"`
	Emoji       struct {
		ID       *string `json:"id"`
		Name     *string `json:"name"`
		Animated *bool   `json:"animated"`
	} `json:"emoji"`
}

func guideItemColumns(actions bool) map[string]schema.Attribute {
	cols := map[string]schema.Attribute{
		"channel_id": lookupString("Associated channel ID."), "title": lookupString("Displayed title."), "description": lookupString("Displayed description."),
		"icon": lookupString("Icon identifier."), "emoji_id": lookupString("Custom emoji ID."), "emoji_name": lookupString("Emoji name."), "emoji_animated": lookupBool("Whether the emoji is animated."),
	}
	if actions {
		cols["action_type"] = lookupInt("New member action (0 view, 1 talk).")
	}
	return cols
}

func guideValues(item guildGuideItem) lookupFields {
	return lookupFields{"channel_id": types.StringValue(item.ChannelID), "title": types.StringValue(item.Title), "description": types.StringValue(item.Description),
		"icon": types.StringPointerValue(item.Icon), "emoji_id": types.StringPointerValue(item.Emoji.ID), "emoji_name": types.StringPointerValue(item.Emoji.Name), "emoji_animated": types.BoolPointerValue(item.Emoji.Animated)}
}

func NewGuildHomeSettingsDataSource() datasource.DataSource {
	actions, channels := guideItemColumns(true), guideItemColumns(false)
	return &lookupDataSource{name: "guild_home_settings", description: "Reads the server guide for new members, including actions and resource channels. The read-only `new-member-welcome` endpoint is defined in [Discord's v10 OpenAPI specification](" + guildSpecURL + "). This is separate from the welcome screen and onboarding prompts.",
		attributes: map[string]schema.Attribute{
			"server_id": lookupID("guild"),
			"enabled":   lookupBool("Whether the guild guide is enabled."), "welcome_message": lookupString("New member welcome text, if configured."),
			"welcome_author_ids": schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Welcome message authors."},
			"new_member_actions": lookupRows("Suggested actions for new members.", actions), "resource_channels": lookupRows("Guild guide resources.", channels),
		}, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var guide struct {
				GuildID string `json:"guild_id"`
				Enabled *bool  `json:"enabled"`
				Welcome struct {
					Authors []string `json:"author_ids"`
					Text    *string  `json:"message"`
				} `json:"welcome_message"`
				Actions  []guildGuideItem `json:"new_member_actions"`
				Channels []guildGuideItem `json:"resource_channels"`
			}
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/new-member-welcome", &guide); err != nil {
				return err
			}
			if guide.GuildID != v.text("server_id") || guide.Enabled == nil || guide.Actions == nil || guide.Channels == nil {
				return fmt.Errorf("incomplete or unexpected guild home settings")
			}
			v["enabled"] = types.BoolPointerValue(guide.Enabled)
			v["welcome_message"] = types.StringPointerValue(guide.Welcome.Text)
			v["welcome_author_ids"] = stringSetValue(guide.Welcome.Authors)
			var err error
			v["new_member_actions"], err = lookupList(actions, guide.Actions, func(item guildGuideItem) lookupFields {
				values := guideValues(item)
				values["action_type"] = types.Int64PointerValue(item.Action)
				return values
			})
			if err != nil {
				return err
			}
			v["resource_channels"], err = lookupList(channels, guide.Channels, guideValues)
			return err
		}}
}

type joinRequest struct {
	ID       string  `json:"id"`
	GuildID  string  `json:"guild_id"`
	UserID   string  `json:"user_id"`
	Status   *string `json:"application_status"`
	Created  string  `json:"created_at"`
	Reviewed *string `json:"reviewed_at"`
	Reviewer struct {
		ID *string `json:"id"`
	} `json:"actioned_by_user"`
}

func NewGuildJoinRequestsDataSource() datasource.DataSource {
	columns := map[string]schema.Attribute{
		"id": lookupString("Request ID."), "user_id": lookupString("Applicant ID."), "application_status": lookupString("Request status."),
		"created_at": lookupString("Submission timestamp."), "reviewed_at": lookupString("Review timestamp, when available."), "reviewer_id": lookupString("ID of the reviewing user, if available."),
	}
	rows := lookupRows("Request metadata. IDs remain in state. Form responses, user profiles and free-form reasons are omitted.", columns)
	rows.Sensitive = true
	return &lookupDataSource{name: "guild_join_requests", description: "Reads one window of [guild join requests](" + guildSpecURL + ") visible to the bot. This v10 OpenAPI endpoint is read-only in the provider. It does not approve or reject applicants.",
		attributes: map[string]schema.Attribute{
			"server_id": lookupID("guild"), "status": schema.StringAttribute{Optional: true, MarkdownDescription: "Filter by STARTED, SUBMITTED (default), APPROVED or REJECTED."},
			"before": optionalLookupID("Get requests before this ID."), "after": optionalLookupID("Get requests after this ID."),
			"limit": optionalLookupNumber("Maximum entries to return, 1–100.", 1, 100),
			"total": lookupInt("Total request count, when reported."), "requests": rows,
		}, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			params := queryFields(v, "status", "limit", "before", "after")
			if params.Has("status") && !slices.Contains([]string{"STARTED", "SUBMITTED", "REJECTED", "APPROVED"}, params.Get("status")) {
				return fmt.Errorf("invalid application status")
			}
			var result struct {
				Total    *int64        `json:"total"`
				Requests []joinRequest `json:"guild_join_requests"`
			}
			if err := c.Get(ctx, withQuery("/guilds/"+v.text("server_id")+"/requests", params), &result); err != nil {
				return err
			}
			if result.Requests == nil {
				return fmt.Errorf("missing guild join requests")
			}
			for _, row := range result.Requests {
				if row.GuildID != v.text("server_id") || !validSnowflake(row.ID) || !validSnowflake(row.UserID) {
					return fmt.Errorf("unexpected join request identity")
				}
			}
			v["total"] = types.Int64PointerValue(result.Total)
			var err error
			v["requests"], err = lookupList(columns, result.Requests, func(r joinRequest) lookupFields {
				return lookupFields{"id": types.StringValue(r.ID), "user_id": types.StringValue(r.UserID), "application_status": types.StringPointerValue(r.Status), "created_at": types.StringValue(r.Created), "reviewed_at": types.StringPointerValue(r.Reviewed), "reviewer_id": types.StringPointerValue(r.Reviewer.ID)}
			})
			return err
		}}
}

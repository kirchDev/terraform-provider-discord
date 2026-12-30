package provider

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func assetIDs(assets []guildAssetID) types.Set {
	ids := make([]string, 0, len(assets))
	for _, item := range assets {
		ids = append(ids, item.ID)
	}
	return stringSetValue(ids)
}

func NewGuildPreviewDataSource() datasource.DataSource {
	return &lookupDataSource{
		name:        "guild_preview",
		description: "Reads a guild preview. A bot outside the guild can only preview a discoverable guild.",
		attributes: map[string]schema.Attribute{
			"server_id":                  lookupID("guild"),
			"name":                       lookupString("Guild name."),
			"description":                lookupString("Guild description."),
			"icon_hash":                  lookupString("Guild icon hash."),
			"splash_hash":                lookupString("Invite splash hash."),
			"discovery_splash_hash":      lookupString("Discovery splash hash."),
			"features":                   schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Enabled features."},
			"emoji_ids":                  schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Custom emoji IDs."},
			"sticker_ids":                schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Custom sticker IDs."},
			"approximate_member_count":   lookupInt("Approximate member count."),
			"approximate_presence_count": lookupInt("Approximate number of online members."),
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var g guildAttributes
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/preview", &g); err != nil {
				return err
			}
			if g.ID != v.text("server_id") {
				return fmt.Errorf("received a different guild ID")
			}
			v["name"] = types.StringValue(g.Name)
			v["description"] = types.StringPointerValue(g.Description)
			v["icon_hash"] = types.StringPointerValue(g.Icon)
			v["splash_hash"] = types.StringPointerValue(g.Splash)
			v["discovery_splash_hash"] = types.StringPointerValue(g.DiscoverySplash)
			v["features"] = stringSetValue(g.Features)
			v["emoji_ids"] = assetIDs(g.Emojis)
			v["sticker_ids"] = assetIDs(g.Stickers)
			v["approximate_member_count"] = types.Int64PointerValue(g.ApproximateMemberCount)
			v["approximate_presence_count"] = types.Int64PointerValue(g.ApproximatePresenceCount)
			return nil
		},
	}
}

type partialGuild struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Icon          *string  `json:"icon"`
	Banner        *string  `json:"banner"`
	Owner         bool     `json:"owner"`
	Permissions   string   `json:"permissions"`
	Features      []string `json:"features"`
	MemberCount   *int64   `json:"approximate_member_count"`
	PresenceCount *int64   `json:"approximate_presence_count"`
}

func NewServersDataSource() datasource.DataSource {
	columns := map[string]schema.Attribute{
		"id":                         lookupString("Guild ID."),
		"name":                       lookupString("Guild name."),
		"icon_hash":                  lookupString("Guild icon hash."),
		"banner_hash":                lookupString("Guild banner hash."),
		"owner":                      lookupBool("Whether the current bot owns this guild."),
		"permissions":                lookupString("Bot's guild permission bitfield as a decimal string, excluding channel overwrites."),
		"features":                   schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Enabled guild features."},
		"approximate_member_count":   lookupInt("Approximate member count if requested."),
		"approximate_presence_count": lookupInt("Approximate online member count if requested."),
	}
	return &lookupDataSource{
		name: "servers", description: "Lists the bot's guilds across pages. Large bots must query each REST shard separately.",
		attributes: map[string]schema.Attribute{
			"servers":     lookupRows("Guilds the bot belongs to.", columns),
			"shard":       schema.Int64Attribute{Optional: true, MarkdownDescription: "REST shard index from zero to `session_start_limit.max_concurrency - 1`. This differs from a Gateway connection shard ID."},
			"with_counts": schema.BoolAttribute{Optional: true, MarkdownDescription: "Include approximate member and presence counts. Defaults to false."},
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			query := url.Values{"after": {"0"}}
			if shard := v["shard"].(types.Int64); known(shard) {
				if shard.ValueInt64() < 0 {
					return fmt.Errorf("shard must be non-negative")
				}
				query.Set("shard", strconv.FormatInt(shard.ValueInt64(), 10))
			}
			if v["with_counts"].(types.Bool).ValueBool() {
				query.Set("with_counts", "true")
			}
			items, err := listAfter(ctx, c, "/users/@me/guilds?"+query.Encode(), 200, func(g partialGuild) string { return g.ID })
			if err != nil {
				return err
			}
			v["servers"], err = lookupList(columns, items, func(g partialGuild) lookupFields {
				return lookupFields{
					"id": types.StringValue(g.ID), "name": types.StringValue(g.Name),
					"icon_hash": types.StringPointerValue(g.Icon), "banner_hash": types.StringPointerValue(g.Banner),
					"owner": types.BoolValue(g.Owner), "permissions": types.StringValue(g.Permissions),
					"features":                   stringSetValue(g.Features),
					"approximate_member_count":   types.Int64PointerValue(g.MemberCount),
					"approximate_presence_count": types.Int64PointerValue(g.PresenceCount),
				}
			})
			return err
		},
	}
}

func NewGuildVanityURLDataSource() datasource.DataSource {
	return &lookupDataSource{
		name: "guild_vanity_url", description: "Reads a guild's vanity invitation and usage count. Requires `MANAGE_GUILD` and the vanity URL feature.",
		attributes: map[string]schema.Attribute{
			"server_id": lookupID("guild"),
			"code":      lookupString("Vanity invite code or null when unset."),
			"uses":      lookupInt("Number of times the invitation was used."),
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var invite struct {
				Code *string `json:"code"`
				Uses *int64  `json:"uses"`
			}
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/vanity-url", &invite); err != nil {
				return err
			}
			v["code"] = types.StringPointerValue(invite.Code)
			v["uses"] = types.Int64PointerValue(invite.Uses)
			return nil
		},
	}
}

func NewGuildWidgetDataSource() datasource.DataSource {
	return &lookupDataSource{
		name: "guild_widget", description: "Reads the guild's widget settings. Requires `MANAGE_GUILD`.",
		attributes: map[string]schema.Attribute{
			"widget_url": lookupString("Public JSON widget URL. Opening it can generate an invite if an invite channel is configured. The provider does not fetch this URL."),
			"image_urls": schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Public PNG URLs for the shield and banner1 through banner4 styles."},
			"server_id":  lookupID("guild"),
			"enabled":    lookupBool("Whether the widget is enabled."),
			"channel_id": lookupString("Channel used for widget invites or null when invites are disabled."),
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var widget struct {
				Enabled   bool    `json:"enabled"`
				ChannelID *string `json:"channel_id"`
			}
			if err := c.Get(ctx, widgetPath(v.text("server_id")), &widget); err != nil {
				return err
			}
			v["enabled"] = types.BoolValue(widget.Enabled)
			v["channel_id"] = types.StringPointerValue(widget.ChannelID)
			base := client.DefaultEndpoint + widgetPath(v.text("server_id"))
			v["widget_url"] = types.StringValue(base + ".json")
			images := map[string]string{}
			for _, style := range []string{"shield", "banner1", "banner2", "banner3", "banner4"} {
				images[style] = base + ".png?style=" + style
			}
			urls, d := types.MapValueFrom(ctx, types.StringType, images)
			if d.HasError() {
				return fmt.Errorf("building widget image URLs: %v", d.Errors())
			}
			v["image_urls"] = urls
			return nil
		},
	}
}

type voiceRegion struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Optimal    bool   `json:"optimal"`
	Deprecated bool   `json:"deprecated"`
	Custom     bool   `json:"custom"`
}

func NewVoiceRegionsDataSource() datasource.DataSource {
	columns := map[string]schema.Attribute{
		"id":         lookupString("Voice region ID for a channel's `rtc_region`."),
		"name":       lookupString("Region name."),
		"optimal":    lookupBool("Whether this region is closest to the requesting client."),
		"deprecated": lookupBool("Whether Discord advises against switching to this region."),
		"custom":     lookupBool("Whether this is a custom region."),
	}
	return &lookupDataSource{
		name: "voice_regions", description: "Lists global voice regions or those available in a particular guild.",
		attributes: map[string]schema.Attribute{
			"server_id": schema.StringAttribute{Optional: true, Validators: []validator.String{snowflakeValidator{}}, MarkdownDescription: "Optional guild ID. Includes VIP regions when available to this guild."},
			"regions":   lookupRows("Available voice regions.", columns),
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			route := "/voice/regions"
			if known(v["server_id"]) {
				route = "/guilds/" + v.text("server_id") + "/regions"
			}
			var regions []voiceRegion
			if err := c.Get(ctx, route, &regions); err != nil {
				return err
			}
			list, err := lookupList(columns, regions, func(region voiceRegion) lookupFields {
				return lookupFields{"id": types.StringValue(region.ID), "name": types.StringValue(region.Name), "optimal": types.BoolValue(region.Optimal), "deprecated": types.BoolValue(region.Deprecated), "custom": types.BoolValue(region.Custom)}
			})
			v["regions"] = list
			return err
		},
	}
}

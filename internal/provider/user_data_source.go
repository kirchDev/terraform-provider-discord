package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type avatarDecoration struct {
	Asset *string `json:"asset"`
	SKUID *string `json:"sku_id"`
}

type userCollectibles struct {
	Nameplate struct {
		Asset   *string `json:"asset"`
		SKUID   *string `json:"sku_id"`
		Label   *string `json:"label"`
		Palette *string `json:"palette"`
	} `json:"nameplate"`
}

type userAttributes struct {
	ID            string           `json:"id"`
	Username      string           `json:"username"`
	GlobalName    *string          `json:"global_name"`
	Discriminator string           `json:"discriminator"`
	Avatar        *string          `json:"avatar"`
	Banner        *string          `json:"banner"`
	Bot           bool             `json:"bot"`
	System        bool             `json:"system"`
	AccentColor   *int64           `json:"accent_color"`
	Flags         *int64           `json:"flags"`
	PublicFlags   *int64           `json:"public_flags"`
	Decoration    avatarDecoration `json:"avatar_decoration_data"`
	Collectibles  userCollectibles `json:"collectibles"`
	PrimaryGuild  struct {
		ID      *string `json:"identity_guild_id"`
		Enabled *bool   `json:"identity_enabled"`
		Tag     *string `json:"tag"`
		Badge   *string `json:"badge"`
	} `json:"primary_guild"`
}

func addCollectibleColumns(columns map[string]schema.Attribute) {
	columns["avatar_decoration_asset"] = lookupString("Avatar decoration asset hash.")
	columns["avatar_decoration_sku_id"] = lookupString("Avatar decoration SKU ID.")
	columns["nameplate_sku_id"] = lookupString("Nameplate SKU ID.")
	columns["nameplate_asset"] = lookupString("Nameplate asset path.")
	columns["nameplate_label"] = lookupString("Nameplate label.")
	columns["nameplate_palette"] = lookupString("Nameplate palette.")
}

func addCollectibleValues(v lookupFields, decoration avatarDecoration, collectibles userCollectibles) {
	v["avatar_decoration_asset"] = types.StringPointerValue(decoration.Asset)
	v["avatar_decoration_sku_id"] = types.StringPointerValue(decoration.SKUID)
	v["nameplate_sku_id"] = types.StringPointerValue(collectibles.Nameplate.SKUID)
	v["nameplate_asset"] = types.StringPointerValue(collectibles.Nameplate.Asset)
	v["nameplate_label"] = types.StringPointerValue(collectibles.Nameplate.Label)
	v["nameplate_palette"] = types.StringPointerValue(collectibles.Nameplate.Palette)
}

func NewUserDataSource() datasource.DataSource {
	columns := map[string]schema.Attribute{
		"user_id":               schema.StringAttribute{Required: true, MarkdownDescription: "Snowflake ID of the user or `@me` for the current bot."},
		"username":              lookupString("Account username."),
		"global_name":           lookupString("Global display name."),
		"discriminator":         lookupString("Legacy four-digit discriminator or `0`."),
		"bot":                   lookupBool("Whether this account is a bot."),
		"system":                lookupBool("Whether this is an official Discord system user."),
		"avatar_hash":           lookupString("Avatar hash."),
		"banner_hash":           lookupString("Profile banner hash."),
		"accent_color":          lookupInt("Profile accent color as a decimal RGB integer."),
		"flags":                 lookupInt("Account flags, when returned."),
		"public_flags":          lookupInt("Public user flags."),
		"primary_guild_id":      lookupString("Primary guild ID."),
		"primary_guild_enabled": lookupBool("Whether the user displays the primary guild tag."),
		"primary_guild_tag":     lookupString("Primary guild tag."),
		"primary_guild_badge":   lookupString("Primary guild badge hash."),
	}
	addCollectibleColumns(columns)
	return &lookupDataSource{
		name: "user", description: "Fetches a Discord user's public profile by ID.", attributes: columns,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			id := v.text("user_id")
			if id != "@me" && !validSnowflake(id) {
				return fmt.Errorf("expected a Discord snowflake or @me")
			}
			var u userAttributes
			if err := c.Get(ctx, "/users/"+v.text("user_id"), &u); err != nil {
				return err
			}
			if id != "@me" && u.ID != id {
				return fmt.Errorf("received a different user ID")
			}
			v["username"] = types.StringValue(u.Username)
			v["global_name"] = types.StringPointerValue(u.GlobalName)
			v["discriminator"] = types.StringValue(u.Discriminator)
			v["bot"] = types.BoolValue(u.Bot)
			v["system"] = types.BoolValue(u.System)
			v["avatar_hash"] = types.StringPointerValue(u.Avatar)
			v["banner_hash"] = types.StringPointerValue(u.Banner)
			v["accent_color"] = types.Int64PointerValue(u.AccentColor)
			v["flags"] = types.Int64PointerValue(u.Flags)
			v["public_flags"] = types.Int64PointerValue(u.PublicFlags)
			v["primary_guild_id"] = types.StringPointerValue(u.PrimaryGuild.ID)
			v["primary_guild_enabled"] = types.BoolPointerValue(u.PrimaryGuild.Enabled)
			v["primary_guild_tag"] = types.StringPointerValue(u.PrimaryGuild.Tag)
			v["primary_guild_badge"] = types.StringPointerValue(u.PrimaryGuild.Badge)
			addCollectibleValues(v, u.Decoration, u.Collectibles)
			return nil
		},
	}
}

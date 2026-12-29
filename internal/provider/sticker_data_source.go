package provider

import (
	"context"
	"fmt"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func stickerColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": lookupString("Sticker ID."), "pack_id": lookupString("Pack ID for a standard sticker."),
		"name": lookupString("Sticker name."), "description": lookupString("Optional description."),
		"tags": lookupString("Suggestion tags."), "type": lookupInt("1 for standard stickers and 2 for guild stickers."),
		"format_type": lookupInt("1 for PNG, 2 for APNG, 3 for Lottie and 4 for GIF."),
		"available":   lookupBool("Whether this guild sticker can currently be used, when returned."),
		"guild_id":    lookupString("ID of the guild that owns this sticker, when applicable."),
		"creator_id":  lookupString("Uploader ID when visible to the bot."),
		"sort_value":  lookupInt("Position in the sticker pack, when applicable."),
	}
}

func stickerValues(a stickerAttributes) lookupFields {
	return lookupFields{
		"id": types.StringValue(a.ID), "pack_id": types.StringPointerValue(a.PackID),
		"name": types.StringValue(a.Name), "description": types.StringPointerValue(a.Description),
		"tags": types.StringValue(a.Tags), "type": types.Int64Value(a.Type), "format_type": types.Int64Value(a.FormatType),
		"available": types.BoolPointerValue(a.Available), "guild_id": types.StringPointerValue(a.GuildID),
		"creator_id": types.StringPointerValue(a.User.ID), "sort_value": types.Int64PointerValue(a.SortValue),
	}
}

func NewStickerDataSource() datasource.DataSource {
	fields := stickerColumns()
	fields["sticker_id"] = lookupID("sticker")
	fields["server_id"] = schema.StringAttribute{Optional: true, MarkdownDescription: "Use this guild's sticker endpoint. Omit for a global lookup by sticker ID.", Validators: []validator.String{snowflakeValidator{}}}
	return &lookupDataSource{name: "sticker", description: "Fetches one [sticker](https://docs.discord.com/developers/resources/sticker#get-sticker) by ID. The guild endpoint can include the uploader.", attributes: fields,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			route := "/stickers/" + v.text("sticker_id")
			if guild := v.text("server_id"); guild != "" {
				route = "/guilds/" + guild + route
			}
			var a stickerAttributes
			if err := c.Get(ctx, route, &a); err != nil {
				return err
			}
			if a.ID != v.text("sticker_id") || (v.text("server_id") != "" && a.GuildID != nil && *a.GuildID != v.text("server_id")) {
				return fmt.Errorf("received a different sticker or guild")
			}
			maps.Copy(v, stickerValues(a))
			return nil
		}}
}

func NewStickersDataSource() datasource.DataSource {
	columns := stickerColumns()
	return &lookupDataSource{name: "stickers", description: "Lists [custom stickers in a guild](https://docs.discord.com/developers/resources/sticker#list-guild-stickers).",
		attributes: map[string]schema.Attribute{"server_id": lookupID("guild"), "stickers": lookupRows("All guild stickers.", columns)},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var items []stickerAttributes
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/stickers", &items); err != nil {
				return err
			}
			var err error
			v["stickers"], err = lookupList(columns, items, stickerValues)
			return err
		}}
}

type stickerPack struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	SKU         string              `json:"sku_id"`
	Cover       *string             `json:"cover_sticker_id"`
	Description string              `json:"description"`
	Banner      *string             `json:"banner_asset_id"`
	Stickers    []stickerAttributes `json:"stickers"`
}

func packColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": lookupString("Sticker pack ID."), "name": lookupString("Pack name."),
		"description": lookupString("Pack description."), "sku_id": lookupString("Pack SKU ID."),
		"cover_sticker_id": lookupString("Sticker used as the pack icon, if set."),
		"banner_asset_id":  lookupString("Banner image asset ID, if set."),
		"stickers":         lookupRows("Standard stickers in this pack.", stickerColumns()),
	}
}

func packValues(pack stickerPack) (lookupFields, error) {
	stickers, err := lookupList(stickerColumns(), pack.Stickers, stickerValues)
	if err != nil {
		return nil, err
	}
	return lookupFields{"id": types.StringValue(pack.ID), "name": types.StringValue(pack.Name), "description": types.StringValue(pack.Description),
		"sku_id": types.StringValue(pack.SKU), "cover_sticker_id": types.StringPointerValue(pack.Cover), "banner_asset_id": types.StringPointerValue(pack.Banner), "stickers": stickers}, nil
}

func NewStickerPackDataSource() datasource.DataSource {
	fields := packColumns()
	fields["pack_id"] = lookupID("sticker pack")
	return &lookupDataSource{name: "sticker_pack", description: "Fetches a [standard sticker pack](https://docs.discord.com/developers/resources/sticker#get-sticker-pack) and its stickers.", attributes: fields,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var pack stickerPack
			if err := c.Get(ctx, "/sticker-packs/"+v.text("pack_id"), &pack); err != nil {
				return err
			}
			if pack.ID != v.text("pack_id") {
				return fmt.Errorf("received a different sticker pack")
			}
			row, err := packValues(pack)
			if err == nil {
				maps.Copy(v, row)
			}
			return err
		}}
}

func NewStickerPacksDataSource() datasource.DataSource {
	columns := packColumns()
	return &lookupDataSource{name: "sticker_packs", description: "Lists [standard sticker packs](https://docs.discord.com/developers/resources/sticker#list-sticker-packs) available in Discord.",
		attributes: map[string]schema.Attribute{"packs": lookupRows("Sticker packs and their stickers.", columns)},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var result struct {
				Packs []stickerPack `json:"sticker_packs"`
			}
			if err := c.Get(ctx, "/sticker-packs", &result); err != nil {
				return err
			}
			rows := make([]lookupFields, 0, len(result.Packs))
			for _, pack := range result.Packs {
				row, err := packValues(pack)
				if err != nil {
					return err
				}
				rows = append(rows, row)
			}
			var err error
			v["packs"], err = lookupList(columns, rows, func(row lookupFields) lookupFields { return row })
			return err
		}}
}

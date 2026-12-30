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

func soundColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": lookupString("Soundboard sound ID."), "name": lookupString("Sound name."),
		"volume":   schema.Float64Attribute{Computed: true, MarkdownDescription: "Playback volume from 0 to 1."},
		"emoji_id": lookupString("Custom emoji ID."), "emoji_name": lookupString("Standard emoji."),
		"available": lookupBool("Whether the sound can currently be used."),
		"guild_id":  lookupString("Guild ID, absent on default sounds."), "creator_id": lookupString("Uploader ID when visible."),
	}
}

func soundValues(a soundboardSoundAttributes) lookupFields {
	return lookupFields{
		"id": types.StringValue(a.ID), "name": types.StringValue(a.Name), "volume": types.Float64Value(a.Volume),
		"emoji_id": types.StringPointerValue(a.EmojiID), "emoji_name": types.StringPointerValue(a.EmojiName),
		"available": types.BoolValue(a.Available), "guild_id": types.StringPointerValue(a.GuildID), "creator_id": types.StringPointerValue(a.User.ID),
	}
}

func NewSoundboardSoundDataSource() datasource.DataSource {
	fields := soundColumns()
	fields["server_id"] = lookupID("guild")
	fields["sound_id"] = lookupID("soundboard sound")
	return &lookupDataSource{name: "soundboard_sound", description: "Reads a [guild soundboard sound](https://docs.discord.com/developers/resources/soundboard#get-guild-soundboard-sound).", attributes: fields,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var a soundboardSoundAttributes
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/soundboard-sounds/"+v.text("sound_id"), &a); err != nil {
				return err
			}
			if a.ID != v.text("sound_id") || (a.GuildID != nil && *a.GuildID != v.text("server_id")) {
				return fmt.Errorf("received a different sound or guild")
			}
			maps.Copy(v, soundValues(a))
			return nil
		}}
}

func NewSoundboardSoundsDataSource() datasource.DataSource {
	columns := soundColumns()
	return &lookupDataSource{name: "soundboard_sounds", description: "Lists [default or guild soundboard sounds](https://docs.discord.com/developers/resources/soundboard#list-default-soundboard-sounds).",
		attributes: map[string]schema.Attribute{
			"server_id": schema.StringAttribute{Optional: true, Validators: []validator.String{snowflakeValidator{}}, MarkdownDescription: "Guild ID. Omit to list Discord's default sounds."},
			"sounds":    lookupRows("Soundboard sounds.", columns)},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var result struct {
				Items []soundboardSoundAttributes `json:"items"`
			}
			// The defaults endpoint returns a bare array, unlike the guild endpoint.
			if guild := v.text("server_id"); guild != "" {
				if err := c.Get(ctx, "/guilds/"+guild+"/soundboard-sounds", &result); err != nil {
					return err
				}
			} else if err := c.Get(ctx, "/soundboard-default-sounds", &result.Items); err != nil {
				return err
			}
			var err error
			v["sounds"], err = lookupList(columns, result.Items, soundValues)
			return err
		}}
}

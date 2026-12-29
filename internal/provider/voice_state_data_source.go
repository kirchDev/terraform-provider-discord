package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func NewVoiceStateDataSource() datasource.DataSource {
	return &lookupDataSource{
		name: "voice_state", description: "Reads a user's current [voice state](https://docs.discord.com/developers/resources/voice#voice-state-object) in a guild. The user must be connected. Discord session IDs are excluded from state.",
		attributes: map[string]schema.Attribute{
			"server_id":        lookupID("guild"),
			"user_id":          schema.StringAttribute{Required: true, MarkdownDescription: "User ID or `@me` for the current bot.", Validators: []validator.String{snowflakeValidator{allowMe: true}}},
			"resolved_user_id": lookupString("User ID reported by Discord."), "channel_id": lookupString("Connected voice or stage channel ID."),
			"mute": lookupBool("Whether the user is server muted."), "deaf": lookupBool("Whether the user is server deafened."),
			"self_mute": lookupBool("Whether the user has locally muted their microphone."), "self_deaf": lookupBool("Whether the user has locally deafened themselves."),
			"self_stream": lookupBool("Whether the user is streaming."), "self_video": lookupBool("Whether the camera is enabled."),
			"suppress": lookupBool("Whether the user is denied permission to speak."), "request_to_speak_timestamp": lookupString("Time of the request to speak."),
		},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var state struct {
				GuildID        string  `json:"guild_id"`
				ChannelID      *string `json:"channel_id"`
				UserID         string  `json:"user_id"`
				Mute           bool    `json:"mute"`
				Deaf           bool    `json:"deaf"`
				SelfMute       bool    `json:"self_mute"`
				SelfDeaf       bool    `json:"self_deaf"`
				SelfStream     *bool   `json:"self_stream"`
				SelfVideo      bool    `json:"self_video"`
				Suppress       bool    `json:"suppress"`
				RequestToSpeak *string `json:"request_to_speak_timestamp"`
			}
			id := v.text("user_id")
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/voice-states/"+id, &state); err != nil {
				return err
			}
			if !validSnowflake(state.UserID) || id != "@me" && state.UserID != id || state.GuildID != "" && state.GuildID != v.text("server_id") {
				return fmt.Errorf("unexpected voice state identity")
			}
			v["resolved_user_id"] = types.StringValue(state.UserID)
			v["channel_id"] = types.StringPointerValue(state.ChannelID)
			v["mute"] = types.BoolValue(state.Mute)
			v["deaf"] = types.BoolValue(state.Deaf)
			v["self_mute"] = types.BoolValue(state.SelfMute)
			v["self_deaf"] = types.BoolValue(state.SelfDeaf)
			v["self_stream"] = types.BoolPointerValue(state.SelfStream)
			v["self_video"] = types.BoolValue(state.SelfVideo)
			v["suppress"] = types.BoolValue(state.Suppress)
			v["request_to_speak_timestamp"] = types.StringPointerValue(state.RequestToSpeak)
			return nil
		},
	}
}

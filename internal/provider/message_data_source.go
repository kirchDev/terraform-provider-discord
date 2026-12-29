package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type messageInfo struct {
	messageWire
	Timestamp     string  `json:"timestamp"`
	Edited        *string `json:"edited_timestamp"`
	Pinned        bool    `json:"pinned"`
	WebhookID     *string `json:"webhook_id"`
	ApplicationID *string `json:"application_id"`
	Thread        struct {
		ID *string `json:"id"`
	} `json:"thread"`
	Position   *int64          `json:"position"`
	Reactions  []reactionWire  `json:"reactions"`
	RichEmbeds json.RawMessage `json:"embeds"`
}

func messageColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": lookupString("Message ID."), "channel_id": lookupString("Channel or thread ID."), "author_id": lookupString("Message author ID, which can also identify a webhook."),
		"type": lookupInt("Message type."), "flags": lookupInt("Raw message flags."), "pinned": lookupBool("Whether this message is pinned."),
		"timestamp": lookupString("Creation time."), "edited_timestamp": lookupString("Time of last edit, if any."),
		"webhook_id": lookupString("Originating webhook ID, when present."), "application_id": lookupString("Originating application ID, when present."),
		"thread_id": lookupString("ID of a thread created from this message."), "position": lookupInt("Approximate position in a thread."),
		"reference_type": lookupInt("Source reference kind (0 default or 1 forward)."), "reference_message_id": lookupString("Referenced message ID."), "reference_channel_id": lookupString("Referenced channel ID."),
		"tts": lookupBool("Whether the message uses text to speech."), "is_components_v2": lookupBool("Whether the message uses Components V2."),
		"is_voice_message": lookupBool("Whether this is a voice message."), "suppress_embeds": lookupBool("Whether embeds are suppressed."), "suppress_notifications": lookupBool("Whether push notifications are suppressed."),
	}
}

func messageInfoValues(a messageInfo) lookupFields {
	result := lookupFields{
		"id": types.StringValue(a.ID), "channel_id": types.StringValue(a.ChannelID), "author_id": nullIfEmpty(&a.Author.ID),
		"type": types.Int64Value(a.Type), "flags": types.Int64Value(a.Flags), "pinned": types.BoolValue(a.Pinned),
		"timestamp": nullIfEmpty(&a.Timestamp), "edited_timestamp": types.StringPointerValue(a.Edited),
		"webhook_id": types.StringPointerValue(a.WebhookID), "application_id": types.StringPointerValue(a.ApplicationID),
		"thread_id": types.StringPointerValue(a.Thread.ID), "position": types.Int64PointerValue(a.Position),
		"reference_type": types.Int64Null(), "reference_message_id": types.StringNull(), "reference_channel_id": types.StringNull(),
		"tts": types.BoolValue(a.TTS), "is_components_v2": types.BoolValue(a.Flags&messageComponentsV2 != 0),
		"is_voice_message": types.BoolValue(a.Flags&messageVoice != 0), "suppress_embeds": types.BoolValue(a.Flags&messageSuppressEmbeds != 0), "suppress_notifications": types.BoolValue(a.Flags&messageSuppressNotifications != 0),
	}
	if ref := a.Reference; ref != nil {
		result["reference_type"] = types.Int64Value(ref.Type)
		result["reference_message_id"] = nullIfEmpty(&ref.MessageID)
		result["reference_channel_id"] = nullIfEmpty(&ref.ChannelID)
	}
	return result
}

func reactionColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"emoji_id": lookupString("Custom emoji ID."), "emoji_name": lookupString("Custom emoji name or Unicode emoji, when visible."),
		"animated": lookupBool("Whether the emoji is animated."), "count": lookupInt("All reactions with this emoji."),
		"normal": lookupInt("Normal reactions."), "burst": lookupInt("Super reactions."),
		"me": lookupBool("Whether the current bot reacted normally."), "me_burst": lookupBool("Whether the bot super-reacted."),
	}
}

func reactionValues(a reactionWire) lookupFields {
	return lookupFields{"emoji_id": types.StringPointerValue(a.Emoji.ID), "emoji_name": types.StringPointerValue(a.Emoji.Name), "animated": types.BoolValue(a.Emoji.Animated),
		"count": types.Int64Value(a.Count), "normal": types.Int64Value(a.Details.Normal), "burst": types.Int64Value(a.Details.Burst), "me": types.BoolPointerValue(a.Me), "me_burst": types.BoolValue(a.MeBurst)}
}

func messageAttachmentColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": lookupString("Attachment ID."), "filename": lookupString("Filename."), "title": lookupString("Title."), "description": lookupString("Alt text."),
		"content_type": lookupString("Media type."), "size": lookupInt("Size in bytes."), "flags": lookupInt("Attachment flags, including content classifications."),
		"width": lookupInt("Image width."), "height": lookupInt("Image height."), "duration_secs": schema.Float64Attribute{Computed: true, MarkdownDescription: "Audio or video length in seconds."},
		"ephemeral": lookupBool("Whether this attachment is temporary."), "is_spoiler": lookupBool("Whether the file is a spoiler."),
	}
}

func NewMessageDataSource() datasource.DataSource {
	fields := messageColumns()
	fields["channel_id"] = lookupID("channel or thread")
	fields["message_id"] = lookupID("message")
	fields["include_content"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Also store message text, embeds, components, poll, sticker IDs and file metadata in state. Defaults to false."}
	fields["reactions"] = lookupRows("Reaction counts by emoji.", reactionColumns())
	for name, description := range map[string]string{
		"content": "Plain message text.", "components_json": "Message components as JSON.", "embeds_json": "Embeds as JSON, including link previews.", "poll_json": "Poll and visible aggregate results as JSON.",
	} {
		fields[name] = schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: description + " Requires include_content."}
	}
	fields["sticker_ids"] = schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Sent sticker IDs, when content was requested."}
	attachments := lookupRows("Attachment metadata when content was requested. Signed download URLs are not exported.", messageAttachmentColumns())
	attachments.Sensitive = true
	fields["attachments"] = attachments
	return &lookupDataSource{name: "message", description: "Looks up one [message](https://docs.discord.com/developers/resources/message#get-channel-message) by ID. Content is opt-in. Discord may redact content for bots without the Message Content intent. Sensitive fields are still stored in state.",
		attributes: fields, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var a messageInfo
			if err := c.Get(ctx, messageRoute(v.text("channel_id"), v.text("message_id")), &a); err != nil {
				return err
			}
			if a.ChannelID != v.text("channel_id") || a.ID != v.text("message_id") {
				return fmt.Errorf("unexpected message identity")
			}
			maps.Copy(v, messageInfoValues(a))
			var err error
			v["reactions"], err = lookupList(reactionColumns(), a.Reactions, reactionValues)
			if err != nil || !v["include_content"].(types.Bool).ValueBool() {
				return err
			}
			v["content"] = types.StringValue(a.Content)
			for key, raw := range map[string]json.RawMessage{"components_json": a.Components, "embeds_json": a.RichEmbeds} {
				v[key], err = messageComponentsState(types.StringNull(), raw, a.Attachments)
				if err != nil {
					return err
				}
			}
			if len(a.Poll) > 0 && string(a.Poll) != "null" {
				v["poll_json"] = types.StringValue(string(a.Poll))
			}
			ids := make([]string, 0, len(a.Stickers))
			for _, s := range a.Stickers {
				ids = append(ids, s.ID)
			}
			v["sticker_ids"] = stringSetValue(ids)
			v["attachments"], err = lookupList(messageAttachmentColumns(), a.Attachments, attachmentValues)
			return err
		}}
}

func optionalLookupID(description string) schema.StringAttribute {
	return schema.StringAttribute{Optional: true, Validators: []validator.String{snowflakeValidator{}}, MarkdownDescription: description}
}

func NewMessagesDataSource() datasource.DataSource {
	columns := messageColumns()
	attrs := map[string]schema.Attribute{
		"channel_id": lookupID("channel or thread"),
		"around":     optionalLookupID("Fetch messages around this message ID."), "before": optionalLookupID("Fetch older messages before this ID."), "after": optionalLookupID("Fetch newer messages after this ID."),
		"limit":    schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64Between(1, 100)}, MarkdownDescription: "Window size, 1 to 100. Discord defaults to 50."},
		"messages": lookupRows("Message metadata, newest first. No message bodies, URLs or attached files are stored.", columns),
	}
	return &lookupDataSource{name: "messages", description: "Reads a bounded [window of channel messages](https://docs.discord.com/developers/resources/message#get-channel-messages). Use at most one cursor. A bot without Read Message History receives an empty list. The window can change between plans.",
		attributes: attrs, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			params := url.Values{}
			for _, field := range []string{"before", "after", "around"} {
				if known(v[field]) {
					params.Set(field, v.text(field))
				}
			}
			if len(params) > 1 {
				return fmt.Errorf("use only one of before, after or around")
			}
			if known(v["limit"]) {
				params.Set("limit", strconv.FormatInt(v["limit"].(types.Int64).ValueInt64(), 10))
			}
			route := channelPath(v.text("channel_id")) + "/messages"
			if len(params) > 0 {
				route += "?" + params.Encode()
			}
			var items []messageInfo
			if err := c.Get(ctx, route, &items); err != nil {
				return err
			}
			if items == nil {
				return fmt.Errorf("missing Discord message list")
			}
			for _, a := range items {
				if !validSnowflake(a.ID) || a.ChannelID != v.text("channel_id") {
					return fmt.Errorf("unexpected message or channel identity")
				}
			}
			var err error
			v["messages"], err = lookupList(columns, items, messageInfoValues)
			return err
		}}
}

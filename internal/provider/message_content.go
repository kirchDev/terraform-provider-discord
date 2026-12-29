package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

const (
	messageSuppressEmbeds        int64 = 1 << 2
	messageSuppressNotifications int64 = 1 << 12
	messageComponentsV2          int64 = 1 << 15
)

// The forum starter message uses the same content, attachment and edit
// contracts as a standalone message. TTS, references and themes are separate.
type messageFields struct {
	Content               types.String `tfsdk:"content"`
	Embeds                types.List   `tfsdk:"embeds"`
	ComponentsJSON        types.String `tfsdk:"components_json"`
	AllowedMentions       types.Object `tfsdk:"allowed_mentions"`
	IsComponentsV2        types.Bool   `tfsdk:"is_components_v2"`
	SuppressEmbeds        types.Bool   `tfsdk:"suppress_embeds"`
	SuppressNotifications types.Bool   `tfsdk:"suppress_notifications"`
	StickerIDs            types.List   `tfsdk:"sticker_ids"`
	Files                 types.List   `tfsdk:"files"`
	Attachments           types.List   `tfsdk:"attachments"`
	MessageFlags          types.Int64  `tfsdk:"message_flags"`
	AuthorID              types.String `tfsdk:"author_id"`
}

type messageWire struct {
	ID        string `json:"id"`
	ChannelID string `json:"channel_id"`
	Type      int64  `json:"type"`
	Author    struct {
		ID string `json:"id"`
	} `json:"author"`
	Content    string          `json:"content"`
	Embeds     []embedWire     `json:"embeds"`
	Components json.RawMessage `json:"components"`
	Flags      int64           `json:"flags"`
	TTS        bool            `json:"tts"`
	Stickers   []struct {
		ID string `json:"id"`
	} `json:"sticker_items"`
	Attachments []messageAttachment `json:"attachments"`
	Reference   *struct {
		Type      int64  `json:"type"`
		ChannelID string `json:"channel_id"`
		MessageID string `json:"message_id"`
	} `json:"message_reference"`
	Poll  json.RawMessage `json:"poll"`
	Theme *messageTheme   `json:"shared_client_theme"`
}

func messageCreationBool(description string) schema.BoolAttribute {
	return schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: description + " Changing this create-only setting replaces the resource.", PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplaceIfConfigured()}}
}

func messageContentSchema() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"content":         schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Message body, up to 2000 characters. Set an empty string to clear it. Omit to keep existing text."},
		"embeds":          messageEmbedSchema(),
		"components_json": schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "JSON array of [message components](https://docs.discord.com/developers/components/reference). Use `jsonencode`. Set `[]` to remove legacy components. Discord-assigned component IDs need not be supplied."},
		"allowed_mentions": schema.SingleNestedAttribute{Optional: true, MarkdownDescription: "Mentions allowed when this provider sends or edits content. By default no users, roles or everyone mentions are parsed and replies do not ping their author. The policy is stored locally because Discord does not return it.",
			Attributes: map[string]schema.Attribute{
				"parse":        schema.SetAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Mention categories to parse from the text. Allowed values are `users`, `roles` and `everyone` (includes @here)."},
				"users":        schema.SetAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Up to 100 user IDs. Cannot also parse all user mentions."},
				"roles":        schema.SetAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Up to 100 role IDs. Cannot also parse all role mentions."},
				"replied_user": schema.BoolAttribute{Optional: true, MarkdownDescription: "Allow a reply to mention the author of the referenced message."},
			}},
		"is_components_v2":       schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Enable Components V2, including text displays, containers and collapsibles. This is irreversible. Switching clears existing content, embeds, stickers and any poll. Files must be referenced from components."},
		"suppress_embeds":        schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Suppress embeds when displaying this message."},
		"suppress_notifications": messageCreationBool("Suppress push and desktop notifications."),
		"sticker_ids":            schema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType, MarkdownDescription: "Up to three guild sticker IDs. Changing this create-only list replaces the resource. Omit when migrating to Components V2.", PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplaceIfConfigured()}},
		"files":                  messageFilesSchema(), "attachments": messageAttachmentsSchema(),
		"message_flags": schema.Int64Attribute{Computed: true, MarkdownDescription: "Complete message flags bitfield, including flags managed by Discord."},
		"author_id":     schema.StringAttribute{Computed: true, MarkdownDescription: "Bot user ID that authored this message."},
	}
}

func messageRoute(channel, id string) string { return channelPath(channel) + "/messages/" + id }

func ownMessage(ctx context.Context, c *client.Client, channel, id string) (messageWire, error) {
	var a messageWire
	if err := c.Get(ctx, messageRoute(channel, id), &a); err != nil {
		return a, err
	}
	if a.ID != id || a.ChannelID != channel {
		return a, fmt.Errorf("received a different message or channel")
	}
	bot, err := c.BotUserID(ctx)
	// Only a missing message allows forgetting it. A failure to identify the
	// bot must not be mistaken for a missing object.
	if err != nil {
		return a, fmt.Errorf("unable to identify the current bot: %v", err)
	}
	if !validSnowflake(bot) || a.Author.ID != bot {
		return a, fmt.Errorf("message %s was not authored by the configured bot", id)
	}
	return a, nil
}

func (m *messageFields) refresh(ctx context.Context, a messageWire) error {
	m.AuthorID = types.StringValue(a.Author.ID)
	m.MessageFlags = types.Int64Value(a.Flags)
	m.IsComponentsV2 = types.BoolValue(a.Flags&messageComponentsV2 != 0)
	m.SuppressEmbeds = types.BoolValue(a.Flags&messageSuppressEmbeds != 0)
	m.SuppressNotifications = types.BoolValue(a.Flags&messageSuppressNotifications != 0)
	stickers := make([]string, 0, len(a.Stickers))
	for _, sticker := range a.Stickers {
		stickers = append(stickers, sticker.ID)
	}
	ids, d := types.ListValueFrom(ctx, types.StringType, stickers)
	if d.HasError() {
		return fmt.Errorf("reading sticker IDs: %v", d.Errors())
	}
	m.StickerIDs = ids
	components, err := messageComponentsState(m.ComponentsJSON, a.Components, a.Attachments)
	if err != nil {
		return err
	}
	m.ComponentsJSON = components
	if err := m.readAttachments(ctx, a.Attachments); err != nil {
		return err
	}
	return m.readEmbeds(ctx, a)
}

func (m messageFields) mentions(ctx context.Context) (map[string]any, error) {
	policy := map[string]any{"parse": []string{}, "replied_user": false}
	if !known(m.AllowedMentions) {
		return policy, nil
	}
	attrs := m.AllowedMentions.Attributes()
	for _, key := range []string{"parse", "roles", "users"} {
		if !known(attrs[key]) {
			continue
		}
		values := []string{}
		if d := attrs[key].(types.Set).ElementsAs(ctx, &values, false); d.HasError() {
			return nil, fmt.Errorf("reading allowed_mentions.%s: %v", key, d.Errors())
		}
		policy[key] = values
	}
	if known(attrs["replied_user"]) {
		policy["replied_user"] = attrs["replied_user"].(types.Bool).ValueBool()
	}
	return policy, nil
}

// Build the payload from configuration. Optional+Computed state can contain
// values that belong to Discord and must not be replayed on an unrelated edit.
func (m messageFields) payload(ctx context.Context, prior *messageFields, live *messageWire) (map[string]any, []client.FilePart, error) {
	create := prior == nil
	body, err := m.richContent(ctx)
	if err != nil {
		return nil, nil, err
	}
	flags := int64(0)
	if live != nil {
		flags = live.Flags
	}
	if !create {
		if m.Content.Equal(prior.Content) {
			delete(body, "content")
		}
		if known(m.Embeds) {
			// Compare API payloads so optional nested defaults do not trigger a
			// starter-message edit on a thread-only change.
			before, e := prior.richContent(ctx)
			if e != nil {
				return nil, nil, e
			}
			if reflect.DeepEqual(body["embeds"], before["embeds"]) {
				delete(body, "embeds")
			}
		}
	}
	if known(m.ComponentsJSON) && (create || !m.ComponentsJSON.Equal(prior.ComponentsJSON)) {
		body["components"] = json.RawMessage(m.ComponentsJSON.ValueString())
	}
	if create {
		if m.SuppressNotifications.ValueBool() {
			flags |= messageSuppressNotifications
		}
		if known(m.StickerIDs) && len(m.StickerIDs.Elements()) > 0 {
			var ids []string
			if d := m.StickerIDs.ElementsAs(ctx, &ids, false); d.HasError() {
				return nil, nil, fmt.Errorf("reading sticker IDs: %v", d.Errors())
			}
			body["sticker_ids"] = ids
		}
	}
	if known(m.SuppressEmbeds) {
		flags &^= messageSuppressEmbeds
		if m.SuppressEmbeds.ValueBool() {
			flags |= messageSuppressEmbeds
		}
	}
	if flags&messageComponentsV2 != 0 {
		if known(m.IsComponentsV2) && !m.IsComponentsV2.ValueBool() {
			return nil, nil, fmt.Errorf("cannot turn off Components V2 on an existing message")
		}
		if m.Content.ValueString() != "" || len(m.Embeds.Elements()) > 0 || len(m.StickerIDs.Elements()) > 0 {
			return nil, nil, fmt.Errorf("a Components V2 message cannot contain text, embeds or stickers outside components")
		}
		delete(body, "content")
		delete(body, "embeds")
	} else if m.IsComponentsV2.ValueBool() {
		flags |= messageComponentsV2
		delete(body, "content")
		delete(body, "embeds")
		if live != nil {
			if live.Theme != nil {
				return nil, nil, fmt.Errorf("a shared client theme cannot be removed by editing this message")
			}
			// Discord requires explicit resets for each previously used legacy field.
			if live.Content != "" {
				body["content"] = nil
			}
			if len(live.Embeds) > 0 || live.Flags&messageSuppressEmbeds != 0 {
				body["embeds"] = []any{}
			}
			if len(live.Stickers) > 0 {
				body["sticker_ids"] = []string{}
			}
			if len(live.Poll) > 0 && string(live.Poll) != "null" {
				body["poll"] = nil
			}
		}
	}
	if create && flags != 0 || live != nil && flags != live.Flags {
		body["flags"] = flags
	}
	var files []client.FilePart
	if known(m.Files) && (create || !m.Files.Equal(prior.Files)) {
		var metadata []map[string]any
		files, metadata, err = messageUploads(ctx, m.Files, prior, live)
		if err != nil {
			return nil, nil, err
		}
		body["attachments"] = metadata
	}
	if create || len(body) > 0 {
		body["allowed_mentions"], err = m.mentions(ctx)
		if err != nil {
			return nil, nil, err
		}
	}
	return body, files, nil
}

func sendMessage(ctx context.Context, c *client.Client, method, route string, body map[string]any, files []client.FilePart, out any) error {
	if len(files) > 0 {
		return c.WriteMessageFiles(ctx, method, route, body, files, out)
	}
	return c.Write(ctx, method, route, body, out)
}

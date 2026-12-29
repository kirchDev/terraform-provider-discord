package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type pinnedMessage struct {
	PinnedAt string `json:"pinned_at"`
	Message  struct {
		ID     string `json:"id"`
		Author struct {
			ID string `json:"id"`
		} `json:"author"`
		Type      int64  `json:"type"`
		Flags     int64  `json:"flags"`
		Timestamp string `json:"timestamp"`
	} `json:"message"`
}

func NewChannelPinsDataSource() datasource.DataSource {
	columns := map[string]schema.Attribute{
		"message_id": lookupString("Pinned message ID."), "author_id": lookupString("Author ID."), "pinned_at": lookupString("Time the message was pinned."),
		"timestamp": lookupString("Time the message was sent."), "type": lookupInt("Message type."), "flags": lookupInt("Message flags."),
	}
	return &lookupDataSource{
		name: "channel_pins", description: "Lists [pinned messages](https://docs.discord.com/developers/resources/message#get-channel-pins) across all pages in reverse pin order. Requires `VIEW_CHANNEL`. Without `READ_MESSAGE_HISTORY` Discord returns no pins. Message text and attachments are excluded from state.",
		attributes: map[string]schema.Attribute{"channel_id": lookupID("channel or thread"), "pins": lookupRows("Pin metadata, newest first.", columns)},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			pins, err := listBefore(messagePinsPath(v.text("channel_id")), 50, func(url string) ([]pinnedMessage, *bool, error) {
				var page struct {
					Items   []pinnedMessage `json:"items"`
					HasMore *bool           `json:"has_more"`
				}
				err := c.Get(ctx, url, &page)
				return page.Items, page.HasMore, err
			}, func(pin pinnedMessage) string { return pin.Message.ID }, func(pin pinnedMessage) string { return pin.PinnedAt })
			if err != nil {
				return err
			}
			v["pins"], err = lookupList(columns, pins, func(p pinnedMessage) lookupFields {
				return lookupFields{"message_id": types.StringValue(p.Message.ID), "author_id": nullIfEmpty(&p.Message.Author.ID), "pinned_at": types.StringValue(p.PinnedAt), "timestamp": nullIfEmpty(&p.Message.Timestamp), "type": types.Int64Value(p.Message.Type), "flags": types.Int64Value(p.Message.Flags)}
			})
			return err
		},
	}
}

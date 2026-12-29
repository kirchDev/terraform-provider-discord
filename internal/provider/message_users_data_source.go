package provider

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type messageUserID struct {
	ID string `json:"id"`
}

func messageUserSchema() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"channel_id": lookupID("channel or thread"), "message_id": lookupID("message"),
		"user_ids": schema.SetAttribute{Computed: true, Sensitive: true, ElementType: types.StringType, MarkdownDescription: "Visible user IDs from all pages. These IDs are stored in state."},
	}
}

func messageUsers(v lookupFields, items []messageUserID) {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	v["user_ids"] = stringSetValue(ids)
}

func NewMessageReactionUsersDataSource() datasource.DataSource {
	fields := messageUserSchema()
	fields["emoji"] = schema.StringAttribute{Required: true, MarkdownDescription: "Literal Unicode emoji or custom emoji in `name:id` form."}
	fields["type"] = schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64OneOf(0, 1)}, MarkdownDescription: "0 for ordinary reactions (default), 1 for super reactions."}
	return &lookupDataSource{name: "message_reaction_users", description: "Lists the IDs of users who [reacted to a message](https://docs.discord.com/developers/resources/message#get-reactions) with one emoji and reaction type.", attributes: fields,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			if !validReactionEmoji(v.text("emoji")) {
				return fmt.Errorf("expected a Unicode emoji or name:id")
			}
			route := reactionPath(v.text("channel_id"), v.text("message_id"), v.text("emoji")) + "?type=" + strconv.FormatInt(v["type"].(types.Int64).ValueInt64(), 10)
			items, err := listAfter(ctx, c, route, 100, func(user messageUserID) string { return user.ID })
			if err != nil {
				return err
			}
			messageUsers(v, items)
			return nil
		}}
}

func NewPollAnswerVotersDataSource() datasource.DataSource {
	fields := messageUserSchema()
	fields["answer_id"] = schema.Int64Attribute{Required: true, MarkdownDescription: "Positive answer ID from the poll's answers."}
	return &lookupDataSource{name: "poll_answer_voters", description: "Lists the IDs of [voters for one poll answer](https://docs.discord.com/developers/resources/poll#get-answer-voters). This data can change until the poll ends.", attributes: fields,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			answer := v["answer_id"].(types.Int64).ValueInt64()
			if answer < 1 {
				return fmt.Errorf("answer_id must be positive")
			}
			route := channelPath(v.text("channel_id")) + "/polls/" + v.text("message_id") + "/answers/" + strconv.FormatInt(answer, 10)
			items, err := listAfterPages(route, 100, func(user messageUserID) string { return user.ID }, func(page string) ([]messageUserID, error) {
				var result struct {
					Users []messageUserID `json:"users"`
				}
				if err := c.Get(ctx, page, &result); err != nil {
					return nil, err
				}
				return result.Users, nil
			})
			if err != nil {
				return err
			}
			messageUsers(v, items)
			return nil
		}}
}

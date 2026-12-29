package provider

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type messageReactionResource struct{ resourceClient }
type messageReactionModel struct {
	ChannelID types.String `tfsdk:"channel_id"`
	MessageID types.String `tfsdk:"message_id"`
	Emoji     types.String `tfsdk:"emoji"`
	BotUserID types.String `tfsdk:"bot_user_id"`
}

type reactionWire struct {
	Count   int64 `json:"count"`
	Details struct {
		Normal int64 `json:"normal"`
		Burst  int64 `json:"burst"`
	} `json:"count_details"`
	Me      *bool `json:"me"`
	MeBurst bool  `json:"me_burst"`
	Emoji   struct {
		ID       *string `json:"id"`
		Name     *string `json:"name"`
		Animated bool    `json:"animated"`
	} `json:"emoji"`
}

func NewMessageReactionResource() resource.Resource { return &messageReactionResource{} }

func (r *messageReactionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_message_reaction"
}

func (r *messageReactionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Manages the configured bot's [normal reaction](https://docs.discord.com/developers/resources/message#create-reaction) on one message. Requires Read Message History and Add Reactions for a new emoji. Destroy removes only this bot's reaction. Import with `channel_id/message_id/emoji`, using the literal Unicode emoji or `name:id`.",
		Attributes: map[string]schema.Attribute{
			"channel_id": resourceID("channel or thread"), "message_id": resourceID("message"), "bot_user_id": assignedID("reacting bot user"),
			"emoji": schema.StringAttribute{Required: true, MarkdownDescription: "Unicode emoji or custom emoji in `name:id` form, without angle brackets or URL encoding.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
		}}
}

func validReactionEmoji(emoji string) bool {
	if emoji == "" || !utf8.ValidString(emoji) || strings.ContainsAny(emoji, "<>/%") || strings.IndexFunc(emoji, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return false
	}
	if name, id, custom := strings.Cut(emoji, ":"); custom {
		return name != "" && validSnowflake(id)
	}
	return strings.IndexFunc(emoji, func(r rune) bool { return r > unicode.MaxASCII }) >= 0
}

func reactionPath(channel, message, emoji string) string {
	return messageRoute(channel, message) + "/reactions/" + url.QueryEscape(emoji)
}

func (m messageReactionModel) route() string {
	return reactionPath(m.ChannelID.ValueString(), m.MessageID.ValueString(), m.Emoji.ValueString()) + "/@me"
}

func (r *messageReactionResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var emoji types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("emoji"), &emoji)...)
	if known(emoji) && !validReactionEmoji(emoji.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("emoji"), "Invalid reaction emoji", "Supply a Unicode emoji or the custom emoji name and ID as name:id.")
	}
}

func (r *messageReactionResource) identify(ctx context.Context, m *messageReactionModel) error {
	id, err := r.client.BotUserID(ctx)
	if err != nil {
		return err
	}
	if !validSnowflake(id) || known(m.BotUserID) && m.BotUserID.ValueString() != id {
		return fmt.Errorf("the configured bot does not match the reacting user in state")
	}
	m.BotUserID = types.StringValue(id)
	return nil
}

func (r *messageReactionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan messageReactionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.identify(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to identify reacting bot", err.Error())
		return
	}
	if err := r.client.Write(ctx, "PUT", plan.route(), nil, nil); err != nil {
		resp.Diagnostics.AddError("Unable to add Discord reaction", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func sameReaction(row reactionWire, emoji string) bool {
	// Discord can rename a custom emoji and omit its name after deletion.
	if _, id, custom := strings.Cut(emoji, ":"); custom {
		return row.Emoji.ID != nil && *row.Emoji.ID == id
	}
	return row.Emoji.ID == nil && row.Emoji.Name != nil && strings.ReplaceAll(*row.Emoji.Name, "\ufe0f", "") == strings.ReplaceAll(emoji, "\ufe0f", "")
}

func (r *messageReactionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state messageReactionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.identify(ctx, &state); err != nil {
		resp.Diagnostics.AddError("Unable to identify reacting bot", err.Error())
		return
	}
	var message struct {
		ID        string         `json:"id"`
		ChannelID string         `json:"channel_id"`
		Reactions []reactionWire `json:"reactions"`
	}
	if err := r.client.Get(ctx, messageRoute(state.ChannelID.ValueString(), state.MessageID.ValueString()), &message); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord message reactions", err.Error())
		return
	}
	if message.ID != state.MessageID.ValueString() || message.ChannelID != state.ChannelID.ValueString() {
		resp.Diagnostics.AddError("Unexpected Discord message", "The message or channel ID differs from the requested value.")
		return
	}
	for _, reaction := range message.Reactions {
		if !sameReaction(reaction, state.Emoji.ValueString()) {
			continue
		}
		if reaction.Me == nil {
			resp.Diagnostics.AddError("Incomplete Discord reaction", "The API omitted whether the bot reacted.")
			return
		}
		if *reaction.Me {
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *messageReactionResource) Update(_ context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.State.Raw = req.Plan.Raw
}

func (r *messageReactionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state messageReactionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.identify(ctx, &state); err != nil {
		resp.Diagnostics.AddError("Unable to identify reacting bot", err.Error())
		return
	}
	if err := r.client.Delete(ctx, state.route()); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to remove the bot's reaction", err.Error())
	}
}

func (r *messageReactionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	fields := strings.Split(req.ID, "/")
	if len(fields) != 3 || !validSnowflake(fields[0]) || !validSnowflake(fields[1]) || !validReactionEmoji(fields[2]) {
		resp.Diagnostics.AddError("Invalid reaction import ID", "Expected channel_id/message_id/emoji.")
		return
	}
	for i, key := range []string{"channel_id", "message_id", "emoji"} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(key), fields[i])...)
	}
}

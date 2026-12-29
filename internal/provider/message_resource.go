package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.ResourceWithConfigure      = (*messageResource)(nil)
	_ resource.ResourceWithImportState    = (*messageResource)(nil)
	_ resource.ResourceWithValidateConfig = (*messageResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*messageResource)(nil)
)

func NewMessageResource() resource.Resource { return &messageResource{} }

type messageResource struct{ resourceClient }

type messageResourceModel struct {
	ChannelID         types.String `tfsdk:"channel_id"`
	ID                types.String `tfsdk:"id"`
	TTS               types.Bool   `tfsdk:"tts"`
	ReplyID           types.String `tfsdk:"reply_to_message_id"`
	ForwardMessageID  types.String `tfsdk:"forward_message_id"`
	ForwardChannelID  types.String `tfsdk:"forward_channel_id"`
	SharedClientTheme types.Object `tfsdk:"shared_client_theme"`
	Voice             types.Object `tfsdk:"voice"`
	IsVoiceMessage    types.Bool   `tfsdk:"is_voice_message"`
	Poll              types.Object `tfsdk:"poll"`
	PollExpiry        types.String `tfsdk:"poll_expiry"`
	PollAnswerIDs     types.List   `tfsdk:"poll_answer_ids"`
	PollFinalized     types.Bool   `tfsdk:"poll_finalized"`
	messageFields
}

func (r *messageResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_message"
}

func (r *messageResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := messageContentSchema()
	attrs["channel_id"] = resourceID("channel")
	attrs["id"] = assignedID("message")
	attrs["tts"] = messageCreationBool("Send using text-to-speech. Requires SEND_TTS_MESSAGES.")
	attrs["reply_to_message_id"] = messageReferenceID("Reply to this message in the same channel. The request fails if it no longer exists.")
	attrs["forward_message_id"] = messageReferenceID("Forward a snapshot of this message. Also set `forward_channel_id`. Omit additional content.")
	attrs["forward_channel_id"] = messageReferenceID("Channel of the forwarded message.")
	attrs["shared_client_theme"] = messageThemeSchema()
	attrs["poll"] = messagePollSchema()
	attrs["poll_expiry"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Poll expiry timestamp, if present."}
	attrs["poll_answer_ids"] = schema.ListAttribute{Computed: true, ElementType: types.Int64Type, MarkdownDescription: "IDs in answer order, suitable for discord_poll_answer_voters. Never assume a fixed numbering scheme."}
	attrs["poll_finalized"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether poll results are final. Null when Discord omits results."}
	attrs["voice"] = voiceMessageSchema()
	attrs["is_voice_message"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is an immutable voice message."}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a fixed [message](https://docs.discord.com/developers/resources/message#create-message) authored by the configured bot. The bot needs Read Message History for refresh. Import with `channel_id/message_id`. Use `discord_message_pin` to pin it. Mentions default to disabled on creation and editing. Omit optional content fields to preserve them. Message contents and upload data are stored in state.",
		Attributes:          attrs,
	}
}

func (r *messageResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var conf messageResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &conf)...)
	if resp.Diagnostics.HasError() {
		return
	}
	conf.validate(ctx, &resp.Diagnostics)
	conf.validateExtras(&resp.Diagnostics)
}

func (r *messageResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var conf messageResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &conf)...)
	if resp.Diagnostics.HasError() {
		return
	}
	conf.plan(ctx, req, resp, !conf.Voice.IsNull() || !conf.SharedClientTheme.IsNull() || !conf.ForwardMessageID.IsNull() || !conf.Poll.IsNull())
	if req.State.Raw.IsNull() {
		return
	}
	var prior messageResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if prior.IsComponentsV2.ValueBool() && known(conf.Poll) && !conf.IsComponentsV2.ValueBool() {
		resp.Diagnostics.AddError("Incompatible message poll", "To create a poll, send a separate message without Components V2.")
	}
	if prior.IsVoiceMessage.ValueBool() && conf.Voice.IsNull() && (conf.legacyContent() || known(conf.Files) || known(conf.ComponentsJSON) || known(conf.SuppressEmbeds)) {
		resp.Diagnostics.AddError("Voice messages cannot be edited", "Discord does not allow editing voice messages. Create a separate message or explicitly replace this one.")
	}
}

func (r *messageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config messageResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, files, err := config.createPayload(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Invalid message", err.Error())
		return
	}
	var created messageWire
	if err := sendMessage(ctx, r.client, "POST", channelPath(plan.ChannelID.ValueString())+"/messages", body, files, &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord message", err.Error())
		return
	}
	if !validSnowflake(created.ID) || created.ChannelID != plan.ChannelID.ValueString() {
		resp.Diagnostics.AddError("Unexpected Discord message identity", "The response did not identify a new message in the requested channel. Inspect the channel before retrying.")
		return
	}
	plan.ID = types.StringValue(created.ID)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("channel_id"), plan.ChannelID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), plan.ID)...)
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read message after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *messageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state messageResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord message", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *messageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior messageResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	channel, id := prior.ChannelID.ValueString(), prior.ID.ValueString()
	if !validSnowflake(channel) || !validSnowflake(id) || !plan.ID.Equal(prior.ID) || !plan.ChannelID.Equal(prior.ChannelID) {
		resp.Diagnostics.AddError("Unexpected Discord message identity", "Refresh and review a plan for the original channel and message.")
		return
	}
	live, err := ownMessage(ctx, r.client, channel, id)
	if err != nil {
		resp.Diagnostics.AddError("Unable to verify Discord message ownership", err.Error())
		return
	}
	if plan.IsComponentsV2.ValueBool() && !prior.IsComponentsV2.ValueBool() {
		current := prior
		if err := current.readPoll(ctx, live.Poll); err != nil || !current.PollExpiry.Equal(prior.PollExpiry) || !current.PollAnswerIDs.Equal(prior.PollAnswerIDs) {
			resp.Diagnostics.AddError("Unable to verify poll before Components V2 migration", "Refresh and review the poll that would be cleared.")
			return
		}
	}
	edit, err := plan.prepareEdit(ctx, prior.messageFields, live)
	if err != nil {
		resp.Diagnostics.AddError("Invalid message edit", err.Error())
		return
	}
	state := prior
	actual, err := edit.apply(ctx, r.client, &state.messageFields)
	if err != nil {
		resp.Diagnostics.AddError("Unable to update Discord message", err.Error())
	} else {
		state.Poll, state.Voice = plan.Poll, plan.Voice
	}
	if err := state.readExtras(ctx, actual); err != nil {
		resp.Diagnostics.AddError("Unable to read message after update", err.Error())
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *messageResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state messageResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	channel, id := state.ChannelID.ValueString(), state.ID.ValueString()
	if _, err := ownMessage(ctx, r.client, channel, id); err != nil {
		if !notFound(err) {
			resp.Diagnostics.AddError("Unable to verify Discord message ownership", err.Error())
		}
		return
	}
	if err := r.client.Delete(ctx, messageRoute(channel, id)); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord message", err.Error())
	}
}

func (r *messageResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	channel, id, ok := strings.Cut(req.ID, "/")
	if !ok || !validSnowflake(channel) || !validSnowflake(id) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected channel_id/message_id.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("channel_id"), channel)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

func (r *messageResource) readInto(ctx context.Context, m *messageResourceModel) error {
	a, err := ownMessage(ctx, r.client, m.ChannelID.ValueString(), m.ID.ValueString())
	if err != nil {
		return err
	}
	if err := m.readExtras(ctx, a); err != nil {
		return err
	}
	return m.refresh(ctx, a)
}

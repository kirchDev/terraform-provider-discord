package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type messagePinResource struct{ resourceClient }
type messagePinModel struct {
	ChannelID types.String `tfsdk:"channel_id"`
	MessageID types.String `tfsdk:"message_id"`
}

func NewMessagePinResource() resource.Resource { return &messagePinResource{} }

func (r *messagePinResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_message_pin"
}

func (r *messagePinResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "[Pins an existing message](https://docs.discord.com/developers/resources/message#pin-message) in a channel or thread. Requires `PIN_MESSAGES` and permission to read the message. Destroy unpins it and leaves the message intact. To pin an entire forum post in the parent channel, use `discord_forum_post.pinned`. Import with `channel_id/message_id`.",
		Attributes:          map[string]schema.Attribute{"channel_id": resourceID("channel or thread"), "message_id": resourceID("message")},
	}
}

func messagePinsPath(channelID string) string { return channelPath(channelID) + "/messages/pins" }
func (m messagePinModel) route() string {
	return messagePinsPath(m.ChannelID.ValueString()) + "/" + m.MessageID.ValueString()
}

func (r *messagePinResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan messagePinModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Write(ctx, "PUT", plan.route(), nil, nil); err != nil {
		resp.Diagnostics.AddError("Unable to pin Discord message", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *messagePinResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state messagePinModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var message struct {
		ID        string `json:"id"`
		ChannelID string `json:"channel_id"`
		Pinned    *bool  `json:"pinned"`
	}
	if err := r.client.Get(ctx, channelPath(state.ChannelID.ValueString())+"/messages/"+state.MessageID.ValueString(), &message); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read pinned Discord message", err.Error())
		return
	}
	if message.ID != state.MessageID.ValueString() || message.ChannelID != state.ChannelID.ValueString() || message.Pinned == nil {
		resp.Diagnostics.AddError("Unexpected Discord message", fmt.Sprintf("Expected pin status for message %s in channel %s.", state.MessageID.ValueString(), state.ChannelID.ValueString()))
		return
	}
	if !*message.Pinned {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *messagePinResource) Update(_ context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.State.Raw = req.Plan.Raw
}

func (r *messagePinResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state messagePinModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, state.route()); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to unpin Discord message", err.Error())
	}
}

func (r *messagePinResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	channel, id, ok := strings.Cut(req.ID, "/")
	if !ok || !validSnowflake(channel) || !validSnowflake(id) {
		resp.Diagnostics.AddError("Invalid pin import ID", "Expected channel_id/message_id.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("channel_id"), channel)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("message_id"), id)...)
}

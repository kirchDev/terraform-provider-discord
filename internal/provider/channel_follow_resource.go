package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type channelFollowResource struct{ resourceClient }
type channelFollowModel struct {
	ID               types.String `tfsdk:"id"`
	ChannelID        types.String `tfsdk:"channel_id"`
	WebhookChannelID types.String `tfsdk:"webhook_channel_id"`
	SourceVisible    types.Bool   `tfsdk:"source_visible"`
}

func NewChannelFollowResource() resource.Resource { return &channelFollowResource{} }

func (r *channelFollowResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_channel_follow"
}

func (r *channelFollowResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "[Follows an announcement channel](https://docs.discord.com/developers/resources/channel#follow-announcement-channel) by creating a channel follower webhook in another channel. Requires `MANAGE_WEBHOOKS` on the destination. Destroy removes only the follower webhook. Import with its webhook ID while the source channel is visible. Do not manage this webhook separately.",
		Attributes: map[string]schema.Attribute{
			"id":                 assignedID("channel follower webhook"),
			"channel_id":         resourceID("source announcement channel"),
			"webhook_channel_id": resourceID("destination channel"),
			"source_visible":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether Discord returned the source channel. If access is lost, the previous source ID is kept in state."},
		},
	}
}

func (r *channelFollowResource) refresh(ctx context.Context, m *channelFollowModel) error {
	var info webhookInfo
	if err := r.client.Get(ctx, "/webhooks/"+m.ID.ValueString(), &info); err != nil {
		return err
	}
	if info.ID != m.ID.ValueString() || info.Type != webhookChannelFollower || !validSnowflake(info.ChannelID) {
		return fmt.Errorf("webhook %s is not the expected channel follower", m.ID.ValueString())
	}
	m.WebhookChannelID = types.StringValue(info.ChannelID)
	m.SourceVisible = types.BoolValue(info.SourceChannel.ID != nil)
	if info.SourceChannel.ID != nil {
		if !validSnowflake(*info.SourceChannel.ID) {
			return fmt.Errorf("invalid follower source ID")
		}
		if known(m.ChannelID) && m.ChannelID.ValueString() != *info.SourceChannel.ID {
			return fmt.Errorf("webhook %s follows a different source channel", info.ID)
		}
		m.ChannelID = types.StringValue(*info.SourceChannel.ID)
	} else if !known(m.ChannelID) {
		return fmt.Errorf("source not visible. Restore access to the followed channel before importing webhook %s", info.ID)
	}
	return nil
}

func (r *channelFollowResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan channelFollowModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var created struct {
		ChannelID string `json:"channel_id"`
		WebhookID string `json:"webhook_id"`
	}
	body := map[string]any{"webhook_channel_id": plan.WebhookChannelID.ValueString()}
	if err := r.client.Write(ctx, "POST", channelPath(plan.ChannelID.ValueString())+"/followers", body, &created); err != nil {
		resp.Diagnostics.AddError("Unable to follow Discord channel", err.Error())
		return
	}
	if !validSnowflake(created.WebhookID) || created.ChannelID != plan.ChannelID.ValueString() {
		resp.Diagnostics.AddError("Unexpected Discord follower", "Expected the source channel ID and a new webhook ID.")
		return
	}
	plan.ID = types.StringValue(created.WebhookID)
	if err := r.refresh(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read new Discord follower", err.Error())
		plan.SourceVisible = types.BoolNull()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *channelFollowResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state channelFollowModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.refresh(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord channel follower", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *channelFollowResource) Update(_ context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.State.Raw = req.Plan.Raw
}

func (r *channelFollowResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state channelFollowModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.refresh(ctx, &state); err != nil {
		if !notFound(err) {
			resp.Diagnostics.AddError("Unable to verify Discord channel follower before removal", err.Error())
		}
		return
	}
	if err := r.client.Delete(ctx, "/webhooks/"+state.ID.ValueString()); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to remove Discord channel follower", err.Error())
	}
}

func (r *channelFollowResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid channel follower import ID", "Expected a follower webhook ID.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

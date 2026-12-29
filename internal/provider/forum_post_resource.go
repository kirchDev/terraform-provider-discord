package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

const forumThreadFlagPinned = 1 << 1

var errMissingForumStarter = errors.New("the starting message is missing (Discord 404, code 10008). The existing thread cannot be edited or imported without its starting message")

var (
	_ resource.ResourceWithConfigure      = (*forumPostResource)(nil)
	_ resource.ResourceWithImportState    = (*forumPostResource)(nil)
	_ resource.ResourceWithValidateConfig = (*forumPostResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*forumPostResource)(nil)
)

func NewForumPostResource() resource.Resource { return &forumPostResource{} }

type forumPostResource struct{ resourceClient }

type forumPostResourceModel struct {
	ChannelID           types.String `tfsdk:"channel_id"`
	ID                  types.String `tfsdk:"id"`
	Name                types.String `tfsdk:"name"`
	Tags                types.Set    `tfsdk:"tags"`
	AutoArchiveDuration types.Int64  `tfsdk:"auto_archive_duration"`
	RateLimitPerUser    types.Int64  `tfsdk:"rate_limit_per_user"`
	Pinned              types.Bool   `tfsdk:"pinned"`
	Archived            types.Bool   `tfsdk:"archived"`
	Locked              types.Bool   `tfsdk:"locked"`
	Flags               types.Int64  `tfsdk:"flags"`
	messageFields
}

func (r *forumPostResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_forum_post"
}

func (r *forumPostResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := messageContentSchema()
	attrs["channel_id"] = resourceID("forum or media channel")
	attrs["id"] = assignedID("post thread and its starting message")
	attrs["name"] = schema.StringAttribute{Required: true, MarkdownDescription: "Post title, 1–100 characters."}
	attrs["tags"] = schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType, MarkdownDescription: "Up to five forum tag IDs. Set an empty set to remove the tags."}
	attrs["auto_archive_duration"] = schema.Int64Attribute{Optional: true, Computed: true, Validators: []validator.Int64{int64OneOf(60, 1440, 4320, 10080)}, MarkdownDescription: "Minutes before archiving an inactive post (60, 1440, 4320 or 10080)."}
	attrs["rate_limit_per_user"] = schema.Int64Attribute{Optional: true, Computed: true, Validators: []validator.Int64{int64Between(0, 21600)}, MarkdownDescription: "Slowmode within the post, 0 to 21600 seconds."}
	attrs["pinned"] = schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Pin the post in its parent channel."}
	attrs["archived"] = schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Archive the post. Set explicitly to false to reopen it. Omit to respect automatic archiving."}
	attrs["locked"] = schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Restrict reopening to moderators."}
	attrs["flags"] = schema.Int64Attribute{Computed: true, MarkdownDescription: "Thread flags, separate from the starting message's flags."}
	resp.Schema = schema.Schema{Attributes: attrs, MarkdownDescription: "Manages a [forum or media post](https://docs.discord.com/developers/resources/channel#start-thread-in-forum-or-media-channel) and its starting message. Import by thread ID. The bot must be the author and needs Read Message History. Mentions default to disabled. Message content and upload data are stored in state. Destroy deletes the entire thread, including replies. If Discord confirms the starter was deleted, refresh keeps the last known state with a warning. A verified bot-owned thread can still be destroyed. Updates and new imports require a readable starter. To keep a verified thread, replace its configuration with a `removed` block and set `destroy = false`. If the bot cannot verify ownership, refresh can block even this plan. Restore access with the original bot. To leave the thread intact while refresh is blocked, first remove its configuration and back up state. Check the exact address with `state rm -dry-run`, then use `state rm` only to detach that address. Leaving the resource configured can trigger a new post on the next apply. Inspect the remaining thread in Discord before creating a replacement."}
}

func (r *forumPostResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var conf forumPostResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &conf)...)
	if resp.Diagnostics.HasError() {
		return
	}
	conf.validate(ctx, &resp.Diagnostics)
	checkStringLength(&resp.Diagnostics, path.Root("name"), conf.Name, 1, 100)
	if len(conf.Tags.Elements()) > 5 {
		resp.Diagnostics.AddAttributeError(path.Root("tags"), "Too many forum tags", "Discord allows at most five applied tags per post.")
	}
	for _, val := range conf.Tags.Elements() {
		if known(val) && !validSnowflake(val.(types.String).ValueString()) {
			resp.Diagnostics.AddAttributeError(path.Root("tags"), "Invalid forum tag", "Use non-zero decimal tag IDs.")
			break
		}
	}
}

func (r *forumPostResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var conf forumPostResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &conf)...)
	if !resp.Diagnostics.HasError() {
		conf.plan(ctx, req, resp, false)
	}
}

func (r *forumPostResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config forumPostResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	message, files, err := config.payload(ctx, nil, nil)
	if err != nil {
		resp.Diagnostics.AddError("Invalid forum message", err.Error())
		return
	}
	body := map[string]any{"name": plan.Name.ValueString(), "message": message}
	if known(config.AutoArchiveDuration) {
		body["auto_archive_duration"] = config.AutoArchiveDuration.ValueInt64()
	}
	if known(config.RateLimitPerUser) {
		body["rate_limit_per_user"] = config.RateLimitPerUser.ValueInt64()
	}
	if ids, ok, err := strSet(ctx, config.Tags); err != nil {
		resp.Diagnostics.AddError("Invalid tags", err.Error())
		return
	} else if ok {
		body["applied_tags"] = ids
	}
	var created channelDetails
	if err := sendMessage(ctx, r.client, "POST", channelPath(plan.ChannelID.ValueString())+"/threads", body, files, &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord forum post", err.Error())
		return
	}
	if !validSnowflake(created.ID) || created.Type != channelTypePublicThread || created.ParentID == nil || *created.ParentID != plan.ChannelID.ValueString() {
		resp.Diagnostics.AddError("Unexpected Discord post identity", fmt.Sprintf("The create response did not identify a post in this channel. Inspect channel %s and returned ID %q before retrying.", plan.ChannelID.ValueString(), created.ID))
		return
	}
	plan.ID = types.StringValue(created.ID)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("channel_id"), plan.ChannelID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), plan.ID)...)
	settings := map[string]any{}
	if config.Pinned.ValueBool() {
		settings["flags"] = created.Flags | forumThreadFlagPinned
	}
	if config.Archived.ValueBool() {
		settings["archived"] = true
	}
	if config.Locked.ValueBool() {
		settings["locked"] = true
	}
	if len(settings) > 0 {
		if err := r.client.Write(ctx, "PATCH", channelPath(created.ID), settings, nil); err != nil {
			resp.Diagnostics.AddError("Unable to set forum post flags", err.Error())
			return
		}
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read forum post after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *forumPostResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state forumPostResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if errors.Is(err, errMissingForumStarter) {
			resp.State = req.State
			resp.Diagnostics.AddWarning("Discord forum post is missing its starting message",
				fmt.Sprintf("Thread %s still exists. Keeping its last known state without recreating the post. Updates cannot restore the starting message. Destroy deletes the entire thread and all replies.", state.ID.ValueString()))
			return
		}
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord forum post", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (m forumPostResourceModel) threadSettings(ctx context.Context, live channelDetails) (map[string]any, error) {
	settings := map[string]any{}
	if m.Name.ValueString() != derefStr(live.Name) {
		settings["name"] = m.Name.ValueString()
	}
	if known(m.AutoArchiveDuration) && m.AutoArchiveDuration.ValueInt64() != live.ThreadMetadata.AutoArchiveDuration {
		settings["auto_archive_duration"] = m.AutoArchiveDuration.ValueInt64()
	}
	if known(m.RateLimitPerUser) && m.RateLimitPerUser.ValueInt64() != live.RateLimitPerUser {
		settings["rate_limit_per_user"] = m.RateLimitPerUser.ValueInt64()
	}
	if known(m.Locked) && m.Locked.ValueBool() != live.ThreadMetadata.Locked {
		settings["locked"] = m.Locked.ValueBool()
	}
	if known(m.Archived) && m.Archived.ValueBool() != live.ThreadMetadata.Archived {
		settings["archived"] = m.Archived.ValueBool()
	}
	if known(m.Pinned) && m.Pinned.ValueBool() != (live.Flags&forumThreadFlagPinned != 0) {
		flags := live.Flags &^ forumThreadFlagPinned
		if m.Pinned.ValueBool() {
			flags |= forumThreadFlagPinned
		}
		settings["flags"] = flags
	}
	if known(m.Tags) && !m.Tags.Equal(stringSetValue(live.AppliedTags)) {
		ids := []string{}
		if d := m.Tags.ElementsAs(ctx, &ids, false); d.HasError() {
			return nil, fmt.Errorf("reading post tags: %v", d.Errors())
		}
		settings["applied_tags"] = ids
	}
	return settings, nil
}

// Only differences from the final plan are candidates for a PATCH. If a
// candidate also changed since refresh, applying it would overwrite drift.
func (m forumPostResourceModel) pendingSettings(ctx context.Context, prior forumPostResourceModel, live channelDetails) (map[string]any, error) {
	settings, err := m.threadSettings(ctx, live)
	if err != nil || len(settings) == 0 {
		return settings, err
	}
	changes, err := prior.threadSettings(ctx, live)
	if err != nil {
		return nil, err
	}
	for key := range settings {
		if _, changed := changes[key]; changed {
			return nil, messageConflict(key)
		}
	}
	return settings, nil
}

func (r *forumPostResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state forumPostResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !validSnowflake(state.ChannelID.ValueString()) || !plan.ID.Equal(state.ID) || !plan.ChannelID.Equal(state.ChannelID) {
		resp.Diagnostics.AddError("Unexpected Discord post identity", "Refresh and review a plan for the original channel and post.")
		return
	}
	if err := r.edit(ctx, plan, &state); err != nil {
		resp.Diagnostics.AddError("Unable to update Discord forum post", err.Error())
	}
	// Preserve a confirmed starter edit even if the following thread edit failed.
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *forumPostResource) edit(ctx context.Context, plan forumPostResourceModel, state *forumPostResourceModel) error {
	prior := *state
	var settings map[string]any
	var edit messageEdit
	prepare := func() error {
		thread, message, err := r.fetch(ctx, &prior)
		if err != nil {
			return err
		}
		state.setThread(thread)
		settings, err = plan.pendingSettings(ctx, prior, thread)
		if err != nil {
			return err
		}
		edit, err = plan.prepareEdit(ctx, prior.messageFields, message)
		return err
	}
	if err := prepare(); err != nil {
		return err
	}
	route := channelPath(prior.ID.ValueString())
	if state.Archived.ValueBool() && (len(settings) > 0 || len(edit.body) > 0) {
		if settings["archived"] != false {
			return fmt.Errorf("post is archived. Set archived = false to reopen it before editing")
		}
		if err := r.client.Write(ctx, "PATCH", route, map[string]any{"archived": false}, nil); err != nil {
			return err
		}
		// Recheck both objects before using any attachment IDs or thread flags.
		if err := prepare(); err != nil {
			return err
		}
		if state.Archived.ValueBool() {
			return fmt.Errorf("the post is still archived after reopening")
		}
	}

	if _, err := edit.apply(ctx, r.client, &state.messageFields); err != nil {
		return err
	}
	if len(edit.body) > 0 {
		thread, err := r.fetchThread(ctx, state)
		if err != nil {
			return err
		}
		state.setThread(thread)
		settings, err = plan.pendingSettings(ctx, prior, thread)
		if err != nil {
			return err
		}
		if state.Archived.ValueBool() && len(settings) > 0 {
			return messageConflict("archived")
		}
	}
	if len(settings) == 0 {
		return nil
	}
	if err := r.client.Write(ctx, "PATCH", route, settings, nil); err != nil {
		return err
	}
	thread, message, err := r.fetch(ctx, state)
	if err != nil {
		return err
	}
	state.setThread(thread)
	if err := state.refresh(ctx, message); err != nil {
		return err
	}
	if known(plan.Files) && !state.Files.Equal(plan.Files) {
		return messageConflict("attachments")
	}
	if err := edit.plan.checkEdit(ctx, nil, state.messageFields); err != nil {
		return err
	}
	remaining, err := plan.threadSettings(ctx, thread)
	if err != nil {
		return err
	}
	if len(remaining) != 0 {
		return fmt.Errorf("the edited post did not confirm the planned settings. Refresh and review a new plan")
	}
	return nil
}

func (r *forumPostResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state forumPostResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, _, err := r.fetch(ctx, &state); err != nil && !errors.Is(err, errMissingForumStarter) {
		if !notFound(err) {
			resp.Diagnostics.AddError("Unable to verify Discord forum post", err.Error())
		}
		return
	}
	if err := r.client.Delete(ctx, channelPath(state.ID.ValueString())); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord forum post", err.Error())
	}
}

func (r *forumPostResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid post ID", "Use the numeric thread ID of the forum or media post.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

func (r *forumPostResource) fetchThread(ctx context.Context, m *forumPostResourceModel) (channelDetails, error) {
	var thread channelDetails
	id := m.ID.ValueString()
	if !validSnowflake(id) {
		return thread, fmt.Errorf("invalid forum post ID")
	}
	if err := r.client.Get(ctx, channelPath(id), &thread); err != nil {
		return thread, err
	}
	if thread.ID != id || thread.ParentID == nil || !validSnowflake(*thread.ParentID) || thread.Type != channelTypePublicThread || thread.ThreadMetadata == nil || known(m.ChannelID) && m.ChannelID.ValueString() != *thread.ParentID {
		return thread, fmt.Errorf("channel %s is not the expected forum or media post", id)
	}
	return thread, nil
}

func (r *forumPostResource) fetch(ctx context.Context, m *forumPostResourceModel) (channelDetails, messageWire, error) {
	thread, err := r.fetchThread(ctx, m)
	if err != nil {
		return thread, messageWire{}, err
	}
	var msg messageWire
	id := thread.ID
	importing := !known(m.ChannelID)
	if importing {
		if err := r.verifyParent(ctx, *thread.ParentID); err != nil {
			return thread, msg, err
		}
	}
	msg, err = ownMessage(ctx, r.client, id, id)
	if err == nil {
		return thread, msg, nil
	}

	// Only the thread GET can establish that the resource itself is gone.
	// An unknown starter is recoverable only for an already managed post.
	var api *client.APIError
	if !importing && errors.As(err, &api) && api.StatusCode == http.StatusNotFound && api.Code == 10008 &&
		api.Method == http.MethodGet && api.Path == messageRoute(id, id) {
		return thread, msg, r.verifyMissingStarter(ctx, m, thread)
	}
	return thread, msg, fmt.Errorf("cannot verify the starting message of existing thread %s: %v", id, err)
}

func (r *forumPostResource) verifyParent(ctx context.Context, id string) error {
	parent, err := readChannel(ctx, r.client, id)
	if err != nil {
		return fmt.Errorf("unable to verify the post's parent channel: %v", err)
	}
	if parent.ID != id || parent.Type != channelTypeForum && parent.Type != channelTypeMedia {
		return fmt.Errorf("the post's parent must be a forum or media channel")
	}
	return nil
}

// Without a starter, verify the thread creator against the authenticated user
// again on each refresh and delete. Never propagate an auxiliary 404 as a
// missing thread. Older states do not have an author_id.
func (r *forumPostResource) verifyMissingStarter(ctx context.Context, m *forumPostResourceModel, thread channelDetails) error {
	owner := derefStr(thread.OwnerID)
	if !validSnowflake(owner) || known(m.AuthorID) && owner != m.AuthorID.ValueString() {
		return fmt.Errorf("cannot verify the creator of thread %s without its starting message", thread.ID)
	}
	var bot struct {
		ID string `json:"id"`
	}
	if err := r.client.Get(ctx, "/users/@me", &bot); err != nil {
		return fmt.Errorf("unable to identify the current bot: %v", err)
	}
	if owner != bot.ID {
		return fmt.Errorf("thread %s was not created by the configured bot", thread.ID)
	}
	if err := r.verifyParent(ctx, m.ChannelID.ValueString()); err != nil {
		return err
	}
	return errMissingForumStarter
}

func (r *forumPostResource) readInto(ctx context.Context, m *forumPostResourceModel) error {
	a, message, err := r.fetch(ctx, m)
	if err != nil {
		return err
	}
	m.setThread(a)
	return m.refresh(ctx, message)
}

func (m *forumPostResourceModel) setThread(a channelDetails) {
	m.ChannelID = types.StringPointerValue(a.ParentID)
	m.Name = types.StringPointerValue(a.Name)
	m.RateLimitPerUser = types.Int64Value(a.RateLimitPerUser)
	m.Flags = types.Int64Value(a.Flags)
	m.Pinned = types.BoolValue(a.Flags&forumThreadFlagPinned != 0)
	m.Archived = types.BoolValue(a.ThreadMetadata.Archived)
	m.Locked = types.BoolValue(a.ThreadMetadata.Locked)
	m.AutoArchiveDuration = types.Int64Value(a.ThreadMetadata.AutoArchiveDuration)
	m.Tags = stringSetValue(a.AppliedTags)
}

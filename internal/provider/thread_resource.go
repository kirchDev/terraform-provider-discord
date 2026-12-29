package provider

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// --- Public, private and announcement threads. The
// parent channel forces replacement; the thread is then addressed globally by id
// (/channels/{id}) for read/update/delete like any channel. Thread-specific state
// (archived/locked/auto_archive_duration/invitable) lives under thread_metadata. ---

var (
	_ resource.Resource                = (*threadResource)(nil)
	_ resource.ResourceWithConfigure   = (*threadResource)(nil)
	_ resource.ResourceWithImportState = (*threadResource)(nil)
)

// NewThreadResource returns a new discord_thread resource.
func NewThreadResource() resource.Resource {
	return &threadResource{}
}

type threadResource struct {
	client *client.Client
}

type threadResourceModel struct {
	MessageID           types.String `tfsdk:"message_id"`
	Type                types.Int64  `tfsdk:"type"`
	ServerID            types.String `tfsdk:"server_id"`
	OwnerID             types.String `tfsdk:"owner_id"`
	LastMessageID       types.String `tfsdk:"last_message_id"`
	ArchiveTimestamp    types.String `tfsdk:"archive_timestamp"`
	CreateTimestamp     types.String `tfsdk:"create_timestamp"`
	MessageCount        types.Int64  `tfsdk:"message_count"`
	MemberCount         types.Int64  `tfsdk:"member_count"`
	TotalMessageSent    types.Int64  `tfsdk:"total_message_sent"`
	ChannelID           types.String `tfsdk:"channel_id"`
	ID                  types.String `tfsdk:"id"`
	Name                types.String `tfsdk:"name"`
	AutoArchiveDuration types.Int64  `tfsdk:"auto_archive_duration"`
	RateLimitPerUser    types.Int64  `tfsdk:"rate_limit_per_user"`
	Archived            types.Bool   `tfsdk:"archived"`
	Locked              types.Bool   `tfsdk:"locked"`
	Invitable           types.Bool   `tfsdk:"invitable"`
}

const (
	channelTypeAnnouncementThread = 10
	channelTypePublicThread       = 11
	channelTypePrivateThread      = 12
)

func threadMessageReplacement(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	if req.ConfigValue.IsNull() {
		return
	}
	var old threadResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	// A message-backed thread has the same ID as its starting message. On
	// import Discord does not say whether a public thread was created this way.
	resp.RequiresReplace = old.Type.ValueInt64() == channelTypePrivateThread || !req.PlanValue.Equal(old.ID)
}

func (r *threadResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_thread"
}

func (r *threadResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Discord thread. Omit both `message_id` and `type` for a standalone public thread (type 11). See [Thread Created messages](https://docs.discord.com/developers/resources/message#message-reference-content-attribution-thread-created-messages). Use `message_id` to [start a public or announcement thread from a message](https://docs.discord.com/developers/resources/channel#start-thread-from-message), or `type = 12` for a standalone private thread in a text channel. Import with the thread ID. Discord does not identify a source message on read. Destroy deletes the thread and its messages.",
		Attributes: map[string]schema.Attribute{
			"message_id": schema.StringAttribute{
				Optional: true, Computed: true, Validators: []validator.String{snowflakeValidator{}},
				MarkdownDescription: "Existing message in the parent channel. Discord derives the thread type. Each message can start only one thread. Changing to a different message replaces the thread. After import, set this to the thread ID only if it was created from a message.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplaceIf(threadMessageReplacement, "A different source message replaces the thread.", "A different source message replaces the thread.")},
			},
			"type": schema.Int64Attribute{
				Optional: true, Computed: true, Validators: []validator.Int64{int64OneOf(10, 11, 12)},
				MarkdownDescription: "Thread type. Standalone threads in text channels use `11` (public, default) or `12` (private). With `message_id`, Discord selects the type. Specify `10` (announcement) or `11` only to verify that selection. Creating a new announcement thread requires `message_id`. Changing the type replaces the thread.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplaceIfConfigured()},
			},
			"owner_id":           schema.StringAttribute{Computed: true, MarkdownDescription: "Thread creator ID."},
			"server_id":          schema.StringAttribute{Computed: true, MarkdownDescription: "Guild ID."},
			"last_message_id":    schema.StringAttribute{Computed: true, MarkdownDescription: "Latest message ID, when available."},
			"archive_timestamp":  schema.StringAttribute{Computed: true, MarkdownDescription: "When the archive status last changed."},
			"create_timestamp":   schema.StringAttribute{Computed: true, MarkdownDescription: "When the thread was created, if available."},
			"message_count":      schema.Int64Attribute{Computed: true, MarkdownDescription: "Current message count. May be inaccurate for older threads."},
			"member_count":       schema.Int64Attribute{Computed: true, MarkdownDescription: "Approximate member count, capped at 50."},
			"total_message_sent": schema.Int64Attribute{Computed: true, MarkdownDescription: "Total messages sent, including deleted messages."},

			"channel_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the parent channel the thread is created in.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the thread.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Thread name.",
				Required:            true,
			},
			"auto_archive_duration": schema.Int64Attribute{
				MarkdownDescription: "Minutes of inactivity before the thread is archived (60, 1440, 4320, or 10080).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64OneOf(60, 1440, 4320, 10080)},
			},
			"rate_limit_per_user": schema.Int64Attribute{
				MarkdownDescription: "Slowmode in seconds (0–21600).",
				Validators:          []validator.Int64{int64Between(0, 21600)},
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"archived": schema.BoolAttribute{
				MarkdownDescription: "Whether the thread is archived.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"locked": schema.BoolAttribute{
				MarkdownDescription: "Whether the thread is locked (only moderators can unarchive it).",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"invitable": schema.BoolAttribute{
				MarkdownDescription: "Whether non-moderators can add others to a private thread. Retained in state and ignored on public and announcement threads.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
		},
	}
}

func (r *threadResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m threadResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if m.Type.ValueInt64() == channelTypePrivateThread && known(m.MessageID) {
		resp.Diagnostics.AddAttributeError(path.Root("type"), "Conflicting thread origin", "A private thread cannot be started from a message. Omit message_id or use a public or announcement thread.")
	}
	if m.Invitable.ValueBool() && (known(m.MessageID) || known(m.Type) && m.Type.ValueInt64() != channelTypePrivateThread) {
		resp.Diagnostics.AddAttributeWarning(path.Root("invitable"), "Thread invitations setting ignored", "Only private threads support invitable. For compatibility the value stays in state without being sent to Discord.")
	}
	if n := utf8.RuneCountInString(m.Name.ValueString()); known(m.Name) && (n < 1 || n > 100) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid thread name", "Use 1–100 characters.")
	}
}

// Type 10 is a valid existing thread even when Discord returns no evidence
// of its source message. Only a new announcement thread needs a source.
func (r *threadResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var config threadResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || config.Type.ValueInt64() != channelTypeAnnouncementThread || !config.MessageID.IsNull() {
		return
	}
	if !req.State.Raw.IsNull() {
		var prior threadResourceModel
		resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
		if prior.Type.ValueInt64() == channelTypeAnnouncementThread && (config.ChannelID.IsUnknown() || config.ChannelID.Equal(prior.ChannelID)) {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(path.Root("message_id"), "Missing announcement message", "Set message_id to start a new announcement thread.")
}

func (r *threadResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	r.client = c
}

func (r *threadResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan threadResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{"name": plan.Name.ValueString()}
	route := channelPath(plan.ChannelID.ValueString())
	if plan.Type.ValueInt64() == channelTypeAnnouncementThread && !known(plan.MessageID) {
		resp.Diagnostics.AddAttributeError(path.Root("message_id"), "Missing announcement message", "Set message_id to start a new announcement thread.")
		return
	}
	if known(plan.MessageID) {
		route += "/messages/" + plan.MessageID.ValueString()
	} else {
		kind := int64(channelTypePublicThread)
		if known(plan.Type) {
			kind = plan.Type.ValueInt64()
		}
		body["type"] = kind
		if kind == channelTypePrivateThread {
			body["invitable"] = plan.Invitable.ValueBool()
		} else if plan.Invitable.ValueBool() {
			resp.Diagnostics.AddWarning("Thread invitations setting ignored", "Only private threads support invitable. The public thread retains this value in state only.")
		}
	}
	if v := plan.AutoArchiveDuration; !v.IsNull() && !v.IsUnknown() {
		body["auto_archive_duration"] = v.ValueInt64()
	}
	if v := plan.RateLimitPerUser; !v.IsNull() && !v.IsUnknown() {
		body["rate_limit_per_user"] = v.ValueInt64()
	}

	var created channelDetails
	if err := r.client.Write(ctx, "POST", route+"/threads", body, &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord thread", err.Error())
		return
	}
	if !validSnowflake(created.ID) || created.ParentID == nil || *created.ParentID != plan.ChannelID.ValueString() || created.Type < channelTypeAnnouncementThread || created.Type > channelTypePrivateThread {
		resp.Diagnostics.AddError("Unexpected Discord thread", fmt.Sprintf("Discord returned ID %q with an invalid thread identity or unexpected parent. Inspect the channel before retrying.", created.ID))
		return
	}
	plan.ID = types.StringValue(created.ID)
	// Retain the identity of the acknowledged POST even if an origin assertion,
	// follow-up PATCH or refresh fails. Never infer the source from a thread ID.
	identity := threadResourceModel{ID: plan.ID, ChannelID: plan.ChannelID, Type: types.Int64Value(int64(created.Type))}
	if known(plan.MessageID) && created.ID == plan.MessageID.ValueString() && created.Type != channelTypePrivateThread {
		identity.MessageID = plan.MessageID
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &identity)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(plan.MessageID) && created.ID != plan.MessageID.ValueString() {
		resp.Diagnostics.AddError("Unexpected Discord thread ID", fmt.Sprintf("Requested message %s but received thread %s. The returned identity was saved. Check it before retrying.", plan.MessageID.ValueString(), created.ID))
		return
	}
	if known(plan.Type) && plan.Type.ValueInt64() != int64(created.Type) || !known(plan.Type) && !known(plan.MessageID) && created.Type != channelTypePublicThread || known(plan.MessageID) && created.Type == channelTypePrivateThread {
		resp.Diagnostics.AddError("Unexpected Discord thread type", fmt.Sprintf("Discord created thread %s with type %d. This conflicts with the requested type or source. Its identity was saved. Check it before retrying.", created.ID, created.Type))
		return
	}
	if plan.Archived.ValueBool() || plan.Locked.ValueBool() {
		settings := map[string]any{"archived": plan.Archived.ValueBool(), "locked": plan.Locked.ValueBool()}
		if err := r.client.Write(ctx, "PATCH", channelPath(created.ID), settings, nil); err != nil {
			resp.Diagnostics.AddError("Unable to apply initial Discord thread settings", err.Error())
			return
		}
	}

	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read thread after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *threadResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state threadResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord thread", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func threadPatch(plan, prior threadResourceModel) map[string]any {
	body := map[string]any{}
	if known(plan.Name) && !plan.Name.Equal(prior.Name) {
		body["name"] = plan.Name.ValueString()
	}
	if known(plan.AutoArchiveDuration) && !plan.AutoArchiveDuration.Equal(prior.AutoArchiveDuration) {
		body["auto_archive_duration"] = plan.AutoArchiveDuration.ValueInt64()
	}
	if known(plan.RateLimitPerUser) && !plan.RateLimitPerUser.Equal(prior.RateLimitPerUser) {
		body["rate_limit_per_user"] = plan.RateLimitPerUser.ValueInt64()
	}
	if known(plan.Archived) && !plan.Archived.Equal(prior.Archived) {
		body["archived"] = plan.Archived.ValueBool()
	}
	if known(plan.Locked) && !plan.Locked.Equal(prior.Locked) {
		body["locked"] = plan.Locked.ValueBool()
	}
	if prior.Type.ValueInt64() == channelTypePrivateThread && known(plan.Invitable) && !plan.Invitable.Equal(prior.Invitable) {
		body["invitable"] = plan.Invitable.ValueBool()
	}
	return body
}

func (r *threadResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior threadResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if body := threadPatch(plan, prior); len(body) > 0 {
		if prior.Archived.ValueBool() && body["archived"] != false {
			resp.Diagnostics.AddError("Thread is archived", "Set archived = false to unarchive this thread when editing its settings. Reapply archived = true after editing if required.")
			return
		}
		if err := r.client.Write(ctx, "PATCH", channelPath(plan.ID.ValueString()), body, nil); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord thread", err.Error())
			return
		}
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read thread after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *threadResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state threadResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, channelPath(state.ID.ValueString())); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord thread", err.Error())
	}
}

// ImportState accepts the thread id; channel_id is recovered from the thread.
func (r *threadResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid thread import ID", "Expected a thread ID.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// readInto GETs the thread by id and refreshes its fields from the channel object
// and its nested thread_metadata.
func (r *threadResource) readInto(ctx context.Context, m *threadResourceModel) error {
	var a channelDetails
	if err := r.client.Get(ctx, channelPath(m.ID.ValueString()), &a); err != nil {
		return err
	}
	if a.ID != m.ID.ValueString() || a.ParentID == nil || (known(m.ChannelID) && m.ChannelID.ValueString() != *a.ParentID) || a.ThreadMetadata == nil || a.Type < channelTypeAnnouncementThread || a.Type > channelTypePrivateThread {
		return fmt.Errorf("channel %s is not the expected thread", m.ID.ValueString())
	}
	// A forum post also has type 11. Check its parent only during import.
	// Existing configurations keep working even if a parent is no longer visible.
	if !known(m.ChannelID) && a.Type == channelTypePublicThread {
		parent, err := readChannel(ctx, r.client, *a.ParentID)
		if err != nil {
			return fmt.Errorf("unable to verify parent channel %s during import: %v", *a.ParentID, err)
		}
		if parent.ID != *a.ParentID {
			return fmt.Errorf("unexpected parent channel ID")
		}
		if parent.Type < 0 {
			return fmt.Errorf("missing or invalid parent channel type in Discord response")
		}
		if parent.Type == channelTypeForum || parent.Type == channelTypeMedia {
			return fmt.Errorf("thread %s is a forum or media post. Import it with discord_forum_post", a.ID)
		}
	}
	m.ChannelID = types.StringPointerValue(a.ParentID)
	m.Type = types.Int64Value(int64(a.Type))
	if !known(m.MessageID) {
		m.MessageID = types.StringNull()
	}
	m.OwnerID = types.StringPointerValue(a.OwnerID)
	m.ServerID = types.StringPointerValue(a.GuildID)
	m.ArchiveTimestamp = nullIfEmpty(&a.ThreadMetadata.ArchiveTimestamp)
	m.CreateTimestamp = types.StringPointerValue(a.ThreadMetadata.CreateTimestamp)
	m.MessageCount = types.Int64PointerValue(a.MessageCount)
	m.MemberCount = types.Int64PointerValue(a.MemberCount)
	m.TotalMessageSent = types.Int64PointerValue(a.TotalMessageSent)
	m.LastMessageID = types.StringPointerValue(a.LastMessageID)
	m.Name = types.StringPointerValue(a.Name)
	m.RateLimitPerUser = types.Int64Value(a.RateLimitPerUser)
	m.Archived = types.BoolValue(a.ThreadMetadata.Archived)
	m.Locked = types.BoolValue(a.ThreadMetadata.Locked)
	m.AutoArchiveDuration = types.Int64Value(a.ThreadMetadata.AutoArchiveDuration)
	if a.Type == channelTypePrivateThread || !known(m.Invitable) {
		m.Invitable = types.BoolValue(a.ThreadMetadata.Invitable != nil && *a.ThreadMetadata.Invitable)
	}
	return nil
}

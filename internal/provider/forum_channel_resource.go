package provider

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// GUILD_FORUM and GUILD_MEDIA share post settings, validation and stable
// tag identity. Only forums have a layout. Only media channels can hide downloads.
var (
	_ resource.Resource                     = (*forumChannelResource)(nil)
	_ resource.ResourceWithConfigure        = (*forumChannelResource)(nil)
	_ resource.ResourceWithImportState      = (*forumChannelResource)(nil)
	_ resource.ResourceWithConfigValidators = (*forumChannelResource)(nil)
)

// NewForumChannelResource returns a new discord_forum_channel resource.
func NewForumChannelResource() resource.Resource {
	return &forumChannelResource{kind: channelTypeForum}
}

type forumChannelResource struct {
	kind   int
	client *client.Client
}

// forumTagModel is one entry of available_tags in tfsdk form.
type forumTagModel struct {
	Key       types.String `tfsdk:"key"`
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	Moderated types.Bool   `tfsdk:"moderated"`
	EmojiID   types.String `tfsdk:"emoji_id"`
	EmojiName types.String `tfsdk:"emoji_name"`
}

var forumTagAttrTypes = map[string]attr.Type{
	"key":        types.StringType,
	"id":         types.StringType,
	"name":       types.StringType,
	"moderated":  types.BoolType,
	"emoji_id":   types.StringType,
	"emoji_name": types.StringType,
}

// forum wire types.
type forumTagWire struct {
	ID        string  `json:"id,omitempty"`
	Name      string  `json:"name"`
	Moderated bool    `json:"moderated"`
	EmojiID   *string `json:"emoji_id"`
	EmojiName *string `json:"emoji_name"`
}

type forumDefaultReactionWire struct {
	EmojiID   *string `json:"emoji_id"`
	EmojiName *string `json:"emoji_name"`
}

type postChannelModel interface {
	fields() *postChannelFields
}

type forumChannelResourceModel struct {
	postChannelFields
	DefaultForumLayout types.Int64 `tfsdk:"default_forum_layout"`
}

func (m *postChannelFields) fields() *postChannelFields { return m }

func (r *forumChannelResource) model() postChannelModel {
	if r.kind == channelTypeMedia {
		return &mediaChannelResourceModel{}
	}
	return &forumChannelResourceModel{}
}

type postChannelFields struct {
	Flags                         types.Int64  `tfsdk:"flags"`
	IsSpoilerChannel              types.Bool   `tfsdk:"is_spoiler_channel"`
	RateLimitPerUser              types.Int64  `tfsdk:"rate_limit_per_user"`
	DefaultAutoArchiveDuration    types.Int64  `tfsdk:"default_auto_archive_duration"`
	ServerID                      types.String `tfsdk:"server_id"`
	ID                            types.String `tfsdk:"id"`
	Name                          types.String `tfsdk:"name"`
	Category                      types.String `tfsdk:"category"`
	Topic                         types.String `tfsdk:"topic"`
	NSFW                          types.Bool   `tfsdk:"nsfw"`
	Position                      types.Int64  `tfsdk:"position"`
	DefaultSortOrder              types.Int64  `tfsdk:"default_sort_order"`
	DefaultReactionEmojiID        types.String `tfsdk:"default_reaction_emoji_id"`
	DefaultReactionEmojiName      types.String `tfsdk:"default_reaction_emoji_name"`
	AvailableTags                 types.List   `tfsdk:"available_tags"`
	DefaultThreadRateLimitPerUser types.Int64  `tfsdk:"default_thread_rate_limit_per_user"`
	SyncPermsWithCategory         types.Bool   `tfsdk:"sync_perms_with_category"`
	RequireTag                    types.Bool   `tfsdk:"require_tag"`
	Permissions                   types.Object `tfsdk:"permissions"`
}

func (r *forumChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_forum_channel"
	if r.kind == channelTypeMedia {
		resp.TypeName = req.ProviderTypeName + "_media_channel"
	}
}

func (r *forumChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a forum channel (`GUILD_FORUM`) in a Discord guild, including its tags, default " +
			"reaction, sort order and layout.\n\n" +
			"**Adding `key` to a forum whose tags predate it** — a configuration written before the attribute " +
			"existed, or a forum you have just imported — keeps the tag ids Discord already assigned: nothing in " +
			"state names a tag yet, so that one apply matches your new keys on by position. Add the keys on their " +
			"own, leaving every tag where and as it is, and apply; make the other changes afterwards, when " +
			"matching is on the keys alone and reordering, renaming and inserting are all safe. Move the list in " +
			"that first apply and the plan fails rather than attaching an id to the wrong tag.",
		Attributes: map[string]schema.Attribute{
			"flags":               channelFlagsAttribute(),
			"is_spoiler_channel":  spoilerChannelAttribute(),
			"rate_limit_per_user": slowmodeAttribute(),
			"default_auto_archive_duration": schema.Int64Attribute{
				Optional: true, Computed: true, Validators: []validator.Int64{int64OneOf(60, 1440, 4320, 10080)},
				MarkdownDescription: "Default minutes of inactivity before posts are archived (60, 1440, 4320 or 10080).",
			},
			"server_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the guild.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the channel.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name":     schema.StringAttribute{MarkdownDescription: "Channel name.", Required: true},
			"category": schema.StringAttribute{MarkdownDescription: "Snowflake ID of the parent category.", Optional: true},
			"topic":    schema.StringAttribute{MarkdownDescription: "Post guidelines (the channel topic, up to 4096 characters).", Optional: true},
			"nsfw": schema.BoolAttribute{
				MarkdownDescription: "Whether the channel is age-restricted.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"position": schema.Int64Attribute{
				MarkdownDescription: "Sorting position of the channel.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"default_sort_order": schema.Int64Attribute{
				MarkdownDescription: "Default sort order of posts (`0` latest activity, `1` creation date).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64OneOf(0, 1)},
			},
			"default_forum_layout": schema.Int64Attribute{
				MarkdownDescription: "Default layout (`0` not set, `1` list, `2` gallery).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64OneOf(0, 1, 2)},
			},
			"default_reaction_emoji_id":   schema.StringAttribute{MarkdownDescription: "Snowflake ID of the default reaction emoji (custom emoji).", Optional: true},
			"default_reaction_emoji_name": schema.StringAttribute{MarkdownDescription: "Unicode emoji used as the default reaction.", Optional: true},
			"available_tags": schema.ListNestedAttribute{
				MarkdownDescription: "Up to 20 tags that can be applied to posts in this channel. To remove all tags, configure an empty list. Each tag carries a caller-chosen `key` that identifies it across applies.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.List{uniqueNestedKey("tag")},
				PlanModifiers:       []planmodifier.List{listplanmodifier.UseStateForUnknown(), forumTagIdentity()},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"key": schema.StringAttribute{
							MarkdownDescription: "Stable, caller-chosen key identifying this tag across applies. It is never sent " +
								"to Discord — it is what lets the provider keep the id Discord assigned when the tag is renamed, " +
								"re-emojied, toggled `moderated`, reordered, or has siblings inserted around it, so posts keep " +
								"the tag. Changing a key retires that tag and creates a new one with a fresh id, which strips it " +
								"from every post that carried it.",
							Required: true,
						},
						"id":         schema.StringAttribute{MarkdownDescription: "Snowflake ID of the tag, assigned by Discord.", Computed: true},
						"name":       schema.StringAttribute{MarkdownDescription: "Tag name.", Required: true},
						"moderated":  schema.BoolAttribute{MarkdownDescription: "Whether only moderators can apply the tag.", Optional: true, Computed: true, Default: booldefault.StaticBool(false)},
						"emoji_id":   schema.StringAttribute{MarkdownDescription: "Snowflake ID of the tag's custom emoji.", Optional: true},
						"emoji_name": schema.StringAttribute{MarkdownDescription: "Unicode emoji for the tag.", Optional: true},
					},
				},
			},
			"default_thread_rate_limit_per_user": threadSlowmodeAttribute(),
			"sync_perms_with_category": schema.BoolAttribute{
				MarkdownDescription: "When true, the channel's permission overwrites are synced to its parent category on create/update.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"require_tag": schema.BoolAttribute{
				MarkdownDescription: "Require at least one tag when creating a post (`REQUIRE_TAG`). Leave unset to keep Discord's value. When enabled, `discord_forum_post` must include at least one tag.",
				Optional:            true, Computed: true,
			},
			"permissions": channelPermissionsAttribute(),
		},
	}
	if r.kind == channelTypeMedia {
		resp.Schema.MarkdownDescription = "Manages a media channel (`GUILD_MEDIA`) and its post settings. Discord accepts `nsfw` on a subsequent update, so the provider applies that setting immediately after creation. Import with the channel ID. When adopting existing tags, add keys without changing their order or names, then apply before editing them."
		delete(resp.Schema.Attributes, "default_forum_layout")
		resp.Schema.Attributes["hide_media_download_options"] = schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Hide embedded media download options (`HIDE_MEDIA_DOWNLOAD_OPTIONS`). This is a presentation setting, not access control."}
	}
}

func (r *forumChannelResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return append(channelPermissionsConfigValidators(), guildChannelValidator{kind: r.kind})
}

func (r *forumChannelResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	model := r.model()
	resp.Diagnostics.Append(req.Config.Get(ctx, model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m := model.fields()
	if known(m.DefaultReactionEmojiID) && known(m.DefaultReactionEmojiName) {
		resp.Diagnostics.AddAttributeError(path.Root("default_reaction_emoji_name"), "Conflicting default reaction", "Use one of default_reaction_emoji_id and default_reaction_emoji_name.")
	}
	tags := m.AvailableTags.Elements()
	if len(tags) > 20 {
		resp.Diagnostics.AddAttributeError(path.Root("available_tags"), "Too many tags", "A channel can have up to 20 tags.")
	}
	for i, t := range tags {
		if !known(t) {
			continue
		}
		values := t.(types.Object).Attributes()
		at := path.Root("available_tags").AtListIndex(i)
		if known(values["emoji_id"]) && known(values["emoji_name"]) {
			resp.Diagnostics.AddAttributeError(at, "Conflicting tag emoji", "Use one of emoji_id and emoji_name.")
		}
		if name := values["name"].(types.String); known(name) && (name.ValueString() == "" || utf8.RuneCountInString(name.ValueString()) > 20) {
			resp.Diagnostics.AddAttributeError(at.AtName("name"), "Invalid tag name", "A tag name must have 1–20 characters.")
		}
	}
}

func (r *forumChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// body builds the create/update payload from the plan.
func (r *forumChannelResource) body(ctx context.Context, model postChannelModel, diags *diag.Diagnostics) map[string]any {
	m := model.fields()
	body := map[string]any{"name": m.Name.ValueString(), "type": r.kind}
	if known(m.RateLimitPerUser) {
		body["rate_limit_per_user"] = m.RateLimitPerUser.ValueInt64()
	}
	if known(m.DefaultAutoArchiveDuration) && m.DefaultAutoArchiveDuration.ValueInt64() != 0 {
		body["default_auto_archive_duration"] = m.DefaultAutoArchiveDuration.ValueInt64()
	}
	if v := m.Category; !v.IsNull() && !v.IsUnknown() {
		body["parent_id"] = nullableText(v)
	}
	if v := m.Topic; !v.IsNull() && !v.IsUnknown() {
		body["topic"] = nullableText(v)
	}
	if v := m.NSFW; !v.IsNull() && !v.IsUnknown() {
		body["nsfw"] = v.ValueBool()
	}
	if v := m.Position; !v.IsNull() && !v.IsUnknown() {
		body["position"] = v.ValueInt64()
	}
	if v := m.DefaultSortOrder; !v.IsNull() && !v.IsUnknown() {
		body["default_sort_order"] = v.ValueInt64()
	}
	if forum, ok := model.(*forumChannelResourceModel); ok && known(forum.DefaultForumLayout) {
		body["default_forum_layout"] = forum.DefaultForumLayout.ValueInt64()
	}
	if v := m.DefaultThreadRateLimitPerUser; !v.IsNull() && !v.IsUnknown() {
		body["default_thread_rate_limit_per_user"] = v.ValueInt64()
	}
	if (!m.DefaultReactionEmojiID.IsNull() && !m.DefaultReactionEmojiID.IsUnknown()) ||
		(!m.DefaultReactionEmojiName.IsNull() && !m.DefaultReactionEmojiName.IsUnknown()) {
		body["default_reaction_emoji"] = map[string]any{
			"emoji_id":   strPtrOrNil(m.DefaultReactionEmojiID),
			"emoji_name": strPtrOrNil(m.DefaultReactionEmojiName),
		}
	}
	if !m.AvailableTags.IsNull() && !m.AvailableTags.IsUnknown() {
		var tags []forumTagModel
		if d := m.AvailableTags.ElementsAs(ctx, &tags, false); d.HasError() {
			diags.Append(d...)
		} else {
			wire := make([]map[string]any, 0, len(tags))
			for _, t := range tags {
				entry := map[string]any{
					"name":       t.Name.ValueString(),
					"moderated":  t.Moderated.ValueBool(),
					"emoji_id":   strPtrOrNil(t.EmojiID),
					"emoji_name": strPtrOrNil(t.EmojiName),
				}
				if !t.ID.IsNull() && !t.ID.IsUnknown() && t.ID.ValueString() != "" {
					entry["id"] = t.ID.ValueString()
				}
				wire = append(wire, entry)
			}
			body["available_tags"] = wire
		}
	}
	return body
}

func (r *forumChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	model := r.model()
	plan := model.fields()
	resp.Diagnostics.Append(req.Plan.Get(ctx, model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := r.body(ctx, model, &resp.Diagnostics)
	if r.kind == channelTypeMedia {
		delete(body, "nsfw")
	}
	setChannelFlags(ctx, r.client, "", req.Config, body, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || setPermissionOverwrites(body, plan.Permissions, &resp.Diagnostics) {
		return
	}
	var created channelAttributes
	if err := r.client.Write(ctx, "POST", guildChannelsPath(plan.ServerID.ValueString()), body, &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord forum or media channel", err.Error())
		return
	}
	if !rememberChannel(ctx, resp, created, plan.ServerID, r.kind) {
		return
	}
	plan.ID = types.StringValue(created.ID)

	// Create Guild Channel omits GUILD_MEDIA from the documented NSFW
	// channel types. Modify Channel accepts it. Preserve identity on failure.
	if r.kind == channelTypeMedia && plan.NSFW.ValueBool() {
		if err := r.client.Write(ctx, "PATCH", channelPath(created.ID), map[string]any{"nsfw": true}, nil); err != nil {
			resp.Diagnostics.AddError("Media channel created without age restriction", "The channel exists. Apply the age restriction before posting. "+err.Error())
			return
		}
	}

	if plan.SyncPermsWithCategory.ValueBool() && !plan.Category.IsNull() {
		if err := syncPermsWithCategory(ctx, r.client, created.ID, plan.Category.ValueString()); err != nil {
			resp.Diagnostics.AddError("Unable to sync channel permissions with category", err.Error())
			return
		}
	}

	if err := r.readInto(ctx, model); err != nil {
		resp.Diagnostics.AddError("Unable to read forum or media channel after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *forumChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	model := r.model()
	resp.Diagnostics.Append(req.State.Get(ctx, model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, model); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord forum or media channel", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *forumChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	model := r.model()
	plan := model.fields()
	resp.Diagnostics.Append(req.Plan.Get(ctx, model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := r.body(ctx, model, &resp.Diagnostics)
	prepareChannelUpdate(ctx, r.client, req, plan.ID.ValueString(), body, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || setPermissionOverwrites(body, plan.Permissions, &resp.Diagnostics) {
		return
	}
	if err := r.client.Write(ctx, "PATCH", channelPath(plan.ID.ValueString()), body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to update Discord forum or media channel", err.Error())
		return
	}
	if plan.SyncPermsWithCategory.ValueBool() && !plan.Category.IsNull() {
		if err := syncPermsWithCategory(ctx, r.client, plan.ID.ValueString(), plan.Category.ValueString()); err != nil {
			resp.Diagnostics.AddError("Unable to sync channel permissions with category", err.Error())
			return
		}
	}

	if err := r.readInto(ctx, model); err != nil {
		resp.Diagnostics.AddError("Unable to read forum or media channel after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *forumChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	model := r.model()
	resp.Diagnostics.Append(req.State.Get(ctx, model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, channelPath(model.fields().ID.ValueString())); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord forum or media channel", err.Error())
	}
}

// ImportState accepts the channel id.
func (r *forumChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importGuildChannel(ctx, req, resp)
}

func (r *forumChannelResource) readInto(ctx context.Context, model postChannelModel) error {
	m := model.fields()
	a, err := readChannel(ctx, r.client, m.ID.ValueString())
	if err != nil {
		return err
	}
	if err := verifyGuildChannel(a, m.ID.ValueString(), m.ServerID.ValueString(), r.kind); err != nil {
		return err
	}
	m.ServerID = types.StringValue(*a.GuildID)
	m.Flags = types.Int64Value(a.Flags)
	m.IsSpoilerChannel = types.BoolValue(a.Flags&channelFlagSpoiler != 0)
	m.RateLimitPerUser = types.Int64Value(a.RateLimitPerUser)
	m.DefaultAutoArchiveDuration = types.Int64Value(a.DefaultAutoArchiveDuration)
	m.Name = types.StringPointerValue(a.Name)
	m.Category = keepClearedText(m.Category, a.ParentID)
	m.Topic = keepClearedText(m.Topic, a.Topic)
	m.NSFW = types.BoolValue(a.NSFW)
	m.Position = types.Int64Value(a.Position)
	if a.DefaultSortOrder != nil {
		m.DefaultSortOrder = types.Int64Value(*a.DefaultSortOrder)
	} else {
		m.DefaultSortOrder = types.Int64Null()
	}
	switch dest := model.(type) {
	case *forumChannelResourceModel:
		dest.DefaultForumLayout = types.Int64Value(a.DefaultForumLayout)
	case *mediaChannelResourceModel:
		dest.HideMediaDownloadOptions = types.BoolValue(a.Flags&channelFlagHideMediaDownloads != 0)
	}
	m.DefaultThreadRateLimitPerUser = types.Int64Value(a.DefaultThreadRateLimitPerUser)
	m.RequireTag = types.BoolValue(a.Flags&forumChannelFlagRequireTag != 0)
	if a.DefaultReactionEmoji != nil {
		m.DefaultReactionEmojiID = types.StringPointerValue(a.DefaultReactionEmoji.EmojiID)
		m.DefaultReactionEmojiName = types.StringPointerValue(a.DefaultReactionEmoji.EmojiName)
	} else {
		m.DefaultReactionEmojiID = types.StringNull()
		m.DefaultReactionEmojiName = types.StringNull()
	}

	// Read the keys out of the value being refreshed before overwriting it —
	// Discord does not store them, so this is the only place they survive.
	var diags diag.Diagnostics
	prior := forumTagModelsFromList(ctx, m.AvailableTags, &diags)
	if diags.HasError() {
		return fmt.Errorf("reading the tag keys already in state")
	}

	tagModels := make([]forumTagModel, 0, len(a.AvailableTags))
	for i, t := range a.AvailableTags {
		tagModels = append(tagModels, forumTagModel{
			Key:       forumTagKey(t.ID, i, prior),
			ID:        types.StringValue(t.ID),
			Name:      types.StringValue(t.Name),
			Moderated: types.BoolValue(t.Moderated),
			EmojiID:   types.StringPointerValue(t.EmojiID),
			EmojiName: types.StringPointerValue(t.EmojiName),
		})
	}
	list, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: forumTagAttrTypes}, tagModels)
	if d.HasError() {
		return fmt.Errorf("building available_tags state: %v", d.Errors())
	}
	m.AvailableTags = list
	return applyLivePermissions(&m.Permissions, a.PermissionOverwrites)
}

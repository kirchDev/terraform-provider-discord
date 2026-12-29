package provider

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// GUILD_FORUM and GUILD_MEDIA share post settings, validation and stable
// tag identity. Only forums manage layout and tag search defaults. Only media channels can hide downloads.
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
	DefaultForumLayout types.Int64  `tfsdk:"default_forum_layout"`
	DefaultTagSetting  types.String `tfsdk:"default_tag_setting"`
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
			"default_tag_setting": schema.StringAttribute{
				MarkdownDescription: "Default post tag matching mode. Use `match_all` for all selected tags or `match_some` for at least one. " +
					"Omit or set to null to leave Discord's value unmanaged. `data.discord_thread_search.tag_setting` applies to one search. " +
					"Only the [v10 OpenAPI](https://github.com/discord/discord-api-spec#spec-conventions) defines this channel field. " +
					"For a critical forum, create or import it first, verify the ID and guild, then add the setting in a second apply. " +
					"An omitted readback leaves the requested setting unconfirmed and fails the write. A different value or explicit null also fails. " +
					"A failed create can taint the forum. Discard replacement plans, make a protected state backup and verify the channel ID, guild and actual settings in Discord. " +
					"Only for a verified instance marked in error, run `tofu untaint ADDRESS` or `terraform untaint ADDRESS`, then plan again with refresh enabled. " +
					"If no ID was saved, check Discord before retrying and import only the matching forum at a free address. " +
					"If a saved ID is never readable, first restore access with the original bot. " + forumLossRecovery + " " +
					"While configured, `prevent_destroy` blocks planned destruction. It cannot restore a lost binding. " +
					"Avoid `-refresh=false`. For a tainted instance, `create_before_destroy` can create another forum before the original is checked.",
				Optional: true, Computed: true,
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
				MarkdownDescription: "Up to 20 tags that can be applied to posts in this channel. Omit or set to `null` to read Discord's tags without managing them. " +
					"Configure an empty list (`[]`) to remove all tags. Each tag carries a caller-chosen `key` that identifies it across applies.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.List{uniqueNestedKey("tag")},
				PlanModifiers: []planmodifier.List{forumTagIdentity()},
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
				MarkdownDescription: categorySyncDescription,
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
		delete(resp.Schema.Attributes, "default_tag_setting")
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
	if forum, ok := model.(*forumChannelResourceModel); ok {
		validateDefaultTagSetting(forum.DefaultTagSetting, &resp.Diagnostics)
	}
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

func validateDefaultTagSetting(setting types.String, diags *diag.Diagnostics) {
	if known(setting) && !validTagSetting(setting.ValueString()) {
		diags.AddAttributeError(path.Root("default_tag_setting"), "Invalid default tag setting", "Use match_all or match_some.")
	}
}

// An omitted Optional+Computed setting can still be known in the plan.
// Only configuration can establish ownership of this channel default.
func (r *forumChannelResource) setDefaultTagSetting(ctx context.Context, config tfsdk.Config, state *tfsdk.State, model postChannelModel, body map[string]any, diags *diag.Diagnostics) types.String {
	forum, ok := model.(*forumChannelResourceModel)
	if !ok {
		return types.StringNull()
	}
	var setting, prior types.String
	p := path.Root("default_tag_setting")
	diags.Append(config.GetAttribute(ctx, p, &setting)...)
	if state != nil {
		diags.Append(state.GetAttribute(ctx, p, &prior)...)
		// With lifecycle.ignore_changes the plan keeps the prior value
		// even though configuration contains a different setting. It is not
		// sent, but the check before the write still covers it.
		if known(setting) && !setting.Equal(prior) && forum.DefaultTagSetting.Equal(prior) {
			return prior
		}
	}
	validateDefaultTagSetting(setting, diags)
	if setting.IsUnknown() {
		diags.AddAttributeError(p, "Unknown default tag setting", "The tag setting must be known before applying the channel change.")
	}
	if !diags.HasError() && known(setting) && !setting.Equal(prior) {
		body["default_tag_setting"] = setting.ValueString()
	}
	return setting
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
	setting := r.setDefaultTagSetting(ctx, req.Config, nil, model, body, &resp.Diagnostics)
	if r.kind == channelTypeMedia {
		delete(body, "nsfw")
	}
	setChannelCreateFlags(ctx, req, body, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || setPermissionOverwrites(body, plan.Permissions, &resp.Diagnostics) {
		return
	}
	// Decode identity before any optional channel fields. The POST can
	// succeed even when a preview field has an unexpected JSON type.
	var created postChannelWrite
	if err := r.client.Write(ctx, "POST", guildChannelsPath(plan.ServerID.ValueString()), body, &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord forum or media channel", r.requestError(err))
		return
	}
	identity := channelAttributes{ID: created.ID, GuildID: created.GuildID}
	if created.Type != nil {
		identity.Type = *created.Type
	}
	if !rememberChannel(ctx, resp, identity, plan.ServerID, r.kind) {
		return
	}
	plan.ID = types.StringValue(created.ID)
	sync := plan.SyncPermsWithCategory.ValueBool() && known(plan.Category)
	category := plan.Category.ValueString()
	if r.kind == channelTypeForum {
		// Verify the guild, type and ID before changing permissions, even
		// if the POST only identified the channel by ID and type.
		if !r.readApplied(ctx, model, setting, created.DefaultTagSetting, &resp.State, &resp.Diagnostics) {
			resp.Diagnostics.Append(resp.Private.SetKey(ctx, forumPendingRead, []byte("true"))...)
			resp.Diagnostics.AddWarning("New forum not yet verified", forumReadRecovery)
			return
		}
		if !sync {
			return
		}
		if !resp.Diagnostics.HasError() && plan.Category.ValueString() != category {
			resp.Diagnostics.AddError("Unexpected forum category", "The new forum does not belong to the requested category. Its permissions were left unchanged.")
		}
		if resp.Diagnostics.HasError() {
			categorySyncSkipped(ctx, &resp.State, &resp.Diagnostics)
			return
		}
	}

	// Create Guild Channel omits GUILD_MEDIA from the documented NSFW
	// channel types. Modify Channel accepts it. Preserve identity on failure.
	if r.kind == channelTypeMedia && plan.NSFW.ValueBool() {
		if err := r.client.Write(ctx, "PATCH", channelPath(created.ID), map[string]any{"nsfw": true}, nil); err != nil {
			resp.Diagnostics.AddError("Media channel created without age restriction", "The channel exists. Apply the age restriction before posting. "+r.requestError(err))
			return
		}
	}

	if sync {
		if err := syncPermsWithCategory(ctx, r.client, created.ID, category, plan.ServerID.ValueString()); err != nil {
			categorySyncFailed(ctx, &resp.State, &resp.Diagnostics, err)
			return
		}
	}

	r.readApplied(ctx, model, setting, nil, &resp.State, &resp.Diagnostics)
}

func (r *forumChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	model := r.model()
	pending, d := req.Private.GetKey(ctx, forumPendingRead)
	resp.Diagnostics.Append(d...)
	resp.Diagnostics.Append(req.State.Get(ctx, model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.readInto(ctx, model); err != nil {
		if len(pending) > 0 {
			resp.Diagnostics.AddError("New forum not yet verified", strings.TrimSuffix(r.requestError(err), ".")+". "+forumReadRecovery)
		} else if r.missing(err, model.fields().ID.ValueString()) {
			resp.State.RemoveResource(ctx)
		} else {
			resp.Diagnostics.AddError("Unable to read Discord forum or media channel", r.requestError(err))
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
	if len(pending) > 0 && !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, forumPendingRead, nil)...)
	}
}

func (r *forumChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	model := r.model()
	plan := model.fields()
	resp.Diagnostics.Append(checkForumRead(req.Private.GetKey(ctx, forumPendingRead))...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, model)...)
	live := r.model()
	resp.Diagnostics.Append(req.State.Get(ctx, live)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, guild := plan.ID.ValueString(), plan.ServerID.ValueString()
	m := live.fields()
	if !validSnowflakes(id, guild) || !plan.ID.Equal(m.ID) || !plan.ServerID.Equal(m.ServerID) {
		resp.Diagnostics.AddError("Unexpected channel identity", "The plan and state must identify the same channel and guild. No update was sent.")
		return
	}
	priorTags := m.AvailableTags

	body := r.body(ctx, model, &resp.Diagnostics)
	setting := r.setDefaultTagSetting(ctx, req.Config, &req.State, model, body, &resp.Diagnostics)
	// Permissions, tags, flags and the category are all checked against
	// the same GET, including when a saved plan is applied.
	current := prepareChannelOverwrites(ctx, r.client, req, resp, body, plan.Permissions)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := r.readUpdateInto(ctx, live, current)
	if err != nil {
		resp.Diagnostics.AddError("Unable to verify Discord channel before update", forumRequestError(err))
		return
	}
	preparePostChannelTags(ctx, req, resp, plan.AvailableTags, priorTags, live, current.AvailableTags != nil, body)
	if resp.Diagnostics.HasError() {
		return
	}
	var changed postChannelWrite
	var result any
	if forum, ok := live.(*forumChannelResourceModel); ok {
		if _, changing := body["default_tag_setting"]; !changing && known(setting) && len(current.DefaultTagSetting) > 0 && !setting.Equal(forum.DefaultTagSetting) {
			resp.Diagnostics.Append(resp.State.Set(ctx, live)...)
			resp.Diagnostics.AddError("Unconfirmed forum tag setting", "The default changed since planning. Refresh and review a new plan. No update was sent.")
			return
		}
		result = &changed
	}
	prepareChannelUpdate(ctx, r.client, req, id, body, current, &resp.Diagnostics)
	if plan.AvailableTags.IsUnknown() {
		// Unmanaged tags may change after planning. Only the readback needs
		// the previous list to recover local keys by Discord ID.
		plan.AvailableTags = priorTags
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if len(body) != 0 {
		if err := r.client.Write(ctx, "PATCH", channelPath(id), body, result); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord forum or media channel", r.requestError(err))
			channelEditFailed(ctx, err, plan.SyncPermsWithCategory, plan.Category, &resp.State, &resp.Diagnostics)
			return
		}
	}
	if changed.ID != "" && changed.ID != id || changed.GuildID != nil && *changed.GuildID != guild || changed.Type != nil && *changed.Type != r.kind {
		resp.Diagnostics.AddError("Unexpected forum response", "The update returned a different channel, guild or channel type. No further changes were sent.")
		if plan.SyncPermsWithCategory.ValueBool() && plan.Category.ValueString() != "" {
			categorySyncSkipped(ctx, &resp.State, &resp.Diagnostics)
		}
		return
	}
	if plan.SyncPermsWithCategory.ValueBool() && !plan.Category.IsNull() {
		if err := syncPermsWithCategory(ctx, r.client, plan.ID.ValueString(), plan.Category.ValueString(), plan.ServerID.ValueString()); err != nil {
			categorySyncFailed(ctx, &resp.State, &resp.Diagnostics, err)
			return
		}
	}

	r.readApplied(ctx, model, setting, changed.DefaultTagSetting, &resp.State, &resp.Diagnostics)
	keepPlannedPosition(ctx, req, resp)
}

func (r *forumChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	model := r.model()
	resp.Diagnostics.Append(checkForumRead(req.Private.GetKey(ctx, forumPendingRead))...)
	resp.Diagnostics.Append(req.State.Get(ctx, model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := model.fields().ID.ValueString()
	if r.kind == channelTypeForum {
		if !validSnowflakes(id, model.fields().ServerID.ValueString()) {
			resp.Diagnostics.AddError("Incomplete forum identity", "Refresh to verify the channel ID and guild before deleting a forum.")
			return
		}
		if _, err := r.readInto(ctx, model); err != nil {
			if !r.missing(err, id) {
				resp.Diagnostics.AddError("Unable to verify Discord forum before deletion", r.requestError(err))
			}
			return
		}
	}
	if err := r.client.Delete(ctx, channelPath(id)); err != nil && !r.missing(err, id) {
		resp.Diagnostics.AddError("Unable to delete Discord forum or media channel", r.requestError(err))
	}
}

// ImportState accepts the channel id.
func (r *forumChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importGuildChannel(ctx, req, resp)
}

func (r *forumChannelResource) readInto(ctx context.Context, model postChannelModel) (*channelUpdateRead, error) {
	return r.readUpdateInto(ctx, model, nil)
}

func (r *forumChannelResource) readUpdateInto(ctx context.Context, model postChannelModel, a *channelUpdateRead) (*channelUpdateRead, error) {
	m := model.fields()
	importing := r.kind == channelTypeForum && m.ServerID.IsNull()
	if a == nil {
		var err error
		if a, err = readChannelUpdate(ctx, r.client, m.ID.ValueString()); err != nil {
			return nil, err
		}
	}
	if err := verifyGuildChannel(&a.channelAttributes, m.ID.ValueString(), m.ServerID.ValueString(), r.kind); err != nil {
		if r.kind == channelTypeForum {
			if importing && a.Type >= 0 && a.Type != r.kind && a.ID == m.ID.ValueString() &&
				a.GuildID != nil && validSnowflakes(a.ID, *a.GuildID) {
				// The type mismatch contains only the verified ID and numeric types.
				return nil, forumReadProblem(err.Error())
			}
			return nil, forumReadProblem("channel ID, type or guild does not match the requested forum")
		}
		return nil, err
	}
	if !validSnowflakes(a.ID, *a.GuildID) || a.Name == nil || *a.Name == "" {
		return nil, forumReadProblem("incomplete forum identity or name")
	}
	if a.AvailableTags == nil && len(m.AvailableTags.Elements()) != 0 {
		return nil, forumReadProblem("Discord omitted available_tags. Refresh and review a new plan before changing the channel")
	}
	ids := make(map[string]bool, len(a.AvailableTags))
	for _, tag := range a.AvailableTags {
		if !validSnowflake(tag.ID) || ids[tag.ID] || tag.Name == "" {
			return nil, forumReadProblem("incomplete or duplicate forum tag")
		}
		ids[tag.ID] = true
	}
	if forum, ok := model.(*forumChannelResourceModel); ok {
		mode, err := decodeTagSetting(a.DefaultTagSetting)
		if err != nil {
			return nil, err
		}
		forum.DefaultTagSetting = mode
	}
	err := applyPostChannel(ctx, model, &a.channelAttributes)
	if err != nil && r.kind == channelTypeForum {
		return nil, forumReadProblem("could not read the forum tags or permission overwrites into state")
	}
	return a, err
}

func applyPostChannel(ctx context.Context, model postChannelModel, a *channelAttributes) error {
	m := model.fields()
	m.ServerID = types.StringValue(*a.GuildID)
	flags := max(a.Flags, 0) // -1 marks a missing value.
	m.Flags = types.Int64Value(flags)
	m.IsSpoilerChannel = types.BoolValue(flags&channelFlagSpoiler != 0)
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
		dest.HideMediaDownloadOptions = types.BoolValue(flags&channelFlagHideMediaDownloads != 0)
	}
	m.DefaultThreadRateLimitPerUser = types.Int64Value(a.DefaultThreadRateLimitPerUser)
	m.RequireTag = types.BoolValue(flags&forumChannelFlagRequireTag != 0)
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

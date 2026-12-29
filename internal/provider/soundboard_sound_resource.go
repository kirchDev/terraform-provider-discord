package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// --- Manages a guild soundboard sound. The sound file is supplied as a base64
// data URI in the JSON body at creation; sound_data_uri is write-only and not
// refreshed in Read. Sounds live under /guilds/{server_id}/soundboard-sounds. ---

var (
	_ resource.ResourceWithModifyPlan     = (*soundboardSoundResource)(nil)
	_ resource.ResourceWithValidateConfig = (*soundboardSoundResource)(nil)
	_ resource.Resource                   = (*soundboardSoundResource)(nil)
	_ resource.ResourceWithConfigure      = (*soundboardSoundResource)(nil)
	_ resource.ResourceWithImportState    = (*soundboardSoundResource)(nil)
)

// NewSoundboardSoundResource returns a new discord_soundboard_sound resource.
func NewSoundboardSoundResource() resource.Resource {
	return &soundboardSoundResource{}
}

type soundboardSoundResource struct {
	client *client.Client
}

type soundboardSoundResourceModel struct {
	CreatorID    types.String  `tfsdk:"creator_id"`
	ServerID     types.String  `tfsdk:"server_id"`
	ID           types.String  `tfsdk:"id"`
	Name         types.String  `tfsdk:"name"`
	SoundDataURI types.String  `tfsdk:"sound_data_uri"`
	Volume       types.Float64 `tfsdk:"volume"`
	EmojiID      types.String  `tfsdk:"emoji_id"`
	EmojiName    types.String  `tfsdk:"emoji_name"`
	Available    types.Bool    `tfsdk:"available"`
}

// soundboardSoundAttributes mirrors a Discord soundboard sound object.
type soundboardSoundAttributes struct {
	User      expressionCreator `json:"user"`
	ID        string            `json:"sound_id"`
	GuildID   *string           `json:"guild_id"`
	Name      string            `json:"name"`
	Volume    float64           `json:"volume"`
	EmojiID   *string           `json:"emoji_id"`
	EmojiName *string           `json:"emoji_name"`
	Available bool              `json:"available"`
}

func (r *soundboardSoundResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_soundboard_sound"
}

func (r *soundboardSoundResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a [guild soundboard sound](https://docs.discord.com/developers/resources/soundboard#create-guild-soundboard-sound). Import with `server_id/sound_id`.",
		Attributes: map[string]schema.Attribute{
			"server_id":  resourceID("guild"),
			"creator_id": schema.StringAttribute{Computed: true, MarkdownDescription: "Uploader ID, when visible to the bot."},
			"id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the soundboard sound.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Sound name, 2–32 characters.",
				Required:            true,
			},
			"sound_data_uri": expressionUpload("MP3 or Ogg data URI up to 512 KiB and 5.2 seconds."),
			"volume": schema.Float64Attribute{
				MarkdownDescription: "Volume between 0 and 1. Discord defaults to 1 at creation. Omit to keep the current value.",
				Optional:            true,
				Computed:            true,
			},
			"emoji_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Custom emoji ID. Mutually exclusive with `emoji_name`. Omit both attributes to leave an existing emoji alone.",
				Optional:            true,
			},
			"emoji_name": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unicode emoji. Mutually exclusive with `emoji_id`. Set this to an empty string to remove either kind of emoji.",
				Optional:            true,
			},
			"available": schema.BoolAttribute{
				MarkdownDescription: "Whether the sound is available for use (may be false if the guild lost boosts).",
				Computed:            true,
			},
		},
	}
}

func (r *soundboardSoundResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *soundboardSoundResource) soundsPath(m *soundboardSoundResourceModel) string {
	return "/guilds/" + m.ServerID.ValueString() + "/soundboard-sounds"
}

func (r *soundboardSoundResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan soundboardSoundResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.SoundDataURI.ValueString() == "" {
		missingUpload(&resp.Diagnostics, "sound_data_uri")
		return
	}

	body := map[string]any{
		"name":  plan.Name.ValueString(),
		"sound": plan.SoundDataURI.ValueString(),
	}
	if v := plan.Volume; !v.IsNull() && !v.IsUnknown() {
		body["volume"] = v.ValueFloat64()
	}
	if v := plan.EmojiID; !v.IsNull() && !v.IsUnknown() {
		body["emoji_id"] = v.ValueString()
	}
	if v := plan.EmojiName; v.ValueString() != "" {
		body["emoji_name"] = v.ValueString()
	}

	var created struct {
		SoundID string `json:"sound_id"`
	}
	if err := r.client.Write(ctx, "POST", r.soundsPath(&plan), body, &created); err != nil {
		resp.Diagnostics.AddError("Unable to create Discord soundboard sound", err.Error())
		return
	}
	if !validSnowflake(created.SoundID) {
		resp.Diagnostics.AddError("Missing Discord ID", "The create response did not contain a valid ID. Check the guild before retrying.")
		return
	}
	plan.ID = types.StringValue(created.SoundID)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), plan.ServerID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), plan.ID)...)

	if err := r.readInto(ctx, &plan, false); err != nil {
		resp.Diagnostics.AddError("Unable to read soundboard sound after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *soundboardSoundResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state soundboardSoundResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state, false); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord soundboard sound", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *soundboardSoundResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior soundboardSoundResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{}
	if !plan.Name.Equal(prior.Name) {
		body["name"] = plan.Name.ValueString()
	}
	var config soundboardSoundResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(config.Volume) && !plan.Volume.Equal(prior.Volume) {
		body["volume"] = plan.Volume.ValueFloat64()
	}
	confirmEmoji, err := plan.patchEmoji(prior, config, body)
	if err != nil {
		resp.Diagnostics.AddError("Unable to update soundboard emoji", soundEmojiConflict)
		return
	}
	if len(body) > 0 {
		if err := r.client.Write(ctx, "PATCH", r.soundsPath(&plan)+"/"+plan.ID.ValueString(), body, nil); err != nil {
			resp.Diagnostics.AddError("Unable to update Discord soundboard sound", err.Error())
			return
		}
	}
	if err := r.readInto(ctx, &plan, confirmEmoji); err != nil {
		resp.Diagnostics.AddError("Unable to read soundboard sound after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

const soundEmojiConflict = "The planned emoji selection cannot be applied in place. Check ignore_changes for emoji_id and emoji_name. To change the emoji, manage both fields together and configure only the desired kind."

func (m soundboardSoundResourceModel) emojiConflict(prior soundboardSoundResourceModel) bool {
	if !known(m.EmojiID) || !known(m.EmojiName) {
		return false
	}
	// A retained empty name represents a missing Unicode emoji. A new empty
	// name requests removal of the custom ID as well.
	return !m.EmojiName.Equal(prior.EmojiName) || (m.EmojiName.ValueString() != "" && !m.EmojiID.Equal(prior.EmojiID))
}

// patchEmoji treats the selectors as a pair and reports whether a GET must
// confirm the result. Unmanaged computed values can both be unknown on a rename.
func (m soundboardSoundResourceModel) patchEmoji(prior, config soundboardSoundResourceModel, body map[string]any) (bool, error) {
	idChanged := !m.EmojiID.IsUnknown() && !m.EmojiID.Equal(prior.EmojiID)
	nameChanged := !m.EmojiName.IsUnknown() && !m.EmojiName.Equal(prior.EmojiName)
	if !idChanged && !nameChanged {
		return false, nil
	}
	if m.EmojiID.IsUnknown() || m.EmojiName.IsUnknown() || m.emojiConflict(prior) {
		return false, errors.New("planned emoji selection cannot be applied in place")
	}
	if m.EmojiID.Equal(prior.EmojiID) && nullableText(m.EmojiName) == nullableText(prior.EmojiName) {
		return true, nil // Only the local empty-string marker changed.
	}

	// The raw input can veto a change, never supply its value. In particular,
	// inheriting an ignored empty name must not authorize deleting a custom ID.
	custom := validSnowflake(m.EmojiID.ValueString()) && m.EmojiID.Equal(config.EmojiID) && config.EmojiName.IsNull()
	unicodeOrReset := m.EmojiID.IsNull() && known(m.EmojiName) && m.EmojiName.Equal(config.EmojiName) && config.EmojiID.IsNull()
	if !custom && !unicodeOrReset {
		return false, errors.New("planned emoji selection cannot be applied in place")
	}
	body["emoji_id"] = nullableText(m.EmojiID)
	body["emoji_name"] = nullableText(m.EmojiName)
	return true, nil
}

func (r *soundboardSoundResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state soundboardSoundResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Delete(ctx, r.soundsPath(&state)+"/"+state.ID.ValueString()); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to delete Discord soundboard sound", err.Error())
	}
}

// ImportState accepts "server_id/sound_id".
func (r *soundboardSoundResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 2 || !validSnowflake(parts[0]) || !validSnowflake(parts[1]) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected \"server_id/sound_id\".")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
}

// readInto GETs the sound by id and refreshes its fields. sound_data_uri is
// write-only and left as-is.
func (r *soundboardSoundResource) readInto(ctx context.Context, m *soundboardSoundResourceModel, confirmEmoji bool) error {
	var a soundboardSoundAttributes
	if confirmEmoji {
		// An omitted key leaves its invalid empty string in place. Explicit
		// JSON null clears the pointer and confirms the absence of that kind.
		a.EmojiID, a.EmojiName = new(string), new(string)
	}
	if err := r.client.Get(ctx, r.soundsPath(m)+"/"+m.ID.ValueString(), &a); err != nil {
		return err
	}
	if a.ID != m.ID.ValueString() {
		return fmt.Errorf("received a different soundboard sound ID")
	}
	if confirmEmoji && ((a.GuildID != nil && *a.GuildID != m.ServerID.ValueString()) ||
		!soundEmojiMatches(m.EmojiID, a.EmojiID) || !soundEmojiMatches(m.EmojiName, a.EmojiName)) {
		return fmt.Errorf("could not confirm the planned emoji selection for this sound. Refresh and check the sound before retrying")
	}
	m.CreatorID = types.StringPointerValue(a.User.ID)
	m.Name = types.StringValue(a.Name)
	m.Volume = types.Float64Value(a.Volume)
	m.EmojiID = types.StringPointerValue(a.EmojiID)
	m.EmojiName = keepClearedText(m.EmojiName, a.EmojiName)
	m.Available = types.BoolValue(a.Available)
	return nil
}

func soundEmojiMatches(planned types.String, actual *string) bool {
	if actual == nil {
		return planned.IsNull() || planned.Equal(types.StringValue(""))
	}
	return *actual != "" && *actual == planned.ValueString()
}

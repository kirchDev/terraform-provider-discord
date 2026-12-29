package provider

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The bot needs extra permissions to see an uploader. Decode only the ID.
type expressionCreator struct {
	ID *string `json:"id"`
}

func expressionUpload(description string) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, MarkdownDescription: description + " Required when creating or replacing. Discord does not return the data. Omit after import to keep the current file. Supplying a new file replaces the resource.",
		PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured()},
	}
}

// Discord does not return the original image, but an older local_image may
// have labelled the same bytes as PNG. Keep the newly configured URI in
// state and avoid replacing an emoji just to correct the media type.
func emojiImageUpload() schema.StringAttribute {
	const description = "Changing the image bytes replaces the emoji. A corrected media type alone updates state in place."
	return schema.StringAttribute{
		Optional:            true,
		MarkdownDescription: "128×128 JPEG, PNG, GIF, WebP or AVIF image data URI up to 256 KiB. Required when creating or replacing. Discord does not return the data. Omit after import to keep the emoji. " + description,
		PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(
			func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
				resp.RequiresReplace = !req.ConfigValue.IsNull() && !sameEmojiImage(req.StateValue, req.PlanValue)
			}, description, description)},
	}
}

func sameEmojiImage(before, after types.String) bool {
	if !known(before) || !known(after) {
		return false
	}
	oldType, oldImage, err := decodeDataURI(before.ValueString())
	if err != nil || len(oldImage) == 0 || len(oldImage) > 256*1024 || !slices.Contains(emojiMediaTypes, oldType) {
		return false
	}
	newType, newImage, err := decodeDataURI(after.ValueString())
	return err == nil && slices.Contains(emojiMediaTypes, newType) && bytes.Equal(oldImage, newImage)
}

func checkExpressionUpload(diags *diag.Diagnostics, name string, value types.String, sizeKiB int, formats ...string) {
	if !known(value) {
		return
	}
	mime, raw, err := decodeDataURI(value.ValueString())
	if err != nil || len(raw) == 0 || !slices.Contains(formats, mime) {
		diags.AddAttributeError(path.Root(name), "Invalid Discord upload", fmt.Sprintf("Supply a non-empty base64 data URI in one of these formats %v.", formats))
	} else if len(raw) > sizeKiB*1024 {
		diags.AddAttributeError(path.Root(name), "Discord upload too large", fmt.Sprintf("The decoded file exceeds %d KiB.", sizeKiB))
	}
}

// There is no GET for the original file. A missing upload must not prevent
// import or force replacement when management of that input stops.
func requireExpressionUpload(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse, name string) {
	if req.Plan.Raw.IsNull() {
		return
	}
	if !req.State.Raw.IsNull() {
		var before, after types.String
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("server_id"), &before)...)
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("server_id"), &after)...)
		if after.IsUnknown() || before.Equal(after) {
			return
		}
	}
	var value types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(name), &value)...)
	if !resp.Diagnostics.HasError() && value.IsNull() {
		missingUpload(&resp.Diagnostics, name)
	}
}

func missingUpload(diags *diag.Diagnostics, name string) {
	diags.AddAttributeError(path.Root(name), "Missing Discord upload", "Set "+name+" when creating or replacing this resource.")
}

func (r *stickerResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	requireExpressionUpload(ctx, req, resp, "file_data_uri")
}

func (r *emojiResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	requireExpressionUpload(ctx, req, resp, "image_data_uri")
}

func (r *soundboardSoundResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	requireExpressionUpload(ctx, req, resp, "sound_data_uri")
	if req.Plan.Raw.IsNull() || resp.Diagnostics.HasError() {
		return
	}
	var conf soundboardSoundResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &conf)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(conf.EmojiID) && known(conf.EmojiName) && !req.State.Raw.IsNull() {
		// A forced replacement can still be replanned without the ignored value.
		var prior soundboardSoundResourceModel
		resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
		if !resp.Diagnostics.HasError() && conf.emojiConflict(prior) {
			resp.Diagnostics.AddWarning("Conflicting sound emojis", soundEmojiConflict)
		}
		return
	}
	// Selecting one emoji kind also clears the other, even if it is in prior state.
	if known(conf.EmojiID) && conf.EmojiName.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("emoji_name"), types.StringNull())...)
	} else if known(conf.EmojiName) && conf.EmojiID.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("emoji_id"), types.StringNull())...)
	}
}

func (r *stickerResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var conf stickerResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &conf)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkStringLength(&resp.Diagnostics, path.Root("name"), conf.Name, 2, 30)
	if conf.Description.ValueString() != "" {
		checkStringLength(&resp.Diagnostics, path.Root("description"), conf.Description, 2, 100)
	}
	checkStringLength(&resp.Diagnostics, path.Root("tags"), conf.Tags, 0, 200)
	checkExpressionUpload(&resp.Diagnostics, "file_data_uri", conf.FileDataURI, 512, "image/png", "image/apng", "image/gif", "application/json", "application/json+lottie", "application/lottie+json")
}

func (r *emojiResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var conf emojiResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &conf)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkExpressionUpload(&resp.Diagnostics, "image_data_uri", conf.ImageDataURI, 256, emojiMediaTypes...)
	for _, role := range conf.Roles.Elements() {
		if known(role) && !validSnowflake(role.(types.String).ValueString()) {
			resp.Diagnostics.AddAttributeError(path.Root("roles"), "Invalid emoji role", "Use non-zero decimal role IDs.")
			return
		}
	}
}

func (r *soundboardSoundResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var conf soundboardSoundResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &conf)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkExpressionUpload(&resp.Diagnostics, "sound_data_uri", conf.SoundDataURI, 512, "audio/mpeg", "audio/mp3", "audio/ogg", "application/ogg")
	checkStringLength(&resp.Diagnostics, path.Root("name"), conf.Name, 2, 32)
	if v := conf.Volume.ValueFloat64(); v < 0 || v > 1 {
		resp.Diagnostics.AddAttributeError(path.Root("volume"), "Invalid sound volume", "Use a value between 0 and 1.")
	}
	if known(conf.EmojiID) && known(conf.EmojiName) {
		resp.Diagnostics.AddError("Conflicting sound emojis", "Set either emoji_id or emoji_name. To clear both, set just emoji_name to an empty string.")
	}
	if known(conf.EmojiID) && !validSnowflake(conf.EmojiID.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("emoji_id"), "Invalid sound emoji ID", "Use a non-zero decimal emoji ID.")
	}
}

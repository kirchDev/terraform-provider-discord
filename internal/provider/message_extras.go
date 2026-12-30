package provider

import (
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

const messageVoice int64 = 1 << 13

type messageTheme struct {
	Colors        []string `json:"colors"`
	GradientAngle int64    `json:"gradient_angle"`
	BaseMix       int64    `json:"base_mix"`
	BaseTheme     *int64   `json:"base_theme,omitempty"`
}

func messageReferenceID(description string) schema.StringAttribute {
	return schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: description + " Changing this setting replaces the message.", Validators: []validator.String{snowflakeValidator{}}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured()}}
}

func messageThemeSchema() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{Optional: true, Computed: true, MarkdownDescription: "Custom client theme to share. Changing the theme replaces this message.",
		PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplaceIfConfigured()},
		Attributes: map[string]schema.Attribute{
			"colors":         schema.ListAttribute{Required: true, ElementType: types.StringType, MarkdownDescription: "One to five six-digit hexadecimal colors, without a leading hash."},
			"gradient_angle": schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64Between(0, 360)}, MarkdownDescription: "Direction of the gradient in degrees, 0 to 360."},
			"base_mix":       schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64Between(0, 100)}, MarkdownDescription: "Color intensity, 0 to 100."},
			"base_theme":     schema.Int64Attribute{Optional: true, Computed: true, Validators: []validator.Int64{int64Between(0, 4)}, MarkdownDescription: "Base mode. 0 is unset, 1 dark, 2 light, 3 darker and 4 midnight."},
		}}
}

var themeColor = regexp.MustCompile("^[0-9a-fA-F]{6}$")

func (m messageResourceModel) themeBody(ctx context.Context) (messageTheme, error) {
	values := m.SharedClientTheme.Attributes()
	var theme messageTheme
	if d := values["colors"].(types.List).ElementsAs(ctx, &theme.Colors, false); d.HasError() {
		return theme, fmt.Errorf("reading theme colors: %v", d.Errors())
	}
	theme.GradientAngle = values["gradient_angle"].(types.Int64).ValueInt64()
	theme.BaseMix = values["base_mix"].(types.Int64).ValueInt64()
	theme.BaseTheme = values["base_theme"].(types.Int64).ValueInt64Pointer()
	return theme, nil
}

func (m *messageResourceModel) readExtras(ctx context.Context, a messageWire) error {
	if err := m.readPoll(ctx, a.Poll); err != nil {
		return err
	}
	m.TTS = types.BoolValue(a.TTS)
	m.IsVoiceMessage = types.BoolValue(a.Flags&messageVoice != 0)
	m.ReplyID = types.StringNull()
	m.ForwardMessageID = types.StringNull()
	m.ForwardChannelID = types.StringNull()
	if ref := a.Reference; ref != nil {
		if ref.Type == 1 {
			m.ForwardMessageID = nullIfEmpty(&ref.MessageID)
			m.ForwardChannelID = nullIfEmpty(&ref.ChannelID)
		} else if a.Type == 19 {
			m.ReplyID = nullIfEmpty(&ref.MessageID)
		}
	}
	typ := messageThemeSchema().GetType().(types.ObjectType)
	m.SharedClientTheme = types.ObjectNull(typ.AttrTypes)
	if a.Theme != nil {
		colors, d := types.ListValueFrom(ctx, types.StringType, a.Theme.Colors)
		if d.HasError() {
			return fmt.Errorf("reading theme colors: %v", d.Errors())
		}
		m.SharedClientTheme = types.ObjectValueMust(typ.AttrTypes, map[string]attr.Value{"colors": colors, "base_mix": types.Int64Value(a.Theme.BaseMix), "base_theme": types.Int64PointerValue(a.Theme.BaseTheme), "gradient_angle": types.Int64Value(a.Theme.GradientAngle)})
	}
	return nil
}

func voiceMessageSchema() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{Optional: true, MarkdownDescription: "Send an immutable [voice message](https://docs.discord.com/developers/resources/message#voice-messages) with one audio attachment. Supply your own audio and waveform. Changes replace the message. Omit after import. Audio remains in state.",
		PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplaceIfConfigured()},
		Attributes: map[string]schema.Attribute{
			"filename":      schema.StringAttribute{Required: true, MarkdownDescription: "Plain audio filename, for example `voice.ogg`."},
			"data_uri":      schema.StringAttribute{Required: true, Sensitive: true, MarkdownDescription: "Base64 audio data URI."},
			"duration_secs": schema.Float64Attribute{Required: true, MarkdownDescription: "Recording duration in seconds."},
			"waveform":      schema.StringAttribute{Required: true, MarkdownDescription: "Base64-encoded waveform preview, one byte per sample, up to 256 samples."},
		}}
}

func (m messageResourceModel) validateExtras(d *diag.Diagnostics) {
	checkMessagePoll(d, m.Poll)
	if known(m.Poll) && m.IsComponentsV2.ValueBool() {
		d.AddError("Incompatible message poll", "Components V2 does not support polls.")
	}
	if known(m.SharedClientTheme) {
		colors := m.SharedClientTheme.Attributes()["colors"].(types.List)
		if known(colors) && (len(colors.Elements()) == 0 || len(colors.Elements()) > 5) {
			d.AddAttributeError(path.Root("shared_client_theme").AtName("colors"), "Invalid theme colors", "Provide one to five colors.")
		}
		for _, c := range colors.Elements() {
			if known(c) && !themeColor.MatchString(c.(types.String).ValueString()) {
				d.AddAttributeError(path.Root("shared_client_theme").AtName("colors"), "Invalid theme color", "Use six hexadecimal digits per color.")
				break
			}
		}
		if m.IsComponentsV2.ValueBool() {
			d.AddError("Incompatible message theme", "Components V2 does not support shared_client_theme.")
		}
	}
	if m.ForwardMessageID.IsNull() != m.ForwardChannelID.IsNull() && !m.ForwardMessageID.IsUnknown() && !m.ForwardChannelID.IsUnknown() {
		d.AddError("Incomplete forward reference", "Set forward_message_id and forward_channel_id together.")
	}
	if known(m.ForwardMessageID) && (known(m.ReplyID) || m.legacyContent() || known(m.ComponentsJSON) || known(m.Files) || known(m.Poll) || known(m.SharedClientTheme) || m.TTS.ValueBool() || m.IsComponentsV2.ValueBool()) {
		d.AddError("Incompatible forward content", "Discord forwards a snapshot of the source message. Omit additional content and reply_to_message_id.")
	}
	if !known(m.Voice) {
		return
	}
	if m.legacyContent() || known(m.ComponentsJSON) || known(m.Files) || known(m.Poll) || known(m.SharedClientTheme) || known(m.ForwardMessageID) || known(m.ReplyID) || m.TTS.ValueBool() || m.IsComponentsV2.ValueBool() || m.SuppressEmbeds.ValueBool() {
		d.AddError("Incompatible voice message content", "A voice message can contain only the voice attachment.")
	}
	v := m.Voice.Attributes()
	file := messageFile{Filename: v["filename"].(types.String), DataURI: v["data_uri"].(types.String)}
	if err := checkMessageFile(file); err != nil {
		d.AddAttributeError(path.Root("voice"), "Invalid voice attachment", err.Error())
	}
	if known(file.DataURI) {
		media, raw, err := decodeMessageUpload(file.DataURI.ValueString())
		if err != nil || len(raw) == 0 || !strings.HasPrefix(media, "audio/") {
			d.AddAttributeError(path.Root("voice").AtName("data_uri"), "Invalid voice data", "Provide a non-empty base64 audio data URI.")
		}
	}
	if known(v["duration_secs"]) && v["duration_secs"].(types.Float64).ValueFloat64() <= 0 {
		d.AddAttributeError(path.Root("voice").AtName("duration_secs"), "Invalid voice duration", "Supply a positive number of seconds.")
	}
	if known(v["waveform"]) {
		samples, err := base64.StdEncoding.DecodeString(v["waveform"].(types.String).ValueString())
		if err != nil || len(samples) < 1 || len(samples) > 256 {
			d.AddAttributeError(path.Root("voice").AtName("waveform"), "Invalid voice waveform", "Provide a base64-encoded preview with 1 to 256 samples.")
		}
	}
}

func (m messageResourceModel) createPayload(ctx context.Context) (map[string]any, []client.FilePart, error) {
	if known(m.Voice) {
		v := m.Voice.Attributes()
		media, data, err := decodeMessageUpload(v["data_uri"].(types.String).ValueString())
		if err != nil {
			return nil, nil, err
		}
		flags := messageVoice
		if m.SuppressNotifications.ValueBool() {
			flags |= messageSuppressNotifications
		}
		part := client.FilePart{Field: "files[0]", Name: v["filename"].(types.String).ValueString(), MIME: media, Content: data}
		attachment := map[string]any{"id": 0, "filename": part.Name, "duration_secs": v["duration_secs"].(types.Float64).ValueFloat64(), "waveform": v["waveform"].(types.String).ValueString()}
		return map[string]any{"flags": flags, "attachments": []any{attachment}}, []client.FilePart{part}, nil
	}
	body, files, err := m.payload(ctx, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	if known(m.Poll) {
		body["poll"] = messagePollBody(m.Poll)
	}
	if known(m.ReplyID) {
		body["message_reference"] = map[string]any{"type": 0, "message_id": m.ReplyID.ValueString(), "fail_if_not_exists": true}
	}
	if known(m.ForwardMessageID) {
		body["message_reference"] = map[string]any{"type": 1, "message_id": m.ForwardMessageID.ValueString(), "channel_id": m.ForwardChannelID.ValueString()}
	}
	if known(m.TTS) {
		body["tts"] = m.TTS.ValueBool()
	}
	if known(m.SharedClientTheme) {
		theme, err := m.themeBody(ctx)
		if err != nil {
			return nil, nil, err
		}
		body["shared_client_theme"] = theme
	}
	return body, files, nil
}

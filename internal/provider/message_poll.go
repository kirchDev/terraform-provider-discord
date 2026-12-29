package provider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func messagePollSchema() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Optional:            true,
		MarkdownDescription: "[Poll to create with the message](https://docs.discord.com/developers/resources/poll#poll-create-request-object). Changing this input replaces the message and loses existing votes. Omit after import or to stop managing the creation settings. Discord returns an expiry instead of the original duration. Expiry never restarts the poll.",
		PlanModifiers:       []planmodifier.Object{objectplanmodifier.RequiresReplaceIfConfigured()},
		Attributes: map[string]schema.Attribute{
			"question": schema.StringAttribute{Required: true, MarkdownDescription: "Poll question, 1–300 characters."},
			"answers": schema.ListNestedAttribute{Required: true, MarkdownDescription: "One to ten answers, in display order.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"text":       schema.StringAttribute{Required: true, MarkdownDescription: "Answer text, 1–55 characters."},
				"emoji_id":   schema.StringAttribute{Optional: true, Validators: []validator.String{snowflakeValidator{}}, MarkdownDescription: "Custom emoji ID. Conflicts with emoji_name."},
				"emoji_name": schema.StringAttribute{Optional: true, MarkdownDescription: "Unicode emoji. Conflicts with emoji_id."},
			}}},
			"duration_hours":    schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64Between(1, 768)}, MarkdownDescription: "Voting time in hours, 1–768. Discord defaults to 24."},
			"allow_multiselect": schema.BoolAttribute{Optional: true, MarkdownDescription: "Allow multiple answers per user. Discord defaults to false."},
			"layout_type":       schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64OneOf(1)}, MarkdownDescription: "Discord currently supports layout 1 (the default)."},
		}}
}

func checkMessagePoll(d *diag.Diagnostics, poll types.Object) {
	if !known(poll) {
		return
	}
	root := path.Root("poll")
	attrs := poll.Attributes()
	checkStringLength(d, root.AtName("question"), attrs["question"].(types.String), 1, 300)
	answers := attrs["answers"].(types.List)
	if !known(answers) {
		return
	}
	if n := len(answers.Elements()); n < 1 || n > 10 {
		d.AddAttributeError(root.AtName("answers"), "Invalid poll answers", "Provide one to ten answers.")
	}
	for i, row := range answers.Elements() {
		p := root.AtName("answers").AtListIndex(i)
		if row.IsNull() {
			d.AddAttributeError(p, "Invalid poll answer", "Provide an answer with text.")
			continue
		}
		if row.IsUnknown() {
			continue
		}
		answer := row.(types.Object).Attributes()
		checkStringLength(d, p.AtName("text"), answer["text"].(types.String), 1, 55)
		if known(answer["emoji_name"]) && (known(answer["emoji_id"]) || answer["emoji_name"].(types.String).ValueString() == "") {
			d.AddAttributeError(p, "Invalid poll emoji", "Use a custom emoji ID or a non-empty Unicode emoji.")
		}
	}
}

func messagePollBody(poll types.Object) map[string]any {
	attrs := poll.Attributes()
	var answers []map[string]any
	for _, row := range attrs["answers"].(types.List).Elements() {
		answer := row.(types.Object).Attributes()
		media := map[string]any{"text": answer["text"].(types.String).ValueString()}
		for _, key := range []string{"id", "name"} {
			if v := answer["emoji_"+key].(types.String); known(v) {
				media["emoji"] = map[string]string{key: v.ValueString()}
			}
		}
		answers = append(answers, map[string]any{"poll_media": media})
	}
	body := map[string]any{"question": map[string]string{"text": attrs["question"].(types.String).ValueString()}, "answers": answers}
	if value := attrs["duration_hours"].(types.Int64); known(value) {
		body["duration"] = value.ValueInt64()
	}
	if value := attrs["allow_multiselect"].(types.Bool); known(value) {
		body["allow_multiselect"] = value.ValueBool()
	}
	if value := attrs["layout_type"].(types.Int64); known(value) {
		body["layout_type"] = value.ValueInt64()
	}
	return body
}

func (m *messageResourceModel) readPoll(ctx context.Context, data json.RawMessage) error {
	m.PollExpiry = types.StringNull()
	m.PollAnswerIDs = types.ListNull(types.Int64Type)
	m.PollFinalized = types.BoolNull()
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	var poll struct {
		Expiry  *string `json:"expiry"`
		Answers []struct {
			ID int64 `json:"answer_id"`
		} `json:"answers"`
		Results *struct {
			Finalized *bool `json:"is_finalized"`
		} `json:"results"`
	}
	if err := json.Unmarshal(data, &poll); err != nil {
		return fmt.Errorf("reading Discord poll: %w", err)
	}
	m.PollExpiry = types.StringPointerValue(poll.Expiry)
	// Discord explicitly does not guarantee consecutive answer IDs.
	ids := make([]int64, 0, len(poll.Answers))
	for _, answer := range poll.Answers {
		ids = append(ids, answer.ID)
	}
	values, d := types.ListValueFrom(ctx, types.Int64Type, ids)
	if d.HasError() {
		return fmt.Errorf("reading poll answers: %v", d.Errors())
	}
	m.PollAnswerIDs = values
	if poll.Results != nil {
		m.PollFinalized = types.BoolPointerValue(poll.Results.Finalized)
	}
	return nil
}

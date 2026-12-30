package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

func checkMessageMentions(d *diag.Diagnostics, mentions types.Object) {
	if !known(mentions) {
		return
	}
	fields := mentions.Attributes()
	parse := map[string]bool{}
	for _, v := range fields["parse"].(types.Set).Elements() {
		if !known(v) {
			continue
		}
		key := v.(types.String).ValueString()
		if !slices.Contains([]string{"users", "roles", "everyone"}, key) {
			d.AddAttributeError(path.Root("allowed_mentions").AtName("parse"), "Unknown mention category", "Use users, roles or everyone.")
		}
		parse[key] = true
	}
	for _, key := range []string{"roles", "users"} {
		ids := fields[key].(types.Set).Elements()
		p := path.Root("allowed_mentions").AtName(key)
		if len(ids) > 100 {
			d.AddAttributeError(p, "Too many allowed mentions", "Discord allows at most 100 IDs in each list.")
		}
		if len(ids) > 0 && parse[key] {
			d.AddAttributeError(p, "Conflicting allowed mentions", "Choose explicit "+key+" or parse all mentions of that category.")
		}
		for _, id := range ids {
			if known(id) && !validSnowflake(id.(types.String).ValueString()) {
				d.AddAttributeError(p, "Invalid allowed mention", "Use non-zero decimal Discord IDs.")
				break
			}
		}
	}
}

func checkMessageEmbeds(d *diag.Diagnostics, list types.List) {
	if len(list.Elements()) > 10 {
		d.AddAttributeError(path.Root("embeds"), "Too many embeds", "Discord allows at most 10 embeds.")
	}
	total := 0
	check := func(p path.Path, key string, fields map[string]attr.Value, limit int) {
		if !known(fields[key]) {
			return
		}
		n := utf8.RuneCountInString(strings.TrimSpace(fields[key].(types.String).ValueString()))
		total += n
		if n > limit {
			d.AddAttributeError(p.AtName(key), "Embed text too long", fmt.Sprintf("This field allows up to %d characters.", limit))
		}
	}
	for i, item := range list.Elements() {
		if !known(item) {
			continue
		}
		p := path.Root("embeds").AtListIndex(i)
		e := item.(types.Object).Attributes()
		check(p, "title", e, 256)
		check(p, "description", e, 4096)
		check(p, "footer_text", e, 2048)
		check(p, "author_name", e, 256)
		if e["footer_text"].IsNull() && known(e["footer_icon_url"]) {
			d.AddAttributeError(p.AtName("footer_icon_url"), "Missing footer text", "Set footer_text when specifying a footer icon.")
		}
		if e["author_name"].IsNull() && (known(e["author_icon_url"]) || known(e["author_url"])) {
			d.AddAttributeError(p.AtName("author_name"), "Missing author name", "Set author_name when specifying an author URL or icon.")
		}
		if color := e["color"].(types.Int64).ValueInt64(); color < 0 || color > 0xffffff {
			d.AddAttributeError(p.AtName("color"), "Invalid embed color", "Use a 24-bit RGB color.")
		}
		if known(e["timestamp"]) {
			if _, err := time.Parse(time.RFC3339Nano, e["timestamp"].(types.String).ValueString()); err != nil {
				d.AddAttributeError(p.AtName("timestamp"), "Invalid embed timestamp", "Use an RFC3339 timestamp with a time zone.")
			}
		}
		fields := e["fields"].(types.List).Elements()
		if len(fields) > 25 {
			d.AddAttributeError(p.AtName("fields"), "Too many embed fields", "An embed allows at most 25 fields.")
		}
		for j, field := range fields {
			if !known(field) {
				continue
			}
			at := p.AtName("fields").AtListIndex(j)
			attrs := field.(types.Object).Attributes()
			check(at, "name", attrs, 256)
			check(at, "value", attrs, 1024)
		}
	}
	if total > 6000 {
		d.AddAttributeError(path.Root("embeds"), "Combined embed length exceeded", "Discord allows up to 6000 characters across all rich embeds.")
	}
}

func (m messageFields) validate(ctx context.Context, d *diag.Diagnostics) {
	checkStringLength(d, path.Root("content"), m.Content, 0, 2000)
	checkMessageMentions(d, m.AllowedMentions)
	checkMessageEmbeds(d, m.Embeds)
	if len(m.StickerIDs.Elements()) > 3 {
		d.AddAttributeError(path.Root("sticker_ids"), "Too many stickers", "Use at most three stickers.")
	}
	for _, val := range m.StickerIDs.Elements() {
		if known(val) && !validSnowflake(val.(types.String).ValueString()) {
			d.AddAttributeError(path.Root("sticker_ids"), "Invalid sticker ID", "Use non-zero decimal sticker IDs.")
			break
		}
	}
	if m.legacyContent() && m.IsComponentsV2.ValueBool() {
		d.AddError("Incompatible Components V2 content", "Remove content, embeds and sticker_ids when enabling Components V2.")
	}
	if known(m.ComponentsJSON) {
		n, v2, err := inspectComponents(m.ComponentsJSON.ValueString())
		if err != nil {
			d.AddAttributeError(path.Root("components_json"), "Invalid message components", err.Error())
		} else if n == 0 && m.IsComponentsV2.ValueBool() {
			d.AddError("Empty Components V2 message", "Specify at least one message component.")
		} else if known(m.IsComponentsV2) && !m.IsComponentsV2.ValueBool() && (v2 || n > 5) {
			d.AddError("Components V2 required", "Set is_components_v2 to true for this layout.")
		}
	}
	if len(m.Files.Elements()) > 10 {
		d.AddAttributeError(path.Root("files"), "Too many attachments", "Use up to ten files per message.")
	}
	for i, v := range m.Files.Elements() {
		if !known(v) {
			continue
		}
		var file messageFile
		if diags := v.(types.Object).As(ctx, &file, basetypes.ObjectAsOptions{}); diags.HasError() {
			d.Append(diags...)
			continue
		}
		if err := checkMessageFile(file); err != nil {
			d.AddAttributeError(path.Root("files").AtListIndex(i), "Invalid attachment", err.Error())
			continue
		}
		if known(file.DataURI) {
			if _, _, err := decodeMessageUpload(file.DataURI.ValueString()); err != nil {
				d.AddAttributeError(path.Root("files").AtListIndex(i).AtName("data_uri"), "Invalid attachment", err.Error())
			}
		}
	}
}

func (m messageFields) legacyContent() bool {
	return m.Content.ValueString() != "" || len(m.Embeds.Elements()) > 0 || len(m.StickerIDs.Elements()) > 0
}

// Validation that depends on whether the object already exists belongs in
// planning. In particular, imported posts may manage thread settings only.
func (m messageFields) plan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse, otherContent bool) {
	if req.Plan.Raw.IsNull() {
		return
	}
	existing := !req.State.Raw.IsNull()
	priorV2 := types.BoolNull()
	if existing {
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("is_components_v2"), &priorV2)...)
		var before, after types.String
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("channel_id"), &before)...)
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("channel_id"), &after)...)
		if known(after) && !before.Equal(after) {
			existing = false
		}
	}
	v2 := m.IsComponentsV2.ValueBool() || existing && priorV2.ValueBool()
	if existing && priorV2.ValueBool() && (known(m.IsComponentsV2) && !m.IsComponentsV2.ValueBool() || m.legacyContent()) {
		resp.Diagnostics.AddError("Components V2 cannot be disabled", "Discord makes this setting permanent. Create a separate message to return to classic content.")
		return
	}
	count, needsV2 := 0, false
	if known(m.ComponentsJSON) {
		count, needsV2, _ = inspectComponents(m.ComponentsJSON.ValueString())
	}
	if !v2 && !m.IsComponentsV2.IsUnknown() && (needsV2 || count > 5) {
		resp.Diagnostics.AddAttributeError(path.Root("is_components_v2"), "Components V2 required", "Set is_components_v2 to true for this layout.")
	}
	if v2 && (!existing || !priorV2.ValueBool()) && m.ComponentsJSON.IsNull() {
		resp.Diagnostics.AddError("Missing Components V2 content", "Set components_json when enabling Components V2.")
	}
	if existing && !resp.Diagnostics.HasError() {
		keepUnchangedMessagePlan(ctx, req, resp)
	}
	if !existing {
		if !otherContent && !m.legacyContent() && count == 0 && len(m.Files.Elements()) == 0 && !m.Files.IsUnknown() && !m.Content.IsUnknown() && !m.Embeds.IsUnknown() && !m.ComponentsJSON.IsUnknown() && !m.StickerIDs.IsUnknown() {
			resp.Diagnostics.AddError("Empty Discord message", "Provide message content, embeds, components, stickers or files.")
		}
		for i, v := range m.Files.Elements() {
			if known(v) && known(v.(types.Object).Attributes()["id"]) {
				resp.Diagnostics.AddAttributeError(path.Root("files").AtListIndex(i), "Cannot retain an attachment on creation", "Use filename and data_uri to upload a new file.")
			}
		}
	}
}

// A nested embed with required children can make the framework mark every
// computed field unknown after the user stops managing embeds. Reuse the
// refreshed state only when every managed input is already identical.
func keepUnchangedMessagePlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var config, prior types.Object
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	before := prior.Attributes()
	schema := req.Config.Schema.GetAttributes()
	for name, value := range config.Attributes() {
		if value.IsNull() && schema[name].IsComputed() {
			continue
		}
		// In configuration, only null children are omitted. An unknown
		// expression must still be resolved before treating a plan as empty.
		if name == "embeds" && known(value) {
			value = embedRowsWithDefaults(ctx, value.(types.List), before[name].(types.List), "title", attr.Value.IsNull)
		}
		if !value.Equal(before[name]) {
			return
		}
	}
	resp.Plan.Raw = req.State.Raw
}

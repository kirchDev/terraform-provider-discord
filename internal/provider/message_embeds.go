package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type embedFieldWire struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline"`
}

type embedFooterWire struct {
	Text    string  `json:"text"`
	IconURL *string `json:"icon_url"`
}

type embedAuthorWire struct {
	Name    string  `json:"name"`
	URL     *string `json:"url"`
	IconURL *string `json:"icon_url"`
}

type embedImageWire struct {
	URL string `json:"url"`
}

type embedWire struct {
	Type        string           `json:"type"`
	Title       *string          `json:"title"`
	Description *string          `json:"description"`
	URL         *string          `json:"url"`
	Color       *int64           `json:"color"`
	Timestamp   *string          `json:"timestamp"`
	Footer      *embedFooterWire `json:"footer"`
	Author      *embedAuthorWire `json:"author"`
	Image       *embedImageWire  `json:"image"`
	Thumbnail   *embedImageWire  `json:"thumbnail"`
	Fields      []embedFieldWire `json:"fields"`
}

type embedFieldModel struct {
	Name   types.String `tfsdk:"name"`
	Value  types.String `tfsdk:"value"`
	Inline types.Bool   `tfsdk:"inline"`
}

var embedFieldAttrTypes = map[string]attr.Type{
	"name":   types.StringType,
	"value":  types.StringType,
	"inline": types.BoolType,
}

type embedModel struct {
	Title         types.String `tfsdk:"title"`
	Description   types.String `tfsdk:"description"`
	URL           types.String `tfsdk:"url"`
	Color         types.Int64  `tfsdk:"color"`
	Timestamp     types.String `tfsdk:"timestamp"`
	FooterText    types.String `tfsdk:"footer_text"`
	FooterIconURL types.String `tfsdk:"footer_icon_url"`
	AuthorName    types.String `tfsdk:"author_name"`
	AuthorURL     types.String `tfsdk:"author_url"`
	AuthorIconURL types.String `tfsdk:"author_icon_url"`
	ImageURL      types.String `tfsdk:"image_url"`
	ThumbnailURL  types.String `tfsdk:"thumbnail_url"`
	Fields        types.List   `tfsdk:"fields"`
}

var embedAttrTypes = map[string]attr.Type{
	"title":           types.StringType,
	"description":     types.StringType,
	"url":             types.StringType,
	"color":           types.Int64Type,
	"timestamp":       types.StringType,
	"footer_text":     types.StringType,
	"footer_icon_url": types.StringType,
	"author_name":     types.StringType,
	"author_url":      types.StringType,
	"author_icon_url": types.StringType,
	"image_url":       types.StringType,
	"thumbnail_url":   types.StringType,
	"fields":          types.ListType{ElemType: types.ObjectType{AttrTypes: embedFieldAttrTypes}},
}

func messageEmbedSchema() schema.ListNestedAttribute {
	return schema.ListNestedAttribute{
		MarkdownDescription: "Up to 10 rich embeds, with 6000 characters in total. Set an empty list to clear them.",
		Optional:            true,
		Computed:            true,
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"title":           schema.StringAttribute{MarkdownDescription: "Embed title.", Optional: true, Computed: true},
				"description":     schema.StringAttribute{MarkdownDescription: "Embed body (markdown).", Optional: true, Computed: true},
				"url":             schema.StringAttribute{MarkdownDescription: "URL the title links to.", Optional: true, Computed: true},
				"color":           schema.Int64Attribute{MarkdownDescription: "Side-bar color as a decimal integer.", Optional: true, Computed: true},
				"timestamp":       schema.StringAttribute{MarkdownDescription: "ISO 8601 timestamp shown in the footer (e.g. `2026-06-26T14:48:00+02:00`).", Optional: true, Computed: true},
				"footer_text":     schema.StringAttribute{MarkdownDescription: "Footer text.", Optional: true, Computed: true},
				"footer_icon_url": schema.StringAttribute{MarkdownDescription: "Footer icon URL.", Optional: true, Computed: true},
				"author_name":     schema.StringAttribute{MarkdownDescription: "Author name shown above the title.", Optional: true, Computed: true},
				"author_url":      schema.StringAttribute{MarkdownDescription: "URL the author name links to.", Optional: true, Computed: true},
				"author_icon_url": schema.StringAttribute{MarkdownDescription: "Author icon URL.", Optional: true, Computed: true},
				"image_url":       schema.StringAttribute{MarkdownDescription: "Large image URL.", Optional: true, Computed: true},
				"thumbnail_url":   schema.StringAttribute{MarkdownDescription: "Thumbnail image URL.", Optional: true, Computed: true},
				"fields": schema.ListNestedAttribute{
					MarkdownDescription: "Embed fields (name/value pairs, max 25).",
					Optional:            true,
					Computed:            true,
					NestedObject: schema.NestedAttributeObject{
						Attributes: map[string]schema.Attribute{
							"name":   schema.StringAttribute{MarkdownDescription: "Field name.", Required: true},
							"value":  schema.StringAttribute{MarkdownDescription: "Field value.", Required: true},
							"inline": schema.BoolAttribute{MarkdownDescription: "Whether the field renders inline.", Optional: true, Computed: true},
						},
					},
				},
			},
		},
	}
}

// A planned list is authoritative, including its length and order. Omitted
// Optional+Computed children can still be unknown on an unrelated edit.
// Match moved rows first, then use list positions for in-place edits.
func embedRowsWithDefaults(ctx context.Context, plan, current types.List, key string, omitted func(attr.Value) bool) types.List {
	if !known(plan) || !known(current) || plan.Equal(current) {
		return plan
	}
	rows, old := plan.Elements(), current.Elements()
	matched := make([]attr.Value, len(rows))
	for i, row := range rows {
		name := row.(types.Object).Attributes()[key]
		if !known(name) {
			continue
		}
		for j, prev := range old {
			if prev != nil && name.Equal(prev.(types.Object).Attributes()[key]) {
				matched[i], old[j] = prev, nil
				break
			}
		}
	}
	for i, row := range rows {
		prev := matched[i]
		if prev == nil && i < len(old) {
			prev = old[i]
		}
		if !known(prev) || !known(row) {
			continue
		}
		values := row.(types.Object).Attributes()
		before := prev.(types.Object).Attributes()
		for k, v := range values {
			if omitted(v) {
				values[k] = before[k]
			} else if k == "fields" {
				values[k] = embedRowsWithDefaults(ctx, v.(types.List), before[k].(types.List), "name", omitted)
			}
		}
		rows[i] = types.ObjectValueMust(row.(types.Object).AttributeTypes(ctx), values)
	}
	return types.ListValueMust(plan.ElementType(ctx), rows)
}

func (m messageFields) richContent(ctx context.Context) (map[string]any, error) {
	body := map[string]any{}
	if v := m.Content; !v.IsNull() && !v.IsUnknown() {
		body["content"] = v.ValueString()
	}
	if !m.Embeds.IsNull() && !m.Embeds.IsUnknown() {
		var embeds []embedModel
		if d := m.Embeds.ElementsAs(ctx, &embeds, false); d.HasError() {
			return nil, fmt.Errorf("reading embeds")
		}
		wire := make([]map[string]any, 0, len(embeds))
		for _, e := range embeds {
			em := map[string]any{}
			putStr(em, "title", e.Title)
			putStr(em, "description", e.Description)
			putStr(em, "url", e.URL)
			putStr(em, "timestamp", e.Timestamp)
			if v := e.Color; !v.IsNull() && !v.IsUnknown() {
				em["color"] = v.ValueInt64()
			}
			if footer := strPtrOrNil(e.FooterText); footer != nil {
				em["footer"] = map[string]any{"text": *footer, "icon_url": strPtrOrNil(e.FooterIconURL)}
			}
			if name := strPtrOrNil(e.AuthorName); name != nil {
				em["author"] = map[string]any{"name": *name, "url": strPtrOrNil(e.AuthorURL), "icon_url": strPtrOrNil(e.AuthorIconURL)}
			}
			if img := strPtrOrNil(e.ImageURL); img != nil {
				em["image"] = map[string]any{"url": *img}
			}
			if thumb := strPtrOrNil(e.ThumbnailURL); thumb != nil {
				em["thumbnail"] = map[string]any{"url": *thumb}
			}
			if !e.Fields.IsNull() && !e.Fields.IsUnknown() {
				var fields []embedFieldModel
				if d := e.Fields.ElementsAs(ctx, &fields, false); d.HasError() {
					return nil, fmt.Errorf("reading embed fields")
				}
				fout := make([]map[string]any, 0, len(fields))
				for _, f := range fields {
					inline := false
					if v := f.Inline; !v.IsNull() && !v.IsUnknown() {
						inline = v.ValueBool()
					}
					fout = append(fout, map[string]any{"name": f.Name.ValueString(), "value": f.Value.ValueString(), "inline": inline})
				}
				if len(fout) > 0 {
					em["fields"] = fout
				}
			}
			wire = append(wire, em)
		}
		body["embeds"] = wire
	}
	return body, nil
}

// putStr adds a tfsdk string to a body map when it is set (non-null, non-unknown).
func putStr(body map[string]any, key string, v types.String) {
	if !v.IsNull() && !v.IsUnknown() {
		body[key] = v.ValueString()
	}
}

// readInto refreshes content + embeds. Timestamps are reconciled with the prior
// value (Discord reformats them) so an unchanged embed doesn't show drift.
func (m *messageFields) readEmbeds(ctx context.Context, a messageWire) error {
	// Discord strips surrounding whitespace, such as the final newline of a
	// heredoc. Keep the configured spelling while it still describes the message.
	if !known(m.Content) || strings.TrimSpace(m.Content.ValueString()) != a.Content {
		m.Content = nullIfEmpty(&a.Content)
	}
	// The SUPPRESS_EMBEDS flag keeps Discord from serializing embeds. Rebuild
	// known authored values from the request shape until they are observable
	// again, resolving any computed defaults in a fresh plan.
	if len(a.Embeds) == 0 && a.Flags&messageSuppressEmbeds != 0 && known(m.Embeds) {
		content, err := m.richContent(ctx)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(content["embeds"])
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &a.Embeds); err != nil {
			return err
		}
	}
	// Prior embeds (by index) so timestamps can be kept across the API's reformat.
	var prior []embedModel
	if !m.Embeds.IsNull() && !m.Embeds.IsUnknown() {
		_ = m.Embeds.ElementsAs(ctx, &prior, false)
	}

	embedType := types.ObjectType{AttrTypes: embedAttrTypes}
	models := make([]embedModel, 0, len(a.Embeds))
	for _, ew := range a.Embeds {
		// Discord also generates automatic link previews. They are never editable embeds.
		if ew.Type != "" && ew.Type != "rich" {
			continue
		}
		i := len(models)
		em := embedModel{
			Title:       nullIfEmpty(ew.Title),
			Description: nullIfEmpty(ew.Description),
			URL:         nullIfEmpty(ew.URL),
			Color:       types.Int64Null(),
		}
		if ew.Color != nil {
			em.Color = types.Int64Value(*ew.Color)
		}
		var priorTS types.String
		if i < len(prior) {
			priorTS = prior[i].Timestamp
		}
		em.Timestamp = keepTimestamp(priorTS, derefStr(ew.Timestamp))
		if ew.Footer != nil {
			em.FooterText = nullIfEmpty(&ew.Footer.Text)
			em.FooterIconURL = nullIfEmpty(ew.Footer.IconURL)
			if known(em.FooterIconURL) {
				em.FooterIconURL = types.StringValue(attachmentURL(em.FooterIconURL.ValueString(), a.Attachments))
			}
		} else {
			em.FooterText, em.FooterIconURL = types.StringNull(), types.StringNull()
		}
		if ew.Author != nil {
			em.AuthorName = nullIfEmpty(&ew.Author.Name)
			em.AuthorURL = nullIfEmpty(ew.Author.URL)
			em.AuthorIconURL = nullIfEmpty(ew.Author.IconURL)
			if known(em.AuthorIconURL) {
				em.AuthorIconURL = types.StringValue(attachmentURL(em.AuthorIconURL.ValueString(), a.Attachments))
			}
		} else {
			em.AuthorName, em.AuthorURL, em.AuthorIconURL = types.StringNull(), types.StringNull(), types.StringNull()
		}
		em.ImageURL = types.StringNull()
		if ew.Image != nil {
			url := attachmentURL(ew.Image.URL, a.Attachments)
			em.ImageURL = nullIfEmpty(&url)
		}
		em.ThumbnailURL = types.StringNull()
		if ew.Thumbnail != nil {
			url := attachmentURL(ew.Thumbnail.URL, a.Attachments)
			em.ThumbnailURL = nullIfEmpty(&url)
		}
		fields, err := embedFieldsToState(ctx, ew.Fields)
		if err != nil {
			return err
		}
		em.Fields = fields
		models = append(models, em)
	}
	list, d := types.ListValueFrom(ctx, embedType, models)
	if d.HasError() {
		return fmt.Errorf("building embeds state: %v", d.Errors())
	}
	m.Embeds = list
	return nil
}

func embedFieldsToState(ctx context.Context, wire []embedFieldWire) (types.List, error) {
	fieldType := types.ObjectType{AttrTypes: embedFieldAttrTypes}
	models := make([]embedFieldModel, 0, len(wire))
	for _, f := range wire {
		models = append(models, embedFieldModel{
			Name:   types.StringValue(f.Name),
			Value:  types.StringValue(f.Value),
			Inline: types.BoolValue(f.Inline),
		})
	}
	list, d := types.ListValueFrom(ctx, fieldType, models)
	if d.HasError() {
		return types.ListNull(fieldType), fmt.Errorf("building embed fields state")
	}
	return list, nil
}

// derefStr returns the pointed-to string, or "" for a nil pointer.
func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

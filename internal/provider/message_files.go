package provider

import (
	"context"
	"fmt"
	"mime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type messageFile struct {
	ID          types.String `tfsdk:"id"`
	Filename    types.String `tfsdk:"filename"`
	DataURI     types.String `tfsdk:"data_uri"`
	Title       types.String `tfsdk:"title"`
	Description types.String `tfsdk:"description"`
	IsSpoiler   types.Bool   `tfsdk:"is_spoiler"`
}

type messageAttachment struct {
	ID          string   `json:"id"`
	Filename    string   `json:"filename"`
	Title       *string  `json:"title"`
	Description *string  `json:"description"`
	ContentType *string  `json:"content_type"`
	Size        int64    `json:"size"`
	Flags       int64    `json:"flags"`
	Height      *int64   `json:"height"`
	Width       *int64   `json:"width"`
	Duration    *float64 `json:"duration_secs"`
	Ephemeral   *bool    `json:"ephemeral"`
	URL         string   `json:"url"`
	ProxyURL    string   `json:"proxy_url"`
}

func messageFilesSchema() schema.ListNestedAttribute {
	return schema.ListNestedAttribute{Optional: true, MarkdownDescription: "Complete list of up to ten [attachments](https://docs.discord.com/developers/reference#uploading-files). Omit to keep existing files. An empty list removes all of them. Use `id` to keep a pre-existing attachment, or `filename` and `data_uri` for a new file. Total request size is limited to 25 MiB. File contents remain in state.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Optional: true, MarkdownDescription: "Attachment ID to retain on edit. Only use IDs already present on this message."},
			"filename":    schema.StringAttribute{Optional: true, MarkdownDescription: "Filename for an upload, without directory components. Use `attachment://filename` in an embed or component."},
			"data_uri":    schema.StringAttribute{Optional: true, Sensitive: true, MarkdownDescription: "File as a base64 data URI, for example from `discord_local_file`."},
			"title":       schema.StringAttribute{Optional: true, MarkdownDescription: "Title for a new attachment."},
			"description": schema.StringAttribute{Optional: true, MarkdownDescription: "Alt text, up to 1024 characters. Set an empty string to remove it."},
			"is_spoiler":  schema.BoolAttribute{Optional: true, MarkdownDescription: "Blur the attachment until the viewer clicks it."},
		}}}
}

func messageAttachmentsSchema() schema.ListNestedAttribute {
	str := func(description string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: description}
	}
	number := func(description string) schema.Int64Attribute {
		return schema.Int64Attribute{Computed: true, MarkdownDescription: description}
	}
	return schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Remote attachment metadata. Signed download URLs are omitted.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"id": str("Attachment ID."), "filename": str("Stored filename."), "title": str("Title."), "description": str("Alt text."),
			"content_type": str("Media type."), "size": number("Byte length."), "flags": number("Attachment flags, including Discord's content classifications."),
			"width": number("Image width."), "height": number("Image height."),
			"duration_secs": schema.Float64Attribute{Computed: true, MarkdownDescription: "Audio or video duration in seconds."},
			"ephemeral":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this attachment is temporary."},
			"is_spoiler":    schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this attachment is marked as a spoiler."},
		}}}
}

func attachmentValues(a messageAttachment) lookupFields {
	return lookupFields{"id": types.StringValue(a.ID), "filename": types.StringValue(a.Filename), "title": types.StringPointerValue(a.Title), "description": types.StringPointerValue(a.Description),
		"content_type": types.StringPointerValue(a.ContentType), "size": types.Int64Value(a.Size), "flags": types.Int64Value(a.Flags),
		"width": types.Int64PointerValue(a.Width), "height": types.Int64PointerValue(a.Height), "duration_secs": types.Float64PointerValue(a.Duration),
		"ephemeral": types.BoolPointerValue(a.Ephemeral), "is_spoiler": types.BoolValue(a.Flags&(1<<3) != 0)}
}

func (m *messageFields) readAttachments(ctx context.Context, items []messageAttachment) error {
	typ := messageAttachmentsSchema().GetType().(types.ListType).ElemType.(types.ObjectType)
	rows := make([]attr.Value, 0, len(items))
	for _, a := range items {
		v, d := types.ObjectValue(typ.AttrTypes, attachmentValues(a))
		if d.HasError() {
			return fmt.Errorf("reading attachments: %v", d.Errors())
		}
		rows = append(rows, v)
	}
	// Compare stable IDs and editable metadata. A later content scan can add
	// classification bits to flags without any change to the user's files.
	if known(m.Files) && known(m.Attachments) && filesDrifted(m.Attachments.Elements(), rows) {
		m.Files = types.ListNull(m.Files.ElementType(ctx))
	}
	m.Attachments = types.ListValueMust(typ, rows)
	return nil
}

func filesDrifted(old, now []attr.Value) bool {
	if len(old) != len(now) {
		return true
	}
	for i, item := range old {
		prev, next := item.(types.Object).Attributes(), now[i].(types.Object).Attributes()
		for _, key := range []string{"id", "filename", "title", "description", "is_spoiler"} {
			if !prev[key].Equal(next[key]) {
				return true
			}
		}
	}
	return false
}

func checkMessageFile(f messageFile) error {
	if known(f.ID) {
		if !validSnowflake(f.ID.ValueString()) || known(f.Filename) || known(f.DataURI) || known(f.Title) {
			return fmt.Errorf("retain an existing attachment by ID or supply a new upload, without combining them")
		}
	} else if f.ID.IsNull() && (f.Filename.IsNull() || f.DataURI.IsNull()) {
		return fmt.Errorf("an upload needs both filename and data_uri")
	}
	if name := f.Filename.ValueString(); known(f.Filename) && (name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 || utf8.RuneCountInString(name) > 1024) {
		return fmt.Errorf("use a plain filename of 1–1024 characters without a path or control characters")
	}
	if utf8.RuneCountInString(f.Description.ValueString()) > 1024 || utf8.RuneCountInString(f.Title.ValueString()) > 1024 {
		return fmt.Errorf("attachment title and description are each limited to 1024 characters")
	}
	return nil
}

func decodeMessageUpload(value string) (string, []byte, error) {
	media, data, err := decodeDataURI(value)
	if err != nil || strings.ContainsAny(media, "\r\n\x00") {
		return "", nil, fmt.Errorf("expected a base64 data URI with a valid media type")
	}
	if _, _, err := mime.ParseMediaType(media); err != nil || !strings.Contains(media, "/") {
		return "", nil, fmt.Errorf("invalid attachment media type")
	}
	return media, data, nil
}

func messageUploads(ctx context.Context, items types.List, prior *messageFields, live *messageWire) ([]client.FilePart, []map[string]any, error) {
	var files, previous []messageFile
	if d := items.ElementsAs(ctx, &files, false); d.HasError() {
		return nil, nil, fmt.Errorf("reading files: %v", d.Errors())
	}
	if len(files) > 10 {
		return nil, nil, fmt.Errorf("a message can contain up to 10 files")
	}
	if prior != nil && known(prior.Files) {
		if d := prior.Files.ElementsAs(ctx, &previous, false); d.HasError() {
			return nil, nil, fmt.Errorf("reading existing files: %v", d.Errors())
		}
	}
	// Preserve IDs for unchanged uploads. For an edit, Discord treats the
	// attachments array as the complete desired list of old and new files.
	existing := map[string]bool{}
	if live != nil {
		for _, a := range live.Attachments {
			existing[a.ID] = true
		}
	}
	metadata := make([]map[string]any, 0, len(files))
	parts := make([]client.FilePart, 0, len(files))
	size := 0
	for i, f := range files {
		if err := checkMessageFile(f); err != nil {
			return nil, nil, fmt.Errorf("files[%d]: %w", i, err)
		}
		id := f.ID.ValueString()
		if id == "" && i < len(previous) && i < len(prior.Attachments.Elements()) && f.DataURI.Equal(previous[i].DataURI) && f.Filename.Equal(previous[i].Filename) && f.Title.Equal(previous[i].Title) {
			id = prior.Attachments.Elements()[i].(types.Object).Attributes()["id"].(types.String).ValueString()
		}
		item := map[string]any{}
		if id != "" {
			if !existing[id] {
				return nil, nil, fmt.Errorf("attachment %s is missing from this message or was listed twice", id)
			}
			delete(existing, id)
			item["id"] = id
		} else {
			media, data, err := decodeMessageUpload(f.DataURI.ValueString())
			if err != nil {
				return nil, nil, fmt.Errorf("files[%d]: %w", i, err)
			}
			size += len(data)
			if size > 25<<20 {
				return nil, nil, fmt.Errorf("message exceeds the 25 MiB request limit")
			}
			item["id"] = len(parts)
			item["filename"] = f.Filename.ValueString()
			putStr(item, "title", f.Title)
			parts = append(parts, client.FilePart{Field: fmt.Sprintf("files[%d]", len(parts)), Name: f.Filename.ValueString(), MIME: media, Content: data})
		}
		if known(f.Description) {
			item["description"] = nullableText(f.Description)
		}
		if known(f.IsSpoiler) {
			item["is_spoiler"] = f.IsSpoiler.ValueBool()
		}
		metadata = append(metadata, item)
	}
	return parts, metadata, nil
}

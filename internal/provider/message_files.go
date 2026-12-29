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
	if known(m.Files) && known(m.Attachments) {
		old := m.Attachments.Elements()
		ids := make([]string, len(old))
		for i, row := range old {
			ids[i] = row.(types.Object).Attributes()["id"].(types.String).ValueString()
		}
		if err := m.bindFiles(ctx, ids, items); err != nil {
			return err
		}
	}
	m.Attachments = types.ListValueMust(typ, rows)
	return nil
}

// Keep local upload bytes with their confirmed ID across refreshes. An
// additional remote file is retained by ID, never by borrowing another
// file's data. An omitted files attribute remains unmanaged.
func (m *messageFields) bindFiles(ctx context.Context, ids []string, items []messageAttachment) error {
	var inputs []messageFile
	if d := m.Files.ElementsAs(ctx, &inputs, false); d.HasError() {
		return fmt.Errorf("reading upload identities: %v", d.Errors())
	}
	byID := make(map[string]messageFile, len(inputs))
	for i, f := range inputs {
		id := f.ID.ValueString()
		if id == "" && len(inputs) == len(ids) {
			id = ids[i]
		}
		if id == "" {
			continue
		}
		if _, ambiguous := byID[id]; ambiguous {
			f = messageFile{ID: types.StringValue(id)}
		}
		byID[id] = f
	}
	seen := map[string]bool{}
	files := make([]messageFile, 0, len(items))
	for _, a := range items {
		if !validSnowflake(a.ID) || seen[a.ID] {
			m.Files = types.ListNull(m.Files.ElementType(ctx))
			return nil
		}
		seen[a.ID] = true
		f, linked := byID[a.ID]
		if !linked || known(f.Filename) && f.Filename.ValueString() != a.Filename || known(f.Title) && f.Title.ValueString() != derefStr(a.Title) {
			f = messageFile{ID: types.StringValue(a.ID)}
		}
		if known(f.Description) && f.Description.ValueString() != derefStr(a.Description) {
			f.Description = types.StringPointerValue(a.Description)
		}
		if known(f.IsSpoiler) {
			f.IsSpoiler = types.BoolValue(a.Flags&(1<<3) != 0)
		}
		files = append(files, f)
	}
	list, d := types.ListValueFrom(ctx, m.Files.ElementType(ctx), files)
	if d.HasError() {
		return fmt.Errorf("binding uploads to attachments: %v", d.Errors())
	}
	m.Files = list
	return nil
}

// An unexpected response can still identify a completed upload. Use only
// new IDs confirmed by both the PATCH response and readback. Never infer
// ownership of an old file from its name.
func (e messageEdit) partialFileIDs(sent []map[string]any, reply messageWire) []string {
	ids := make([]string, len(sent))
	old := map[string]bool{}
	for _, a := range e.live.Attachments {
		old[a.ID] = true
	}
	for i, item := range sent {
		if id, retained := item["id"].(string); retained {
			ids[i] = id
			continue
		}
		part := e.files[item["id"].(int)]
		for _, a := range reply.Attachments {
			if old[a.ID] || a.Filename != part.Name || a.Size != int64(len(part.Content)) {
				continue
			}
			if ids[i] != "" {
				ids[i] = ""
				break
			}
			ids[i] = a.ID
		}
	}
	return ids
}

// Ignore classification flags, dimensions and other computed scan results.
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

// Reserve explicit IDs first. Match whole uploads before allowing changes to
// their editable metadata, so a reordered duplicate keeps its own ID.
func retainedFileIDs(files, previous []messageFile, attachments []attr.Value) ([]string, error) {
	ids := make([]string, len(files))
	used := map[string]bool{}
	for i, f := range files {
		if err := checkMessageFile(f); err != nil {
			return nil, fmt.Errorf("files[%d]: %w", i, err)
		}
		if known(f.ID) {
			ids[i] = f.ID.ValueString()
			used[ids[i]] = true
		}
	}
	for _, exact := range []bool{true, false} {
		for i, f := range files {
			if ids[i] != "" {
				continue
			}
			for j, old := range previous {
				if !f.DataURI.Equal(old.DataURI) || !f.Filename.Equal(old.Filename) || !f.Title.Equal(old.Title) {
					continue
				}
				if exact && (!f.Description.Equal(old.Description) || !f.IsSpoiler.Equal(old.IsSpoiler)) {
					continue
				}
				if len(previous) != len(attachments) {
					return nil, fmt.Errorf("cannot match previous uploads to attachment IDs. Refresh and review a new plan")
				}
				id := attachments[j].(types.Object).Attributes()["id"].(types.String).ValueString()
				if !used[id] {
					ids[i], used[id] = id, true
					break
				}
			}
		}
	}
	return ids, nil
}

func messageUploads(ctx context.Context, items types.List, prior *messageFields, live *messageWire) ([]client.FilePart, []map[string]any, error) {
	var files, previous []messageFile
	if d := items.ElementsAs(ctx, &files, false); d.HasError() {
		return nil, nil, fmt.Errorf("reading files: %v", d.Errors())
	}
	if len(files) > 10 {
		return nil, nil, fmt.Errorf("a message can contain up to 10 files")
	}
	var attachments []attr.Value
	if prior != nil && known(prior.Files) {
		attachments = prior.Attachments.Elements()
		if d := prior.Files.ElementsAs(ctx, &previous, false); d.HasError() {
			return nil, nil, fmt.Errorf("reading existing files: %v", d.Errors())
		}
	}
	ids, err := retainedFileIDs(files, previous, attachments)
	if err != nil {
		return nil, nil, err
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
		item := map[string]any{}
		if id := ids[i]; id != "" {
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

// The file inputs are local. Only bind them to a returned attachment list
// after checking every retained ID and each newly assigned upload ID.
func (e messageEdit) editedFilesMatch(after []messageAttachment, want []map[string]any, reply messageWire) bool {
	if len(after) != len(want) {
		return false
	}
	before := e.live.Attachments
	old := make(map[string]messageAttachment, len(before))
	for _, a := range before {
		old[a.ID] = a
	}
	seen := map[string]bool{}
	for i, a := range after {
		if !validSnowflake(a.ID) || seen[a.ID] {
			return false
		}
		seen[a.ID] = true
		item := want[i]
		prev, existed := old[a.ID]
		if id, retained := item["id"].(string); retained {
			if !existed || id != a.ID || a.Filename != prev.Filename || derefStr(a.Title) != derefStr(prev.Title) {
				return false
			}
		} else {
			part := e.files[item["id"].(int)]
			if existed || a.Filename != part.Name || a.Size != 0 && a.Size != int64(len(part.Content)) {
				return false
			}
			// A same-name attachment may have replaced our upload between
			// the edit and the confirming GET.
			if reply.ID != "" && (len(reply.Attachments) != len(want) || reply.Attachments[i].ID != a.ID) {
				return false
			}
		}
		if title, ok := item["title"]; ok && title != derefStr(a.Title) {
			return false
		}
		if desc, ok := item["description"]; ok {
			if desc != derefStr(a.Description) && (desc != nil || derefStr(a.Description) != "") {
				return false
			}
		} else if existed && derefStr(a.Description) != derefStr(prev.Description) {
			return false
		}
		if spoiler, ok := item["is_spoiler"]; ok {
			if spoiler != (a.Flags&(1<<3) != 0) {
				return false
			}
		} else if existed && (a.Flags^prev.Flags)&(1<<3) != 0 {
			return false
		}
	}
	return true
}

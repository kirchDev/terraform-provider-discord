package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// decodeDataURI parses a "data:<mime>;base64,<payload>" URI into its mime type and
// decoded bytes — used to turn a `*_data_uri` input into the raw bytes a multipart
// upload (e.g. a sticker file) needs.
func decodeDataURI(s string) (mime string, data []byte, err error) {
	rest, ok := strings.CutPrefix(s, "data:")
	if !ok {
		return "", nil, fmt.Errorf("not a data URI (must start with %q)", "data:")
	}
	meta, payload, ok := strings.Cut(rest, ",")
	if !ok {
		return "", nil, fmt.Errorf("malformed data URI: missing comma")
	}
	if mime, ok = strings.CutSuffix(meta, ";base64"); !ok || mime == "" || strings.ContainsAny(mime, "\r\n\x00") {
		return "", nil, fmt.Errorf("data URI must be base64-encoded")
	}
	data, err = base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", nil, fmt.Errorf("decoding data URI payload: %w", err)
	}
	return mime, data, nil
}

// extForMime maps a binary mime type to a filename extension, for multipart file
// parts where Discord infers the asset format from the name.
func extForMime(mime string) string {
	switch mime {
	case "image/png":
		return "png"
	case "image/webp":
		return "webp"
	case "image/avif":
		return "avif"
	case "image/jpeg":
		return "jpg"
	case "image/apng":
		return "apng"
	case "image/gif":
		return "gif"
	case "application/json", "application/json+lottie", "application/lottie+json":
		return "json"
	default:
		return "bin"
	}
}

// keepTimestamp reconciles an RFC3339 timestamp read back from the API with the
// one already in state/config. Discord re-formats timestamps (e.g. sends back
// `...+00:00` for a `...000Z` input), which would otherwise look like drift. If
// the current value denotes the same instant as the API value, the current
// (config) value is kept; otherwise the API value wins (real drift / import).
func keepTimestamp(current types.String, apiVal string) types.String {
	if apiVal == "" {
		return types.StringNull()
	}
	if !current.IsNull() && !current.IsUnknown() {
		a, err1 := time.Parse(time.RFC3339, current.ValueString())
		b, err2 := time.Parse(time.RFC3339, apiVal)
		if err1 == nil && err2 == nil && a.Equal(b) {
			return current
		}
	}
	return types.StringValue(apiVal)
}

// strPtrOrNil returns a *string for a tfsdk string, or nil when the value is null
// or unknown — handy for JSON bodies where an absent field must serialise as null.
func strPtrOrNil(s types.String) *string {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	v := s.ValueString()
	return &v
}

// strSet returns the string elements of a tfsdk set and whether it was set
// (non-null, non-unknown) — so a body field is sent only when the user gave it.
func strSet(ctx context.Context, set types.Set) ([]string, bool, error) {
	if set.IsNull() || set.IsUnknown() {
		return nil, false, nil
	}
	var out []string
	if d := set.ElementsAs(ctx, &out, false); d.HasError() {
		return nil, false, fmt.Errorf("reading string set")
	}
	return out, true, nil
}

// setOfStrings builds a tfsdk string set from a slice (nil → null). The bool
// reports whether conversion failed.
func setOfStrings(ctx context.Context, in []string) (types.Set, bool) {
	set, d := types.SetValueFrom(ctx, types.StringType, in)
	return set, d.HasError()
}

// errNotInCollection signals that a list-scan read did not find the requested id.
// Read methods treat it like a 404 and drop the resource from state.
var errNotInCollection = errors.New("resource not found in collection")

// notFound reports whether err means the resource is gone upstream — either a
// real API 404 or a missing element in a list-scan read.
func notFound(err error) bool {
	return client.NotFound(err) || errors.Is(err, errNotInCollection)
}

// findInList GETs the collection at path and returns the first element whose
// idOf(...) equals id, or errNotInCollection. Used where Discord has no clean
// single-item read (e.g. a tag on a forum channel).
func findInList[T any](ctx context.Context, c *client.Client, path, id string, idOf func(*T) string) (*T, error) {
	raws, err := c.List(ctx, path)
	if err != nil {
		return nil, err
	}
	for _, raw := range raws {
		var item T
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		if idOf(&item) == id {
			return &item, nil
		}
	}
	return nil, errNotInCollection
}

// known reports whether an attribute has a concrete value, including false and zero.
func known(v attr.Value) bool { return v != nil && !v.IsNull() && !v.IsUnknown() }

// nullableText turns an explicit empty string into Discord's JSON null. Callers
// omit unconfigured values so adoption does not clear unrelated remote settings.
func nullableText(v types.String) any {
	if v.ValueString() == "" {
		return nil
	}
	return v.ValueString()
}

// keepClearedText keeps an explicit reset stable across refresh and leaves a
// previously unmanaged null alone.
func keepClearedText(prior types.String, value *string) types.String {
	if value == nil && known(prior) && prior.ValueString() == "" {
		return prior
	}
	return types.StringPointerValue(value)
}

// stringSetValue uses an empty set for an empty collection in a read-only
// result. Attributes that distinguish null from [] use setOfStrings instead.
func stringSetValue(values []string) types.Set {
	items := make([]attr.Value, 0, len(values))
	for _, v := range values {
		items = append(items, types.StringValue(v))
	}
	return types.SetValueMust(types.StringType, items)
}

// Unlike other image data fields, custom emojis explicitly support WebP
// and AVIF uploads in addition to the generic Discord image formats.
var emojiMediaTypes = []string{"image/jpeg", "image/jpg", "image/gif", "image/png", "image/webp", "image/avif"}

func validSnowflakes(ids ...string) bool {
	for _, id := range ids {
		if !validSnowflake(id) {
			return false
		}
	}
	return true
}

// Images are opaque to the provider. Validate the data URI before attempting
// an upload, without echoing the configured bytes in diagnostics.
func checkProfileImage(diags *diag.Diagnostics, name string, value types.String) {
	if !known(value) {
		return
	}
	emoji := name == "image_data_uri"
	if !emoji && value.ValueString() == "" {
		return
	}
	mime, raw, err := decodeDataURI(value.ValueString())
	if err != nil || !strings.HasPrefix(mime, "image/") || emoji && !slices.Contains(emojiMediaTypes, mime) || len(raw) == 0 {
		diags.AddAttributeError(path.Root(name), "Invalid application image", "Provide a non-empty base64 image data URI.")
	} else if emoji && len(raw) > 256*1024 {
		diags.AddAttributeError(path.Root(name), "Application emoji image too large", "Discord accepts at most 256 KiB after decoding the image.")
	}
}

func checkStringLength(diags *diag.Diagnostics, p path.Path, v types.String, minLength, maxLength int) {
	if !known(v) {
		return
	}
	if n := utf8.RuneCountInString(v.ValueString()); n < minLength || n > maxLength {
		diags.AddAttributeError(p, "Invalid string length", fmt.Sprintf("Expected between %d and %d characters, got %d.", minLength, maxLength, n))
	}
}

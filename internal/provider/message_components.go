package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func decodeMessageComponents(raw []byte) ([]any, error) {
	var result []any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !json.Valid(raw) || d.Decode(&result) != nil || result == nil {
		return nil, fmt.Errorf("expected a JSON array of message components")
	}
	return result, nil
}

func componentNumber(v any) int64 {
	n, _ := v.(json.Number)
	value, err := n.Int64()
	if err != nil {
		return -1
	}
	return value
}

type componentCheck struct {
	count       int
	needsV2     bool
	identifiers map[string]bool
	customIDs   map[string]bool
}

// The API assigns IDs to components. Group wrappers inside overflow menus and
// collapsibles are not components and do not count towards the total.
func inspectComponents(raw string) (int, bool, error) {
	rows, err := decodeMessageComponents([]byte(raw))
	if err != nil {
		return 0, false, err
	}
	c := componentCheck{identifiers: map[string]bool{}, customIDs: map[string]bool{}}
	for _, row := range rows {
		if err := c.visit(row, 0, false); err != nil {
			return 0, false, err
		}
	}
	return len(rows), c.needsV2, nil
}

func (c *componentCheck) visit(value any, parent int64, insideCollapsible bool) error {
	item, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("a component must be a JSON object")
	}
	kind := componentNumber(item["type"])
	if !slices.Contains([]int64{1, 2, 3, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 17, 24, 25, 26}, kind) {
		return fmt.Errorf("expected a message component type, got %v", item["type"])
	}
	if parent == 0 && !slices.Contains([]int64{1, 9, 10, 12, 13, 14, 17, 24}, kind) {
		return fmt.Errorf("component type %d cannot appear at the top level", kind)
	}
	if kind >= 9 {
		c.needsV2 = true
	}
	c.count++
	if c.count > 40 {
		return fmt.Errorf("a message may contain at most 40 components")
	}
	if id, present := item["id"]; present {
		n := componentNumber(id)
		if n < 0 || n > 1<<32-1 {
			return fmt.Errorf("component IDs must be 32-bit integers")
		}
		if n > 0 {
			key := fmt.Sprint(n)
			if c.identifiers[key] {
				return fmt.Errorf("non-zero component IDs must be unique")
			}
			c.identifiers[key] = true
		}
	}
	if id, present := item["custom_id"]; present {
		s, ok := id.(string)
		if !ok || s == "" || utf8.RuneCountInString(s) > 100 || c.customIDs[s] {
			return fmt.Errorf("custom_id values must be unique strings of 1–100 characters")
		}
		c.customIDs[s] = true
	}
	children, _ := item["components"].([]any)
	switch kind {
	case 1:
		if len(children) == 0 || len(children) > 5 {
			return fmt.Errorf("an action row needs 1–5 buttons or overflow menus, or a single select menu")
		}
		for _, v := range children {
			child, _ := v.(map[string]any)
			typ := componentNumber(child["type"])
			if typ != 2 && typ != 25 && (len(children) != 1 || !slices.Contains([]int64{3, 5, 6, 7, 8}, typ)) {
				return fmt.Errorf("invalid action row child or select menu placement")
			}
		}
	case 9:
		if len(children) < 1 || len(children) > 3 {
			return fmt.Errorf("a section requires 1–3 text displays")
		}
		if err := c.visit(item["accessory"], 9, insideCollapsible); err != nil {
			return fmt.Errorf("section accessory: %w", err)
		}
	case 10:
		if text, ok := item["content"].(string); !ok || text == "" {
			return fmt.Errorf("a text display needs content")
		}
	case 11:
		if parent != 9 {
			return fmt.Errorf("a thumbnail is a section accessory")
		}
		if size, ok := item["size"]; ok && (componentNumber(size) < 0 || componentNumber(size) > 4) {
			return fmt.Errorf("thumbnail size must be 0–4")
		}
	case 17:
		if parent != 0 || len(children) == 0 {
			return fmt.Errorf("a container must be at the top level and have child components")
		}
	case 24, 25:
		key, limit := "items", 10
		if kind == 24 {
			if insideCollapsible || (parent != 0 && parent != 17) {
				return fmt.Errorf("collapsibles can only appear at the top level or inside a container")
			}
			insideCollapsible = true
		} else {
			if parent != 1 && parent != 9 {
				return fmt.Errorf("overflow menus belong in an action row or section accessory")
			}
			key, limit = "groups", 8
		}
		groups, _ := item[key].([]any)
		if len(groups) < 1 || len(groups) > limit {
			return fmt.Errorf("component %d requires 1–%d %s", kind, limit, key)
		}
		for _, v := range groups {
			group, _ := v.(map[string]any)
			nested, _ := group["components"].([]any)
			if len(nested) == 0 {
				return fmt.Errorf("each %s entry must have child components", key)
			}
			if kind == 24 {
				label, _ := group["label"].(string)
				if label == "" || utf8.RuneCountInString(label) > 100 {
					return fmt.Errorf("collapsible item labels need 1–100 characters")
				}
			}
			children = append(children, nested...)
		}
		if kind == 25 && len(children) > 8 {
			return fmt.Errorf("an overflow menu allows up to eight menu action items in total")
		}
	case 26:
		if parent != 25 {
			return fmt.Errorf("menu action items belong in overflow menus")
		}
		_, hasID := item["custom_id"]
		link, _ := item["url"].(string)
		if componentNumber(item["style"]) == 3 {
			if hasID || link == "" {
				return fmt.Errorf("a link menu action item requires a URL and no custom_id")
			}
		} else if !hasID || link != "" {
			return fmt.Errorf("a non-link menu action item requires custom_id and no URL")
		}
	}
	if parent == 25 && kind != 26 {
		return fmt.Errorf("overflow groups accept only menu action items")
	}
	for _, child := range children {
		if err := c.visit(child, kind, insideCollapsible); err != nil {
			return err
		}
	}
	return nil
}

// Discord expands media information and fills in optional defaults. Preserve
// the exact configured JSON only when the submitted fields still match.
func componentMatches(want, got any) bool {
	switch w := want.(type) {
	case []any:
		g, ok := got.([]any)
		if !ok || len(w) != len(g) {
			return false
		}
		for i, v := range w {
			if !componentMatches(v, g[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range w {
			if k == "id" && componentNumber(v) == 0 {
				continue
			}
			other, present := g[k]
			if !present && componentDefault(k, v, w) {
				continue
			}
			if !componentMatches(v, other) {
				return false
			}
		}
		for k, v := range g {
			if _, provided := w[k]; !provided && !componentDefault(k, v, g) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(want, got)
	}
}

func componentDefault(key string, v any, object map[string]any) bool {
	if v == nil {
		return true
	}
	switch key {
	case "id":
		_, hasType := object["type"]
		return hasType
	case "proxy_url", "width", "height", "content_type", "placeholder", "placeholder_version", "attachment_id", "flags", "loading_state", "content_scan_version":
		return true
	case "disabled", "default", "expanded", "spoiler", "animated":
		return v == false
	case "divider":
		return v == true
	case "spacing", "min_values", "max_values":
		return componentNumber(v) == 1
	case "style":
		return componentNumber(object["type"]) == 26 && componentNumber(v) == 1
	case "size":
		return componentNumber(object["type"]) == 13 || componentNumber(v) == 0
	case "name":
		return componentNumber(object["type"]) == 13
	}
	return false
}

func attachmentURL(value string, items []messageAttachment) string {
	base, _, _ := strings.Cut(value, "?")
	if base == "" {
		return value
	}
	for _, a := range items {
		for _, candidate := range []string{a.URL, a.ProxyURL} {
			if remote, _, _ := strings.Cut(candidate, "?"); base == remote {
				return "attachment://" + a.Filename
			}
		}
	}
	return value
}

func normalizeComponentMedia(v any, attachments []messageAttachment) {
	switch obj := v.(type) {
	case []any:
		for _, child := range obj {
			normalizeComponentMedia(child, attachments)
		}
	case map[string]any:
		delete(obj, "proxy_url")
		for key, child := range obj {
			if key == "url" {
				if raw, ok := child.(string); ok {
					obj[key] = attachmentURL(raw, attachments)
				}
			}
			normalizeComponentMedia(child, attachments)
		}
	}
}

func messageComponentsState(prior types.String, raw json.RawMessage, attachments []messageAttachment) (types.String, error) {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("[]")
	}
	rows, err := decodeMessageComponents(raw)
	if err != nil {
		return types.StringNull(), err
	}
	normalizeComponentMedia(rows, attachments)
	if known(prior) {
		if configured, err := decodeMessageComponents([]byte(prior.ValueString())); err == nil && componentMatches(configured, rows) {
			return prior, nil
		}
	}
	if len(rows) == 0 && !known(prior) {
		return types.StringNull(), nil
	}
	result, err := json.Marshal(rows)
	if err != nil {
		return types.StringNull(), err
	}
	return types.StringValue(string(result)), nil
}

package provider

import (
	"context"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// A key exists only in Terraform. Adopting keys on import is a local change.
// Replacing an established key, on the other hand, plans a new (unknown) ID.
// A null list in a legacy state has no entries to compare.
func sameChannelTags(a, b types.List) bool {
	return slices.EqualFunc(a.Elements(), b.Elements(), func(x, y attr.Value) bool {
		left, right := x.(types.Object).Attributes(), y.(types.Object).Attributes()
		for name, v := range left {
			if name != "key" && !v.Equal(right[name]) {
				return false
			}
		}
		return true
	})
}

// Only Discord-assigned IDs may still be unknown when an update starts.
func resolvedChannelTags(tags types.List) bool {
	if !known(tags) {
		return false
	}
	for _, tag := range tags.Elements() {
		if !known(tag) {
			return false
		}
		for name, value := range tag.(types.Object).Attributes() {
			if name != "id" && value.IsUnknown() {
				return false
			}
		}
	}
	return true
}

// Discord replaces the entire list, even on an unrelated channel edit.
// Check a known plan against its starting point before any write. The
// previous and current lists must agree even if the plan clears every tag.
func preparePostChannelTags(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse, planned, prior types.List, live postChannelModel, reported bool, body map[string]any) {
	at := path.Root("available_tags")
	var config types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, at, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !config.IsNull() && (!resolvedChannelTags(config) || !resolvedChannelTags(planned)) {
		resp.Diagnostics.AddAttributeError(at, "Unknown channel tags", "The configured tags must be known before applying the channel change. No update was sent.")
		return
	}
	if known(planned) && !sameChannelTags(prior, live.fields().AvailableTags) {
		resp.Diagnostics.Append(resp.State.Set(ctx, live)...)
		resp.Diagnostics.AddAttributeError(at, "Channel tags changed", "Discord's tags changed since planning. No update was sent. Refresh and review a new plan before applying the channel change.")
		return
	}
	// Apply sees raw configuration. The plan can keep the prior list
	// because of ignore_changes even when the configuration differs.
	if config.IsNull() || sameChannelTags(prior, planned) {
		delete(body, "available_tags")
		return
	}
	if !reported {
		resp.Diagnostics.AddAttributeError(at, "Unconfirmed channel tags", "Discord did not return available_tags. No update was sent. Check the channel and review a new plan with refresh enabled.")
	}
}

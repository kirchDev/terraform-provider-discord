package provider

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func (r *autoModerationRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m autoModerationRuleResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(m.Name) && utf8.RuneCountInString(m.Name.ValueString()) > 100 {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid rule name", "Use a rule name of at most 100 characters.")
	}
	trigger := m.TriggerType.ValueInt64()
	if known(m.TriggerType) && known(m.EventType) && (trigger == 6) != (m.EventType.ValueInt64() == 2) {
		resp.Diagnostics.AddAttributeError(path.Root("event_type"), "Incompatible AutoMod event", "Use event_type 2 for member profile rules and event_type 1 for message rules.")
	}
	validateAutoModSets(m, &resp.Diagnostics)
	if !known(m.Actions) {
		return
	}
	actions := m.Actions.Elements()
	if len(actions) < 1 || len(actions) > 5 {
		resp.Diagnostics.AddAttributeError(path.Root("actions"), "Invalid AutoMod actions", "Provide between 1 and 5 actions.")
	}
	for i, element := range actions {
		if !known(element) {
			continue
		}
		values := element.(types.Object).Attributes()
		if !known(values["type"]) {
			continue
		}
		action := values["type"].(types.Int64).ValueInt64()
		actionPath := path.Root("actions").AtListIndex(i)
		if known(m.TriggerType) && action == 4 && trigger != 6 {
			resp.Diagnostics.AddAttributeError(actionPath, "Incompatible AutoMod action", "Blocking member interaction requires a member profile rule (trigger_type 6).")
		}
		if known(m.TriggerType) && action == 3 && trigger != 1 && trigger != 5 {
			resp.Diagnostics.AddAttributeError(actionPath, "Incompatible AutoMod timeout", "Timeouts require a keyword or mention spam rule.")
		}
		for _, field := range []struct {
			name     string
			kind     int64
			required bool
		}{
			{"custom_message", 1, false}, {"channel_id", 2, true}, {"duration_seconds", 3, true},
		} {
			value := values[field.name]
			if field.kind != action && known(value) || field.kind == action && field.required && value.IsNull() {
				resp.Diagnostics.AddAttributeError(actionPath.AtName(field.name), "Invalid action metadata", fmt.Sprintf("%s is %s for action type %d.", field.name, map[bool]string{true: "required", false: "not supported"}[field.kind == action], action))
			}
		}
		if msg := values["custom_message"].(types.String); known(msg) && utf8.RuneCountInString(msg.ValueString()) > 150 {
			resp.Diagnostics.AddAttributeError(actionPath.AtName("custom_message"), "Invalid AutoMod message", "Use at most 150 characters.")
		}
	}
}

func validateAutoModSets(m autoModerationRuleResourceModel, diags *diag.Diagnostics) {
	t := m.TriggerType.ValueInt64()
	keyword := t == 1 || t == 6
	allowMax := 100
	if t == 4 || !known(m.TriggerType) {
		allowMax = 1000
	}
	for _, field := range []struct {
		name       string
		value      types.Set
		applicable bool
		max, width int
	}{
		{"keyword_filter", m.KeywordFilter, keyword, 1000, 60},
		{"regex_patterns", m.RegexPatterns, keyword, 10, 260},
		{"allow_list", m.AllowList, keyword || t == 4, allowMax, 60},
		{"presets", m.Presets, t == 4, 3, 0},
		{"exempt_roles", m.ExemptRoles, true, 20, 0},
		{"exempt_channels", m.ExemptChannels, true, 50, 0},
	} {
		if !known(field.value) {
			continue
		}
		p := path.Root(field.name)
		if known(m.TriggerType) && !field.applicable {
			diags.AddAttributeError(p, "Incompatible trigger metadata", fmt.Sprintf("%s does not apply to trigger_type %d.", field.name, t))
		}
		if len(field.value.Elements()) > field.max {
			diags.AddAttributeError(p, "Too many AutoMod entries", fmt.Sprintf("%s allows at most %d entries.", field.name, field.max))
		}
		for _, element := range field.value.Elements() {
			if element.IsUnknown() {
				continue
			}
			if element.IsNull() {
				diags.AddAttributeError(p, "Invalid AutoMod value", "Entries cannot be null.")
				continue
			}
			if field.name == "presets" {
				if n := element.(types.Int64).ValueInt64(); n < 1 || n > 3 {
					diags.AddAttributeError(p, "Invalid keyword preset", "Use a preset ID from 1 to 3.")
				}
				continue
			}
			text := element.(types.String).ValueString()
			if field.width == 0 && !validSnowflake(text) {
				diags.AddAttributeError(p, "Invalid Discord ID", "Exemptions must be Discord snowflake IDs.")
			}
			if field.width > 0 && (text == "" || utf8.RuneCountInString(text) > field.width) {
				diags.AddAttributeError(p, "Invalid AutoMod entry length", fmt.Sprintf("%s entries must contain 1 to %d characters.", field.name, field.width))
			}
		}
	}
	if known(m.TriggerType) && t != 5 && (known(m.MentionTotalLimit) || known(m.MentionRaidProtectionEnabled)) {
		diags.AddAttributeError(path.Root("trigger_type"), "Incompatible mention settings", "Mention limits and raid protection require a mention spam rule (trigger_type 5).")
	}
	if t == 6 && !m.KeywordFilter.IsUnknown() && !m.RegexPatterns.IsUnknown() && len(m.KeywordFilter.Elements())+len(m.RegexPatterns.Elements()) == 0 {
		diags.AddAttributeError(path.Root("trigger_type"), "Missing profile filter", "Provide at least one keyword or regular expression for a member profile rule.")
	}
}

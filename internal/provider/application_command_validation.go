package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Older configurations use an empty guild ID to select the global endpoint.
// Required IDs, including guild_id in command permission lookups, stay strict.
type applicationCommandGuildValidator struct{ snowflakeValidator }

func (v applicationCommandGuildValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.ValueString() != "" {
		v.snowflakeValidator.ValidateString(ctx, req, resp)
	}
}

func (r *applicationCommandResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data applicationCommandResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateApplicationCommand(data, &resp.Diagnostics)
}

// Discord requires lowercase slash-command and option names. Context menu
// commands allow spaces and mixed case, as do entry point display names.
var applicationSlashName = regexp.MustCompile(`^[-_ʼ\p{L}\p{N}\p{Devanagari}\p{Thai}]{1,32}$`)

func validApplicationSlashName(name string) bool {
	return strings.ToLower(name) == name && applicationSlashName.MatchString(name)
}

func validateApplicationCommand(data applicationCommandResourceModel, diags *diag.Diagnostics) {
	t := data.Type.ValueInt64()
	if data.Type.IsNull() {
		t = 1
	}
	guild := data.GuildID.ValueString() != ""
	if guild && t == 4 {
		diags.AddAttributeError(path.Root("type"), "Invalid command scope", "A PRIMARY_ENTRY_POINT command can only be registered globally. Omit guild_id.")
	}
	if !data.Type.IsUnknown() && t != 4 && known(data.Handler) {
		diags.AddAttributeError(path.Root("handler"), "Invalid command handler", "Only a PRIMARY_ENTRY_POINT command (type 4) can have a handler.")
	}
	if guild && data.DMPermission.ValueBool() {
		diags.AddAttributeWarning(path.Root("dm_permission"), "Guild command DM setting is ignored", "Guild commands cannot be used in direct messages. Remove dm_permission. To support direct messages, register a global command with contexts including 1.")
	}
	if !guild && known(data.DMPermission) && known(data.Contexts) {
		diags.AddAttributeWarning(path.Root("dm_permission"), "Command contexts take precedence", "Only contexts is sent to Discord. Include 1 for bot DMs. The deprecated dm_permission value is retained in state for compatibility and can be removed.")
	}
	checkCommandSet(diags, "contexts", data.Contexts, 2, guild)
	checkCommandSet(diags, "integration_types", data.IntegrationTypes, 1, guild)
	checkStringLength(diags, path.Root("name"), data.Name, 1, 32)
	checkApplicationLocalizations(diags, path.Root("name_localizations"), data.NameLocalizations, 32)
	checkApplicationLocalizations(diags, path.Root("description_localizations"), data.DescriptionLocalizations, 100)
	if t == 1 {
		if known(data.Name) && !validApplicationSlashName(data.Name.ValueString()) {
			diags.AddAttributeError(path.Root("name"), "Invalid chat input command name", "Use a lowercase slash command name without spaces.")
		}
		for locale, name := range data.NameLocalizations.Elements() {
			if known(name) && !validApplicationSlashName(name.(types.String).ValueString()) {
				diags.AddAttributeError(path.Root("name_localizations").AtMapKey(locale), "Invalid localized chat input command name", "Localized slash command names also use lowercase characters without spaces.")
			}
		}
	}
	switch t {
	case 1, 4:
		if data.Description.IsNull() {
			diags.AddAttributeError(path.Root("description"), "Missing command description", "Chat input and primary entry point commands require a description.")
		}
		checkStringLength(diags, path.Root("description"), data.Description, 1, 100)
	case 2, 3:
		if data.Description.ValueString() != "" || len(data.DescriptionLocalizations.Elements()) != 0 {
			diags.AddAttributeError(path.Root("description"), "Invalid command description", "User and message commands have no description. Omit description and description_localizations.")
		}
	}
	if v := data.DefaultMemberPermissions; known(v) {
		if _, err := parseBits(v.ValueString()); err != nil || v.ValueString() == "" {
			diags.AddAttributeError(path.Root("default_member_permissions"), "Invalid member permissions", "Use an unsigned decimal string such as \"0\" or the value from discord_permission.")
		}
	}
	if v := data.OptionsJSON; known(v) {
		options, err := applicationCommandOptions(v.ValueString())
		if err != nil {
			diags.AddAttributeError(path.Root("options_json"), "Invalid command options", err.Error())
		} else if !data.Type.IsUnknown() && t != 1 && len(options) > 0 {
			diags.AddAttributeError(path.Root("options_json"), "Invalid command options", "Only chat input commands (type 1) can define options.")
		}
	}
}

func checkCommandSet(diags *diag.Diagnostics, name string, values types.Set, maxValue int64, guild bool) {
	if !known(values) {
		return
	}
	if guild {
		diags.AddAttributeWarning(path.Root(name), "Guild command setting is ignored", name+" is only supported for global commands. This value is retained in state for compatibility and is not sent to Discord. Omit it on guild commands.")
		return
	}
	if len(values.Elements()) == 0 {
		diags.AddAttributeError(path.Root(name), "Empty command contexts", "Provide at least one context or omit the attribute.")
	}
	for _, element := range values.Elements() {
		if element.IsUnknown() {
			continue
		}
		v := element.(types.Int64)
		if v.IsNull() || v.ValueInt64() < 0 || v.ValueInt64() > maxValue {
			diags.AddAttributeError(path.Root(name), "Invalid command context", fmt.Sprintf("Each value must be an integer from 0 to %d.", maxValue))
		}
	}
}

// Keep the original JSON representation for Discord's recursive option schema.
// Decoding through interface{} would turn numeric choices into float64.
func applicationCommandOptions(raw string) ([]json.RawMessage, error) {
	var options []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &options); err != nil || options == nil {
		return nil, fmt.Errorf("options_json must be a JSON array of option objects")
	}
	if err := checkCommandOptions(options, 0); err != nil {
		return nil, err
	}
	return options, nil
}

func checkCommandOptions(options []json.RawMessage, parentType int64) error {
	if len(options) > 25 {
		return fmt.Errorf("each command or subcommand can have at most 25 options")
	}
	var hasSubcommands, hasValues, optionalSeen bool
	names := map[string]bool{}
	for i, raw := range options {
		var item struct {
			Type         int64             `json:"type"`
			Name         string            `json:"name"`
			Description  string            `json:"description"`
			FileTypes    []string          `json:"file_types"`
			Options      []json.RawMessage `json:"options"`
			Choices      []json.RawMessage `json:"choices"`
			Autocomplete bool              `json:"autocomplete"`
			Required     bool              `json:"required"`
		}
		if err := json.Unmarshal(raw, &item); err != nil || item.Type < 1 || !validApplicationSlashName(item.Name) || item.Description == "" || utf8.RuneCountInString(item.Description) > 100 {
			return fmt.Errorf("option %d must be an object with a type, a lowercase 1–32 character name without spaces and a 1–100 character description", i)
		}
		if names[item.Name] {
			return fmt.Errorf("duplicate command option name %q", item.Name)
		}
		names[item.Name] = true
		subcommand := item.Type == 1 || item.Type == 2
		if parentType == 2 && item.Type != 1 || parentType == 1 && subcommand {
			return fmt.Errorf("invalid nesting for option %q. A group can contain subcommands and a subcommand can contain parameters", item.Name)
		}
		if subcommand {
			hasSubcommands = true
		} else {
			hasValues = true
			if item.Required && optionalSeen {
				return fmt.Errorf("required option %q must come before optional options", item.Name)
			}
			if !item.Required {
				optionalSeen = true
			}
		}
		if hasSubcommands && hasValues {
			return fmt.Errorf("cannot mix subcommands and parameters at the same level")
		}
		if (item.Autocomplete || len(item.Choices) > 0) && item.Type != 3 && item.Type != 4 && item.Type != 10 {
			return fmt.Errorf("only string, integer and number options can have choices or autocomplete")
		}
		if len(item.Choices) > 25 || item.Autocomplete && len(item.Choices) > 0 {
			return fmt.Errorf("option %q can have up to 25 choices or autocomplete", item.Name)
		}
		if item.FileTypes != nil {
			if item.Type != 11 || len(item.FileTypes) > 10 {
				return fmt.Errorf("only attachment options (type 11) support file_types, with up to 10 values")
			}
			seen := map[string]bool{}
			for _, kind := range item.FileTypes {
				group := kind == "image" || kind == "audio" || kind == "video"
				extension := strings.HasPrefix(kind, ".") && len(kind) > 1
				if seen[strings.ToLower(kind)] || utf8.RuneCountInString(kind) > 16 || (!group && !extension) {
					return fmt.Errorf("option %q requires unique file types of up to 16 characters, such as image, audio, video or .pdf", item.Name)
				}
				seen[strings.ToLower(kind)] = true
			}
		}
		if len(item.Options) > 0 {
			if !subcommand {
				return fmt.Errorf("only subcommands and subcommand groups may have nested options")
			}
			if err := checkCommandOptions(item.Options, item.Type); err != nil {
				return err
			}
		}
	}
	return nil
}

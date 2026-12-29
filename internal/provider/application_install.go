package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

type applicationInstallParamsWire struct {
	Scopes      []string `json:"scopes"`
	Permissions string   `json:"permissions"`
}

type applicationIntegrationWire struct {
	OAuth2InstallParams *applicationInstallParamsWire `json:"oauth2_install_params,omitempty"`
}

type applicationInstallParams struct {
	Scopes      types.Set    `tfsdk:"scopes"`
	Permissions types.String `tfsdk:"permissions"`
}

type applicationIntegration struct {
	OAuth2InstallParams types.Object `tfsdk:"oauth2_install_params"`
}

var applicationInstallTypes = map[string]attr.Type{
	"scopes":      types.SetType{ElemType: types.StringType},
	"permissions": types.StringType,
}

var applicationIntegrationTypes = map[string]attr.Type{
	"oauth2_install_params": types.ObjectType{AttrTypes: applicationInstallTypes},
}

func applicationInstallAttribute(managed bool) schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		MarkdownDescription: "Default authorization scopes and requested bot permissions.",
		Optional:            managed,
		Computed:            true,
		Attributes: map[string]schema.Attribute{
			"scopes":      schema.SetAttribute{MarkdownDescription: "OAuth2 scopes for the installation link (`applications.commands` and/or `bot`).", ElementType: types.StringType, Required: managed, Computed: !managed},
			"permissions": schema.StringAttribute{MarkdownDescription: "Bot permission bitfield as a decimal string. Use `\"0\"` for no permissions.", Required: managed, Computed: !managed},
		},
	}
}

func applicationIntegrationAttribute(managed bool) schema.MapNestedAttribute {
	description := "Installation settings by context. Key `\"0\"` denotes guild installs and `\"1\"` denotes user installs."
	if managed {
		description += " Configure the complete map of supported contexts. Omitting an existing key can disable that installation context. Use `{}` to keep a context and accept its current or default OAuth2 settings. Omit the entire attribute to leave all contexts unchanged."
	}
	return schema.MapNestedAttribute{
		MarkdownDescription: description,
		Optional:            managed,
		Computed:            true,
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"oauth2_install_params": applicationInstallAttribute(managed),
		}},
	}
}

func applicationInstallObject(ctx context.Context, a *applicationInstallParamsWire, diags *diag.Diagnostics) types.Object {
	if a == nil {
		return types.ObjectNull(applicationInstallTypes)
	}
	scopes, d := types.SetValueFrom(ctx, types.StringType, a.Scopes)
	diags.Append(d...)
	result, d := types.ObjectValueFrom(ctx, applicationInstallTypes, applicationInstallParams{Scopes: scopes, Permissions: types.StringValue(a.Permissions)})
	diags.Append(d...)
	return result
}

func applicationIntegrationMap(ctx context.Context, config map[string]applicationIntegrationWire, diags *diag.Diagnostics) types.Map {
	values := map[string]applicationIntegration{}
	for key, item := range config {
		values[key] = applicationIntegration{OAuth2InstallParams: applicationInstallObject(ctx, item.OAuth2InstallParams, diags)}
	}
	result, d := types.MapValueFrom(ctx, types.ObjectType{AttrTypes: applicationIntegrationTypes}, values)
	diags.Append(d...)
	return result
}

func applicationInstallBody(ctx context.Context, p path.Path, value types.Object, applying bool, diags *diag.Diagnostics) *applicationInstallParamsWire {
	if !known(value) {
		return nil
	}
	var params applicationInstallParams
	d := value.As(ctx, &params, basetypes.ObjectAsOptions{})
	diags.Append(d...)
	if d.HasError() {
		return nil
	}
	if applying && (!known(params.Permissions) || !known(params.Scopes)) {
		diags.AddAttributeError(p, "Incomplete installation settings", "Resolve the permissions and scopes before updating the application.")
		return nil
	}
	if v := params.Permissions; known(v) {
		if _, err := parseBits(v.ValueString()); err != nil || v.ValueString() == "" {
			diags.AddAttributeError(p.AtName("permissions"), "Invalid installation permissions", "Provide the requested bot permissions as an unsigned decimal string.")
		}
	}
	if known(params.Scopes) && len(params.Scopes.Elements()) == 0 {
		diags.AddAttributeError(p.AtName("scopes"), "Missing installation scope", "Specify at least one of applications.commands or bot.")
	}
	scopes := []string{}
	for _, element := range params.Scopes.Elements() {
		if element.IsUnknown() {
			if applying {
				diags.AddAttributeError(p.AtName("scopes"), "Incomplete installation scopes", "Resolve every scope before updating the application.")
			}
			continue
		}
		scope := element.(types.String).ValueString()
		if scope != "applications.commands" && scope != "bot" {
			diags.AddAttributeError(p.AtName("scopes"), "Invalid installation scope", "Discord-provided installation links support applications.commands and bot.")
			continue
		}
		scopes = append(scopes, scope)
	}
	return &applicationInstallParamsWire{Scopes: scopes, Permissions: params.Permissions.ValueString()}
}

func applicationIntegrationBody(ctx context.Context, value types.Map, applying bool, diags *diag.Diagnostics) map[string]applicationIntegrationWire {
	root := path.Root("integration_types_config")
	if len(value.Elements()) == 0 {
		diags.AddAttributeError(root, "Missing installation context", "Supply at least one installation context or omit integration_types_config.")
	}
	result := map[string]applicationIntegrationWire{}
	for key, element := range value.Elements() {
		p := root.AtMapKey(key)
		if key != "0" && key != "1" {
			diags.AddAttributeError(p, "Invalid installation context", "Use key \"0\" for guild installations or \"1\" for user installations.")
			continue
		}
		if element.IsUnknown() {
			if applying {
				diags.AddAttributeError(p, "Incomplete installation configuration", "Resolve every context before updating the application.")
			}
			continue
		}
		if element.IsNull() {
			diags.AddAttributeError(p, "Invalid installation configuration", "Use {} for an installation context without default settings.")
			continue
		}
		var config applicationIntegration
		d := element.(types.Object).As(ctx, &config, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			continue
		}
		params := applicationInstallBody(ctx, p.AtName("oauth2_install_params"), config.OAuth2InstallParams, applying, diags)
		result[key] = applicationIntegrationWire{OAuth2InstallParams: params}
	}
	return result
}

// An empty context object accepts the service's current install settings.
// An omitted OAuth2 object is unknown in an update plan. During planning
// an unknown configuration expression must still be allowed to resolve.
func applicationIntegrationMatches(requested, current types.Map, applying bool) bool {
	if !known(requested) || !known(current) {
		return false
	}
	settings, live := requested.Elements(), current.Elements()
	if len(settings) != len(live) {
		return false
	}
	for key, item := range settings {
		if !known(item) || !known(live[key]) {
			return false
		}
		params := item.(types.Object).Attributes()["oauth2_install_params"]
		if params.IsNull() || applying && params.IsUnknown() {
			continue
		}
		if !item.Equal(live[key]) {
			return false
		}
	}
	return true
}

// Send the complete set of requested contexts. Discord can fill in default
// OAuth2 settings for an empty object. Preserve those settings when a sibling
// changes and compare scopes as sets to avoid spurious PATCHes.
func applicationIntegrationPatch(ctx context.Context, config types.Map, live map[string]applicationIntegrationWire, diags *diag.Diagnostics) map[string]applicationIntegrationWire {
	requested := applicationIntegrationBody(ctx, config, true, diags)
	if diags.HasError() {
		return nil
	}
	for key, item := range live {
		setting, ok := requested[key]
		if !ok {
			diags.AddAttributeWarning(path.Root("integration_types_config"), "Installation context omitted", "Discord currently supports installation context "+key+". Omitting this key may disable that context. Include it with an empty object to keep its current settings.")
		} else if setting.OAuth2InstallParams == nil {
			requested[key] = item
		}
	}
	return requested
}

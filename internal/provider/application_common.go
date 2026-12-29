package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type applicationDataSourceClient struct {
	client *client.Client
}

func (d *applicationDataSourceClient) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	d.client = c
}

// The @me endpoints follow the token. Never silently adopt a different bot or
// application when credentials change or the wrong snowflake was imported.
func checkApplicationIdentity(kind string, expected types.String, actual string) error {
	if actual == "" {
		return fmt.Errorf("received a %s without an ID from Discord", kind)
	}
	if known(expected) && expected.ValueString() != actual {
		return fmt.Errorf("the configured bot token selects %s %q, but this resource manages %q. Check the token and the import ID", kind, actual, expected.ValueString())
	}
	return nil
}

// Discord accepts null to clear images and URL settings. An omitted setting
// leaves the remote value alone. Remember an explicit reset on subsequent reads.
func applicationNullableString(prior types.String, current *string) types.String {
	if current == nil && known(prior) && prior.ValueString() == "" {
		return prior
	}
	return types.StringPointerValue(current)
}

func applicationPatchString(body map[string]any, key string, value, prior types.String) {
	if !known(value) || value.Equal(prior) {
		return
	}
	if value.ValueString() == "" {
		body[key] = nil
	} else {
		body[key] = value.ValueString()
	}
}

// Both @me resources adopt an existing object that the bot cannot delete.
type applicationSelfResource struct{ resourceClient }

func (r *applicationSelfResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *applicationSelfResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected the snowflake ID of the current application or bot user.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func applicationLocalizations(ctx context.Context, prior types.Map, values map[string]string, diags *diag.Diagnostics) types.Map {
	// The API can omit an empty dictionary or serialize it as null or {}.
	if len(values) == 0 {
		if known(prior) && len(prior.Elements()) == 0 {
			return prior
		}
		return types.MapNull(types.StringType)
	}
	result, d := types.MapValueFrom(ctx, types.StringType, values)
	diags.Append(d...)
	return result
}

func checkApplicationLocalizations(diags *diag.Diagnostics, p path.Path, values types.Map, limit int) {
	for locale, element := range values.Elements() {
		if element.IsNull() {
			diags.AddAttributeError(p.AtMapKey(locale), "Invalid localization", "Each configured locale must have a translation.")
			continue
		}
		checkStringLength(diags, p.AtMapKey(locale), element.(types.String), 1, limit)
	}
}

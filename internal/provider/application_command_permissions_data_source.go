package provider

import (
	"context"
	"errors"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*applicationCommandPermissionsDataSource)(nil)

// NewApplicationCommandPermissionsDataSource reads command permission overrides in a guild.
func NewApplicationCommandPermissionsDataSource() datasource.DataSource {
	return &applicationCommandPermissionsDataSource{}
}

type applicationCommandPermissionsDataSource struct{ applicationDataSourceClient }

func (d *applicationCommandPermissionsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_command_permissions"
}

func (d *applicationCommandPermissionsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads [application command permission overrides](https://docs.discord.com/developers/interactions/application-commands#permissions) with the provider's bot token. Omit `command_id` to fetch all overrides in the guild. Discord requires an authorized user's OAuth2 Bearer token to edit overrides.",
		Attributes: map[string]schema.Attribute{
			"application_id": lookupID("application"),
			"guild_id":       lookupID("guild"),
			"command_id":     schema.StringAttribute{MarkdownDescription: "Limit results to a single command ID. Use the application ID to retrieve application-wide overrides.", Optional: true, Validators: []validator.String{snowflakeValidator{}}},
			"commands": schema.ListNestedAttribute{
				MarkdownDescription: "Permission records grouped by command. An ID equal to the application ID denotes application-wide overrides. A single lookup returns an empty list if Discord reports unknown command permissions (HTTP 404 with [code 10066](https://docs.discord.com/developers/topics/opcodes-and-status-codes#json-json-error-codes)). This does not confirm the command exists.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id": schema.StringAttribute{MarkdownDescription: "Command or application ID.", Computed: true},
					"permissions": schema.ListNestedAttribute{
						MarkdownDescription: "Explicit overrides. These do not include inferred permissions.",
						Computed:            true,
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"id":         schema.StringAttribute{MarkdownDescription: "Role, user or channel ID. The guild ID identifies @everyone and the guild ID minus one identifies all channels.", Computed: true},
							"type":       schema.Int64Attribute{MarkdownDescription: "Target type (`1` role, `2` user, `3` channel).", Computed: true},
							"permission": schema.BoolAttribute{MarkdownDescription: "Whether to allow the command for this target.", Computed: true},
						}},
					},
				}},
			},
		},
	}
}

func (d *applicationCommandPermissionsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data struct {
		ApplicationID types.String `tfsdk:"application_id"`
		GuildID       types.String `tfsdk:"guild_id"`
		CommandID     types.String `tfsdk:"command_id"`
		Commands      types.List   `tfsdk:"commands"`
	}
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	type record struct {
		ID          string `json:"id" tfsdk:"id"`
		Permissions []struct {
			ID         string `json:"id" tfsdk:"id"`
			Type       int64  `json:"type" tfsdk:"type"`
			Permission bool   `json:"permission" tfsdk:"permission"`
		} `json:"permissions" tfsdk:"permissions"`
	}
	endpoint := applicationCommandsPath(data.ApplicationID, data.GuildID)
	records := []record{}
	var err error
	if data.CommandID.IsNull() {
		err = d.client.Get(ctx, endpoint+"/permissions", &records)
	} else {
		var item record
		err = d.client.Get(ctx, endpoint+"/"+data.CommandID.ValueString()+"/permissions", &item)
		// 10066 identifies a missing permissions record. A missing command
		// (10063), guild, or application must still surface as an error.
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound && apiErr.Code == 10066 {
			err = nil
		} else if err == nil {
			records = append(records, item)
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Discord application command permissions", err.Error())
		return
	}
	list, diags := types.ListValueFrom(ctx, data.Commands.ElementType(ctx), records)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.Commands = list
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

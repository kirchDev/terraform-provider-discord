package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
)

var _ datasource.DataSourceWithConfigure = (*applicationRoleConnectionMetadataDataSource)(nil)

// NewApplicationRoleConnectionMetadataDataSource reads an application's linked role criteria.
func NewApplicationRoleConnectionMetadataDataSource() datasource.DataSource {
	return &applicationRoleConnectionMetadataDataSource{}
}

type applicationRoleConnectionMetadataDataSource struct{ applicationDataSourceClient }

func (d *applicationRoleConnectionMetadataDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_role_connection_metadata"
}

func (d *applicationRoleConnectionMetadataDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads all [linked role metadata](https://docs.discord.com/developers/resources/application-role-connection-metadata) defined by an application.",
		Attributes: map[string]schema.Attribute{
			"application_id": lookupID("application"),
			"id":             schema.StringAttribute{MarkdownDescription: "Application ID.", Computed: true},
			"records":        applicationMetadataRecords(false),
		},
	}
}

func (d *applicationRoleConnectionMetadataDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data applicationMetadataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var records []applicationMetadataWire
	if err := d.client.Get(ctx, data.endpoint(), &records); err != nil {
		resp.Diagnostics.AddError("Unable to read Discord application role connection metadata", err.Error())
		return
	}
	data.setRecords(ctx, records, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

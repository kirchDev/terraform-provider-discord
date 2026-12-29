package provider

import (
	"context"
	"net/url"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSourceWithConfigure      = (*scheduledEventUserCountsDataSource)(nil)
	_ datasource.DataSourceWithValidateConfig = (*scheduledEventUserCountsDataSource)(nil)
)

// NewScheduledEventUserCountsDataSource returns the discord_scheduled_event_user_counts data source.
func NewScheduledEventUserCountsDataSource() datasource.DataSource {
	return &scheduledEventUserCountsDataSource{}
}

type scheduledEventUserCountsDataSource struct{ scheduledEventReader }

type scheduledEventUserCountsModel struct {
	ServerID        types.String `tfsdk:"server_id"`
	EventID         types.String `tfsdk:"event_id"`
	ExceptionIDs    types.Set    `tfsdk:"exception_ids"`
	UserCount       types.Int64  `tfsdk:"user_count"`
	ExceptionCounts types.Map    `tfsdk:"exception_counts"`
}

func (d *scheduledEventUserCountsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scheduled_event_user_counts"
}

func (d *scheduledEventUserCountsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches subscriber counts for a Discord scheduled event and up to 10 of its exceptions. Discord lists this endpoint in the [v10 OpenAPI specification](https://github.com/discord/discord-api-spec/blob/main/specs/openapi.json) only.",
		Attributes: map[string]schema.Attribute{
			"server_id":        lookupID("guild"),
			"event_id":         lookupID("scheduled event"),
			"exception_ids":    schema.SetAttribute{MarkdownDescription: "Snowflake IDs of up to 10 exceptions to include.", Optional: true, ElementType: types.StringType},
			"user_count":       schema.Int64Attribute{MarkdownDescription: "Number of users subscribed to the event.", Computed: true},
			"exception_counts": schema.MapAttribute{MarkdownDescription: "Subscriber counts keyed by exception ID.", Computed: true, ElementType: types.Int64Type},
		},
	}
}

func (d *scheduledEventUserCountsDataSource) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	var ids types.Set
	p := path.Root("exception_ids")
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, p, &ids)...)
	if resp.Diagnostics.HasError() || ids.IsUnknown() || ids.IsNull() {
		return
	}
	if len(ids.Elements()) > 10 {
		resp.Diagnostics.AddAttributeError(p, "Too many scheduled event exceptions", "Discord accepts at most 10 exception IDs in a count request.")
	}
	for _, el := range ids.Elements() {
		if id, ok := el.(types.String); ok && !id.IsUnknown() && !validSnowflake(id.ValueString()) {
			resp.Diagnostics.AddAttributeError(p, "Invalid exception ID", "Each exception ID must be a Discord snowflake in decimal notation.")
			return
		}
	}
}

func (d *scheduledEventUserCountsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data scheduledEventUserCountsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	endpoint := scheduledEventPath(data.ServerID.ValueString(), data.EventID.ValueString()) + "/users/counts"
	ids, _, err := strSet(ctx, data.ExceptionIDs)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read exception IDs", err.Error())
		return
	}
	if len(ids) != 0 {
		slices.Sort(ids)
		endpoint += "?" + url.Values{"guild_scheduled_event_exception_ids": ids}.Encode()
	}
	var counts struct {
		Event      int64            `json:"guild_scheduled_event_count"`
		Exceptions map[string]int64 `json:"guild_scheduled_event_exception_counts"`
	}
	if err := d.client.Get(ctx, endpoint, &counts); err != nil {
		resp.Diagnostics.AddError("Unable to read Discord scheduled event user counts", err.Error())
		return
	}
	data.UserCount = types.Int64Value(counts.Event)
	m, diags := types.MapValueFrom(ctx, types.Int64Type, counts.Exceptions)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.ExceptionCounts = m
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ datasource.DataSourceWithConfigure = (*stageInstanceDataSource)(nil)

// NewStageInstanceDataSource returns the discord_stage_instance data source.
func NewStageInstanceDataSource() datasource.DataSource {
	return &stageInstanceDataSource{}
}

type stageInstanceDataSource struct{ scheduledEventReader }

type stageInstanceDataSourceModel struct {
	ChannelID             types.String `tfsdk:"channel_id"`
	ID                    types.String `tfsdk:"id"`
	ServerID              types.String `tfsdk:"server_id"`
	Topic                 types.String `tfsdk:"topic"`
	PrivacyLevel          types.Int64  `tfsdk:"privacy_level"`
	GuildScheduledEventID types.String `tfsdk:"guild_scheduled_event_id"`
	DiscoverableDisabled  types.Bool   `tfsdk:"discoverable_disabled"`
}

func (d *stageInstanceDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_stage_instance"
}

func (d *stageInstanceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches the live stage instance for a stage channel. The lookup fails if the channel has no live stage.",
		Attributes: map[string]schema.Attribute{
			"channel_id":               lookupID("stage channel"),
			"id":                       schema.StringAttribute{MarkdownDescription: "Snowflake ID of the live stage instance.", Computed: true},
			"server_id":                schema.StringAttribute{MarkdownDescription: "Snowflake ID of the guild.", Computed: true},
			"topic":                    schema.StringAttribute{MarkdownDescription: "Topic shown to listeners.", Computed: true},
			"privacy_level":            schema.Int64Attribute{MarkdownDescription: "Stage visibility. Guild only is `2`. Discord deprecated public stages (`1`).", Computed: true},
			"guild_scheduled_event_id": schema.StringAttribute{MarkdownDescription: "Snowflake ID of the associated scheduled event, if any.", Computed: true},
			"discoverable_disabled":    schema.BoolAttribute{MarkdownDescription: "Whether Stage Discovery is disabled. Discord has deprecated this field and may omit it.", Computed: true},
		},
	}
}

func (d *stageInstanceDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data stageInstanceDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	stage, err := getStageInstance(ctx, d.client, data.ChannelID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Discord stage instance", err.Error())
		return
	}
	data.ID = types.StringValue(stage.ID)
	data.ServerID = types.StringValue(stage.GuildID)
	data.Topic = types.StringValue(stage.Topic)
	data.PrivacyLevel = types.Int64Value(stage.PrivacyLevel)
	data.GuildScheduledEventID = types.StringPointerValue(stage.GuildScheduledEventID)
	data.DiscoverableDisabled = types.BoolPointerValue(stage.DiscoverableDisabled)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

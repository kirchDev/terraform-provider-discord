package provider

import (
	"context"
	"net/url"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSource              = (*inviteDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*inviteDataSource)(nil)
)

// NewInviteDataSource returns a new discord_invite data source.
func NewInviteDataSource() datasource.DataSource {
	return &inviteDataSource{}
}

type inviteDataSource struct {
	inviteDataSourceClient
}

type inviteDataSourceModel struct {
	inviteDetails
	WithCounts               types.Bool   `tfsdk:"with_counts"`
	WithMetadata             types.Bool   `tfsdk:"with_metadata"`
	MetadataAvailable        types.Bool   `tfsdk:"metadata_available"`
	ApproximateMemberCount   types.Int64  `tfsdk:"approximate_member_count"`
	ApproximatePresenceCount types.Int64  `tfsdk:"approximate_presence_count"`
	GuildScheduledEventID    types.String `tfsdk:"guild_scheduled_event_id"`
	GuildScheduledEventName  types.String `tfsdk:"guild_scheduled_event_name"`
}

func (d *inviteDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_invite"
}

func (d *inviteDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := inviteAttributes()
	attrs["code"] = schema.StringAttribute{MarkdownDescription: "Invite code.", Required: true, Validators: []validator.String{inviteCodeValidator}}
	attrs["with_counts"] = schema.BoolAttribute{MarkdownDescription: "Request approximate member and presence counts. Defaults to true.", Optional: true}
	attrs["with_metadata"] = schema.BoolAttribute{
		MarkdownDescription: "Also retrieve usage metadata from the channel's invite list (**Manage Channels**) or, if forbidden, the guild list (**Manage Guild**). Defaults to false.",
		Optional:            true,
	}
	attrs["metadata_available"] = schema.BoolAttribute{MarkdownDescription: "Whether Discord returned usage, limits and temporary membership metadata.", Computed: true}
	attrs["uses"] = schema.Int64Attribute{MarkdownDescription: "Usage count. Defaults to 0 when metadata is missing.", Computed: true}
	attrs["max_uses"] = schema.Int64Attribute{MarkdownDescription: "Maximum uses. 0 means unlimited or missing metadata.", Computed: true}
	attrs["max_age"] = schema.Int64Attribute{MarkdownDescription: "Lifetime in seconds. 0 means permanent or missing metadata.", Computed: true}
	attrs["temporary"] = schema.BoolAttribute{MarkdownDescription: "Whether membership is temporary. Defaults to false when metadata is missing.", Computed: true}
	attrs["approximate_member_count"] = schema.Int64Attribute{MarkdownDescription: "Approximate member count, if returned.", Computed: true}
	attrs["approximate_presence_count"] = schema.Int64Attribute{MarkdownDescription: "Approximate online member count, if returned.", Computed: true}
	attrs["guild_scheduled_event_id"] = schema.StringAttribute{
		MarkdownDescription: "Snowflake ID of the guild scheduled event to include when resolving the invite.",
		Optional:            true,
		Validators:          []validator.String{inviteSnowflakeValidator},
	}
	attrs["guild_scheduled_event_name"] = schema.StringAttribute{MarkdownDescription: "Name of the requested guild scheduled event if Discord includes it.", Computed: true}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a Discord invite by code. Resolving a code usually omits usage metadata. " +
			"Enable `with_metadata` for a guild channel invite or check `metadata_available` before using " +
			"`uses`, `max_age`, `max_uses` or `temporary`. These attributes retain their historical defaults when absent.",
		Attributes: attrs,
	}
}

func (d *inviteDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data inviteDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	query := url.Values{}
	query.Set("with_counts", strconv.FormatBool(data.WithCounts.IsNull() || data.WithCounts.ValueBool()))
	if id := data.GuildScheduledEventID.ValueString(); id != "" {
		query.Set("guild_scheduled_event_id", id)
	}
	code := data.Code.ValueString()
	var inv inviteLookup
	if err := d.client.Get(ctx, invitePath(code)+"?"+query.Encode(), &inv); err != nil {
		resp.Diagnostics.AddError("Unable to read Discord invite", err.Error())
		return
	}
	if data.WithMetadata.ValueBool() {
		if inv.Channel.id().IsNull() {
			resp.Diagnostics.AddError("Unable to read Discord invite metadata", "with_metadata requires an invite with a guild channel.")
			return
		}
		if err := inv.loadMetadata(ctx, d.client); err != nil {
			resp.Diagnostics.AddError("Unable to read Discord invite metadata", err.Error())
			return
		}
	}
	// Preserve the configured code even if Discord canonicalizes it.
	inv.Code = code
	details, err := inv.details(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Discord invite", err.Error())
		return
	}
	data.inviteDetails = details
	data.MetadataAvailable = types.BoolValue(inv.Uses != nil && inv.MaxUses != nil && inv.MaxAge != nil && inv.Temporary != nil)
	// Preserve the original scalar defaults for existing configurations.
	data.Uses = types.Int64Value(data.Uses.ValueInt64())
	data.MaxUses = types.Int64Value(data.MaxUses.ValueInt64())
	data.MaxAge = types.Int64Value(data.MaxAge.ValueInt64())
	data.Temporary = types.BoolValue(data.Temporary.ValueBool())
	data.ApproximateMemberCount = types.Int64PointerValue(inv.ApproximateMemberCount)
	data.ApproximatePresenceCount = types.Int64PointerValue(inv.ApproximatePresenceCount)
	if event := inv.GuildScheduledEvent; event != nil {
		data.GuildScheduledEventName = types.StringPointerValue(event.Name)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

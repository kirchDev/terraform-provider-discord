package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSource              = (*inviteTargetUsersDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*inviteTargetUsersDataSource)(nil)
)

// NewInviteTargetUsersDataSource returns a new discord_invite_target_users data source.
func NewInviteTargetUsersDataSource() datasource.DataSource {
	return &inviteTargetUsersDataSource{}
}

type inviteTargetUsersDataSource struct {
	inviteDataSourceClient
}

type inviteTargetUsersDataSourceModel struct {
	Code              types.String `tfsdk:"code"`
	UserIDs           types.Set    `tfsdk:"user_ids"`
	IncludeJobStatus  types.Bool   `tfsdk:"include_job_status"`
	JobStatus         types.Int64  `tfsdk:"job_status"`
	JobTotalUsers     types.Int64  `tfsdk:"job_total_users"`
	JobProcessedUsers types.Int64  `tfsdk:"job_processed_users"`
	JobCreatedAt      types.String `tfsdk:"job_created_at"`
	JobCompletedAt    types.String `tfsdk:"job_completed_at"`
	JobErrorMessage   types.String `tfsdk:"job_error_message"`
}

func (d *inviteTargetUsersDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_invite_target_users"
}

func (d *inviteTargetUsersDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads the users allowed to see and accept a targeted invite. The bot must be the inviter " +
			"or have **Manage Guild** or **View Audit Log**. The user IDs are stored in state.",
		Attributes: map[string]schema.Attribute{
			"code": schema.StringAttribute{MarkdownDescription: "Invite code.", Required: true, Validators: []validator.String{inviteCodeValidator}},
			"user_ids": schema.SetAttribute{
				MarkdownDescription: "Snowflake IDs from Discord's target users CSV. Empty when the invite has no targets. Null if the requested job has no processed file yet.",
				ElementType:         types.StringType,
				Computed:            true,
			},
			"include_job_status": schema.BoolAttribute{
				MarkdownDescription: "Also query the latest external CSV upload job. The job fields are null when Discord reports no job.",
				Optional:            true,
			},
			"job_status":          schema.Int64Attribute{MarkdownDescription: "CSV job status (0 unspecified, 1 processing, 2 completed, 3 failed), if requested.", Computed: true},
			"job_total_users":     schema.Int64Attribute{MarkdownDescription: "Number of users in the uploaded CSV.", Computed: true},
			"job_processed_users": schema.Int64Attribute{MarkdownDescription: "Number of users processed so far.", Computed: true},
			"job_created_at":      schema.StringAttribute{MarkdownDescription: "ISO 8601 job creation timestamp.", Computed: true},
			"job_completed_at":    schema.StringAttribute{MarkdownDescription: "ISO 8601 timestamp of successful completion.", Computed: true},
			"job_error_message":   schema.StringAttribute{MarkdownDescription: "Error message for a failed CSV upload.", Computed: true},
		},
	}
}

func (d *inviteTargetUsersDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data inviteTargetUsersDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	code := data.Code.ValueString()
	if data.IncludeJobStatus.ValueBool() {
		job, err := readInviteTargetsJob(ctx, d.client, code)
		if err != nil {
			resp.Diagnostics.AddError("Unable to read Discord invite target users job", err.Error())
			return
		}
		data.JobStatus = types.Int64PointerValue(job.Status)
		data.JobTotalUsers = types.Int64PointerValue(job.TotalUsers)
		data.JobProcessedUsers = types.Int64PointerValue(job.ProcessedUsers)
		data.JobCreatedAt = types.StringPointerValue(job.CreatedAt)
		data.JobCompletedAt = types.StringPointerValue(job.CompletedAt)
		data.JobErrorMessage = types.StringPointerValue(job.ErrorMessage)
	}
	ids, err := readInviteTargets(ctx, d.client, code)
	if err != nil {
		// 40115 means Discord has no processed file. A pending or failed job
		// can still be inspected without claiming its audience is empty.
		if !known(data.JobStatus) || data.JobStatus.ValueInt64() == 2 || !inviteAPIError(err, inviteFileUnprocessed) {
			resp.Diagnostics.AddError("Unable to read Discord invite target users", err.Error())
			return
		}
		data.UserIDs = types.SetNull(types.StringType)
	} else {
		set, diags := types.SetValueFrom(ctx, types.StringType, ids)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		data.UserIDs = set
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

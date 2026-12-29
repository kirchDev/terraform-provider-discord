package provider

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSourceWithConfigure      = (*scheduledEventUsersDataSource)(nil)
	_ datasource.DataSourceWithValidateConfig = (*scheduledEventUsersDataSource)(nil)
)

// NewScheduledEventUsersDataSource returns the discord_scheduled_event_users data source.
func NewScheduledEventUsersDataSource() datasource.DataSource {
	return &scheduledEventUsersDataSource{}
}

type scheduledEventUsersDataSource struct{ scheduledEventReader }

type scheduledEventUsersModel struct {
	ServerID    types.String `tfsdk:"server_id"`
	EventID     types.String `tfsdk:"event_id"`
	ExceptionID types.String `tfsdk:"exception_id"`
	WithMember  types.Bool   `tfsdk:"with_member"`
	Before      types.String `tfsdk:"before"`
	After       types.String `tfsdk:"after"`
	Limit       types.Int64  `tfsdk:"limit"`
	Users       types.List   `tfsdk:"users"`
}

type scheduledEventUser struct {
	UserID      string  `json:"user_id"`
	ExceptionID *string `json:"guild_scheduled_event_exception_id"`
	Response    *int64  `json:"response"`
	User        struct {
		ID         string  `json:"id"`
		Username   *string `json:"username"`
		GlobalName *string `json:"global_name"`
	} `json:"user"`
	Member *struct {
		Nick  *string  `json:"nick"`
		Roles []string `json:"roles"`
	} `json:"member"`
}

type scheduledEventUserModel struct {
	UserID      types.String `tfsdk:"user_id"`
	ExceptionID types.String `tfsdk:"exception_id"`
	Response    types.Int64  `tfsdk:"response"`
	Username    types.String `tfsdk:"username"`
	GlobalName  types.String `tfsdk:"global_name"`
	Nick        types.String `tfsdk:"nick"`
	Roles       types.Set    `tfsdk:"roles"`
}

func (d *scheduledEventUsersDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scheduled_event_users"
}

func scheduledEventUserObject() schema.NestedAttributeObject {
	return schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
		"user_id":      schema.StringAttribute{MarkdownDescription: "Snowflake ID of the user.", Computed: true},
		"exception_id": schema.StringAttribute{MarkdownDescription: "Snowflake ID of the exception, if any.", Computed: true},
		"response":     schema.Int64Attribute{MarkdownDescription: "RSVP returned by Discord. `0` means uninterested and `1` means interested.", Computed: true},
		"username":     schema.StringAttribute{MarkdownDescription: "Username, if Discord includes the user object.", Computed: true},
		"global_name":  schema.StringAttribute{MarkdownDescription: "Global display name, if available.", Computed: true},
		"nick":         schema.StringAttribute{MarkdownDescription: "Nickname in the guild, if available.", Computed: true},
		"roles":        schema.SetAttribute{MarkdownDescription: "Role IDs in the guild, or null if Discord omitted member data.", Computed: true, ElementType: types.StringType},
	}}
}

func (d *scheduledEventUsersDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists RSVPs for a scheduled event or one of its exceptions in ascending user ID order. Reads all pages unless `limit` or `before` selects one page.",
		Attributes: map[string]schema.Attribute{
			"server_id":    lookupID("guild"),
			"event_id":     lookupID("scheduled event"),
			"exception_id": schema.StringAttribute{MarkdownDescription: "Snowflake ID of a single exception. Discord lists this exception-specific endpoint in the [v10 OpenAPI specification](https://github.com/discord/discord-api-spec/blob/main/specs/openapi.json) only. Omit for the event's subscribers.", Optional: true, Validators: []validator.String{snowflakeValidator{}}},
			"with_member":  schema.BoolAttribute{MarkdownDescription: "Request guild member data when available. Defaults to `false`.", Optional: true},
			"before":       schema.StringAttribute{MarkdownDescription: "Fetch one page of up to 100 users before this user ID. Conflicts with `after`.", Optional: true, Validators: []validator.String{snowflakeValidator{}}},
			"after":        schema.StringAttribute{MarkdownDescription: "Start after this user ID. Conflicts with `before`.", Optional: true, Validators: []validator.String{snowflakeValidator{}}},
			"limit":        schema.Int64Attribute{MarkdownDescription: "Read a single page of at most this many users (1–100).", Optional: true, Validators: []validator.Int64{int64Between(1, 100)}},
			"users":        schema.ListNestedAttribute{MarkdownDescription: "User responses to this event or exception.", Computed: true, NestedObject: scheduledEventUserObject()},
		},
	}
}

func (d *scheduledEventUsersDataSource) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	var data scheduledEventUsersModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if !resp.Diagnostics.HasError() && known(data.Before) && known(data.After) {
		resp.Diagnostics.AddAttributeError(path.Root("before"), "Conflicting pagination cursors", "Set only one of before and after.")
	}
}

func (d *scheduledEventUsersDataSource) list(ctx context.Context, data scheduledEventUsersModel) ([]scheduledEventUser, error) {
	endpoint := scheduledEventPath(data.ServerID.ValueString(), data.EventID.ValueString())
	if known(data.ExceptionID) {
		endpoint += "/" + data.ExceptionID.ValueString()
	}
	query := url.Values{}
	if data.WithMember.ValueBool() {
		query.Set("with_member", "true")
	}
	if !data.Before.IsNull() {
		query.Set("before", data.Before.ValueString())
	}
	if !data.After.IsNull() {
		query.Set("after", data.After.ValueString())
	}
	query.Set("limit", "100")
	if !data.Limit.IsNull() {
		query.Set("limit", strconv.FormatInt(data.Limit.ValueInt64(), 10))
	}

	var users []scheduledEventUser
	for {
		var page []scheduledEventUser
		if err := d.client.Get(ctx, endpoint+"/users?"+query.Encode(), &page); err != nil {
			return nil, err
		}
		// The resource documentation uses user.id. The v10 schema also
		// allows standalone user_id without a nested user object.
		for i := range page {
			if page[i].UserID == "" {
				page[i].UserID = page[i].User.ID
			}
			if !validSnowflake(page[i].UserID) {
				return nil, fmt.Errorf("received an RSVP without a valid user ID")
			}
		}
		users = append(users, page...)
		if len(page) < 100 || !data.Limit.IsNull() || !data.Before.IsNull() {
			return users, nil
		}
		next := page[len(page)-1].UserID
		// Snowflakes are unsigned decimal strings. Compare their numeric
		// values to avoid looping on an ignored or stale cursor.
		previous, _ := strconv.ParseUint(query.Get("after"), 10, 64)
		cursor, _ := strconv.ParseUint(next, 10, 64)
		if cursor <= previous {
			return nil, fmt.Errorf("scheduled event users pagination did not advance past %s", query.Get("after"))
		}
		query.Set("after", next)
	}
}

func (d *scheduledEventUsersDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data scheduledEventUsersModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	users, err := d.list(ctx, data)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Discord scheduled event users", err.Error())
		return
	}
	models := make([]scheduledEventUserModel, 0, len(users))
	for _, user := range users {
		entry := scheduledEventUserModel{
			UserID:      types.StringValue(user.UserID),
			ExceptionID: types.StringPointerValue(user.ExceptionID),
			Response:    types.Int64PointerValue(user.Response),
			Username:    types.StringPointerValue(user.User.Username),
			GlobalName:  types.StringPointerValue(user.User.GlobalName),
			Roles:       types.SetNull(types.StringType),
		}
		if user.Member != nil {
			entry.Nick = types.StringPointerValue(user.Member.Nick)
			roles, diags := types.SetValueFrom(ctx, types.StringType, user.Member.Roles)
			resp.Diagnostics.Append(diags...)
			if resp.Diagnostics.HasError() {
				return
			}
			entry.Roles = roles
		}
		models = append(models, entry)
	}
	list, diags := types.ListValueFrom(ctx, scheduledEventUserObject().Type(), models)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.Users = list
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

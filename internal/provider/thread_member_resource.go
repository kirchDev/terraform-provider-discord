package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type threadMemberResource struct{ resourceClient }

type threadMemberModel struct {
	ThreadID       types.String `tfsdk:"thread_id"`
	UserID         types.String `tfsdk:"user_id"`
	ResolvedUserID types.String `tfsdk:"resolved_user_id"`
	JoinTimestamp  types.String `tfsdk:"join_timestamp"`
	Flags          types.Int64  `tfsdk:"flags"`
}

func NewThreadMemberResource() resource.Resource { return &threadMemberResource{} }

func (r *threadMemberResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_thread_member"
}

func (r *threadMemberResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	user := resourceID("user")
	user.MarkdownDescription = "User ID or `@me` to join and leave as the current bot."
	user.Validators = []validator.String{snowflakeValidator{allowMe: true}}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages one [thread membership](https://docs.discord.com/developers/resources/channel#add-thread-member). The thread must be unarchived for changes. Adding another user requires sending messages in the thread. Removing another user requires `MANAGE_THREADS` or ownership of a private thread. Destroy removes the membership, including an existing membership adopted during creation. Import with `thread_id/user_id` or `thread_id/@me`.",
		Attributes: map[string]schema.Attribute{
			"thread_id": resourceID("thread"), "user_id": user, "resolved_user_id": assignedID("member, including when using `@me`"),
			"join_timestamp": schema.StringAttribute{Computed: true, MarkdownDescription: "Time the user last joined the thread."},
			"flags":          schema.Int64Attribute{Computed: true, MarkdownDescription: "Thread membership flags."},
		},
	}
}

// The self endpoints follow the token, but the read endpoint uses a snowflake.
// Resolve before all mutations and refuse to follow a different bot on refresh.
func (r *threadMemberResource) resolve(ctx context.Context, m *threadMemberModel) error {
	id := m.UserID.ValueString()
	if id == "@me" {
		current, err := r.client.BotUserID(ctx)
		if err != nil {
			return err
		}
		if err := checkApplicationIdentity("bot", m.ResolvedUserID, current); err != nil {
			return err
		}
		id = current
	}
	if !validSnowflake(id) || !validSnowflake(m.ThreadID.ValueString()) {
		return fmt.Errorf("invalid thread or user ID")
	}
	m.ResolvedUserID = types.StringValue(id)
	return nil
}

func (m threadMemberModel) route(userID string) string {
	return threadMembersPath(m.ThreadID.ValueString()) + "/" + userID
}

func (r *threadMemberResource) refresh(ctx context.Context, m *threadMemberModel) error {
	var row threadMembership
	if err := r.client.Get(ctx, m.route(m.ResolvedUserID.ValueString()), &row); err != nil {
		return err
	}
	if row.ID != m.ThreadID.ValueString() || row.UserID != m.ResolvedUserID.ValueString() {
		return fmt.Errorf("received a different thread membership from Discord")
	}
	m.JoinTimestamp = types.StringValue(row.JoinTimestamp)
	m.Flags = types.Int64Value(row.Flags)
	return nil
}

func (r *threadMemberResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan threadMemberModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.resolve(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to resolve thread member", err.Error())
		return
	}
	if err := r.client.Write(ctx, "PUT", plan.route(plan.UserID.ValueString()), nil, nil); err != nil {
		resp.Diagnostics.AddError("Unable to join Discord thread", err.Error())
		return
	}
	if err := r.refresh(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read membership after joining thread", err.Error())
		plan.JoinTimestamp = types.StringNull()
		plan.Flags = types.Int64Null()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *threadMemberResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state threadMemberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.resolve(ctx, &state); err != nil {
		resp.Diagnostics.AddError("Unable to resolve thread member", err.Error())
		return
	}
	if err := r.refresh(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord thread membership", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *threadMemberResource) Update(_ context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.State = req.State
}

func (r *threadMemberResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state threadMemberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.resolve(ctx, &state); err != nil {
		resp.Diagnostics.AddError("Unable to resolve thread member", err.Error())
		return
	}
	if err := r.client.Delete(ctx, state.route(state.UserID.ValueString())); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to leave Discord thread", err.Error())
	}
}

func (r *threadMemberResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	thread, user, ok := strings.Cut(req.ID, "/")
	if !ok || !validSnowflake(thread) || (user != "@me" && !validSnowflake(user)) {
		resp.Diagnostics.AddError("Invalid thread membership import ID", "Expected thread_id/user_id or thread_id/@me.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("thread_id"), thread)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), user)...)
}

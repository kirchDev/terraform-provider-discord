package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

var (
	_ datasource.DataSource              = (*invitesDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*invitesDataSource)(nil)
)

// NewGuildInvitesDataSource returns a new discord_guild_invites data source.
func NewGuildInvitesDataSource() datasource.DataSource {
	return &invitesDataSource{
		suffix: "_guild_invites", idAttribute: "server_id", collection: "/guilds/",
		description: "Lists invites for a Discord guild. Requires **Manage Guild** or **View Audit Log**. " +
			"Only **Manage Guild** includes usage, limits, temporary membership and creation time.",
	}
}

// NewChannelInvitesDataSource returns a new discord_channel_invites data source.
func NewChannelInvitesDataSource() datasource.DataSource {
	return &invitesDataSource{
		suffix: "_channel_invites", idAttribute: "channel_id", collection: "/channels/",
		description: "Lists invites and their usage metadata for a Discord guild channel. Requires **Manage Channels**.",
	}
}

type invitesDataSource struct {
	inviteDataSourceClient
	suffix, idAttribute, collection, description string
}

// All invite data sources use the provider's shared, authenticated client.
type inviteDataSourceClient struct {
	client *client.Client
}

func (d *inviteDataSourceClient) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	d.client = c
}

type inviteDetails struct {
	Code                types.String `tfsdk:"code"`
	URL                 types.String `tfsdk:"url"`
	Type                types.Int64  `tfsdk:"type"`
	ChannelID           types.String `tfsdk:"channel_id"`
	GuildID             types.String `tfsdk:"guild_id"`
	InviterID           types.String `tfsdk:"inviter_id"`
	TargetType          types.Int64  `tfsdk:"target_type"`
	TargetUserID        types.String `tfsdk:"target_user_id"`
	TargetApplicationID types.String `tfsdk:"target_application_id"`
	TargetChannelID     types.String `tfsdk:"target_channel_id"`
	TargetMessageID     types.String `tfsdk:"target_message_id"`
	Flags               types.Int64  `tfsdk:"flags"`
	RoleIDs             types.Set    `tfsdk:"role_ids"`
	Uses                types.Int64  `tfsdk:"uses"`
	MaxUses             types.Int64  `tfsdk:"max_uses"`
	MaxAge              types.Int64  `tfsdk:"max_age"`
	Temporary           types.Bool   `tfsdk:"temporary"`
	CreatedAt           types.String `tfsdk:"created_at"`
	ExpiresAt           types.String `tfsdk:"expires_at"`
}

func inviteAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"code":                  schema.StringAttribute{MarkdownDescription: "Invite code.", Computed: true},
		"url":                   schema.StringAttribute{MarkdownDescription: "Full invite URL.", Computed: true},
		"type":                  schema.Int64Attribute{MarkdownDescription: "Invite type (0 guild, 1 group DM, 2 friend).", Computed: true},
		"channel_id":            schema.StringAttribute{MarkdownDescription: "Snowflake ID of the channel the invite points to, if present.", Computed: true},
		"guild_id":              schema.StringAttribute{MarkdownDescription: "Snowflake ID of the guild the invite belongs to, if present.", Computed: true},
		"inviter_id":            schema.StringAttribute{MarkdownDescription: "Snowflake ID of the user who created the invite.", Computed: true},
		"target_type":           schema.Int64Attribute{MarkdownDescription: "Invite target, if present. 1 is a stream, 2 is an embedded application and 3 is a role subscription purchase.", Computed: true},
		"target_user_id":        schema.StringAttribute{MarkdownDescription: "Snowflake ID of the user streaming in the voice channel.", Computed: true},
		"target_application_id": schema.StringAttribute{MarkdownDescription: "Snowflake ID of the embedded application to open.", Computed: true},
		"target_channel_id":     lookupString("Target channel ID reported on a guild invite. Separate from `channel_id`. This [v10 OpenAPI](https://github.com/discord/discord-api-spec#spec-conventions) field is null when absent."),
		"target_message_id":     lookupString("Target message ID reported on a guild invite. This [v10 OpenAPI](https://github.com/discord/discord-api-spec#spec-conventions) field is null when absent."),
		"flags":                 schema.Int64Attribute{MarkdownDescription: "Guild invite flags. Bit 0 marks a guest invite for a voice channel.", Computed: true},
		"role_ids": schema.SetAttribute{
			MarkdownDescription: "Snowflake IDs of roles granted on join. Empty when Discord returns no roles.",
			ElementType:         types.StringType,
			Computed:            true,
		},
		"uses":       schema.Int64Attribute{MarkdownDescription: "Number of uses, or null when metadata is unavailable.", Computed: true},
		"max_uses":   schema.Int64Attribute{MarkdownDescription: "Maximum uses (0 is unlimited), or null when metadata is unavailable.", Computed: true},
		"max_age":    schema.Int64Attribute{MarkdownDescription: "Lifetime in seconds (0 never expires), or null when metadata is unavailable.", Computed: true},
		"temporary":  schema.BoolAttribute{MarkdownDescription: "Whether membership is temporary, or null when metadata is unavailable.", Computed: true},
		"created_at": schema.StringAttribute{MarkdownDescription: "ISO 8601 creation timestamp, or null when metadata is unavailable.", Computed: true},
		"expires_at": schema.StringAttribute{MarkdownDescription: "ISO 8601 expiration timestamp, or null if absent or permanent.", Computed: true},
	}
}

// Keep preview-only fields out of invite creation and metadata refresh.
// A type change here must not hide an otherwise valid invite code.
type inviteLookup struct {
	inviteWire
	TargetChannelID *string `json:"target_channel_id"`
	TargetMessageID *string `json:"target_message_id"`
}

func (inv inviteLookup) details(ctx context.Context) (inviteDetails, error) {
	roles, err := inv.roleIDs(ctx)
	if err != nil {
		return inviteDetails{}, err
	}
	return inviteDetails{
		Code:                types.StringValue(inv.Code),
		URL:                 inviteURL(inv.Code),
		Type:                types.Int64PointerValue(inv.Type),
		ChannelID:           inv.Channel.id(),
		GuildID:             inv.guildID(),
		InviterID:           inv.Inviter.id(),
		TargetType:          types.Int64PointerValue(inv.TargetType),
		TargetUserID:        inv.TargetUser.id(),
		TargetApplicationID: inv.TargetApplication.id(),
		TargetChannelID:     types.StringPointerValue(inv.TargetChannelID),
		TargetMessageID:     types.StringPointerValue(inv.TargetMessageID),
		Flags:               types.Int64PointerValue(inv.Flags),
		RoleIDs:             roles,
		Uses:                types.Int64PointerValue(inv.Uses),
		MaxUses:             types.Int64PointerValue(inv.MaxUses),
		MaxAge:              types.Int64PointerValue(inv.MaxAge),
		Temporary:           types.BoolPointerValue(inv.Temporary),
		CreatedAt:           types.StringPointerValue(inv.CreatedAt),
		ExpiresAt:           types.StringPointerValue(inv.ExpiresAt),
	}, nil
}

func (d *invitesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + d.suffix
}

func (d *invitesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: d.description,
		Attributes: map[string]schema.Attribute{
			d.idAttribute: schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the " + strings.TrimSuffix(d.idAttribute, "_id") + ".",
				Required:            true,
				Validators:          []validator.String{inviteSnowflakeValidator},
			},
			"invites": schema.ListNestedAttribute{
				MarkdownDescription: "Invites sorted by code. Missing metadata is returned as null.",
				Computed:            true,
				NestedObject:        schema.NestedAttributeObject{Attributes: inviteAttributes()},
			},
		},
	}
}

func (d *invitesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(d.idAttribute), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var invites []*inviteLookup
	if err := d.client.Get(ctx, d.collection+id.ValueString()+"/invites", &invites); err != nil {
		resp.Diagnostics.AddError("Unable to list Discord invites", err.Error())
		return
	}
	items := make([]inviteDetails, 0, len(invites))
	for _, inv := range invites {
		if inv == nil {
			continue
		}
		item, err := inv.details(ctx)
		if err != nil {
			resp.Diagnostics.AddError("Unable to read Discord invite", err.Error())
			return
		}
		if d.idAttribute == "server_id" && item.GuildID.IsNull() {
			item.GuildID = id
		}
		if d.idAttribute == "channel_id" && item.ChannelID.IsNull() {
			item.ChannelID = id
		}
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b inviteDetails) int { return strings.Compare(a.Code.ValueString(), b.Code.ValueString()) })
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(d.idAttribute), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("invites"), items)...)
}

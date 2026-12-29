package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSourceWithConfigure = (*applicationEmojiDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*applicationEmojisDataSource)(nil)
)

// NewApplicationEmojiDataSource reads one application-owned emoji.
func NewApplicationEmojiDataSource() datasource.DataSource { return &applicationEmojiDataSource{} }

// NewApplicationEmojisDataSource lists all application-owned emojis.
func NewApplicationEmojisDataSource() datasource.DataSource { return &applicationEmojisDataSource{} }

type applicationEmojiDataSource struct{ applicationDataSourceClient }
type applicationEmojisDataSource struct{ applicationDataSourceClient }

type applicationEmojiFields struct {
	Name          types.String `tfsdk:"name"`
	Roles         types.Set    `tfsdk:"roles"`
	Animated      types.Bool   `tfsdk:"animated"`
	Available     types.Bool   `tfsdk:"available"`
	Managed       types.Bool   `tfsdk:"managed"`
	RequireColons types.Bool   `tfsdk:"require_colons"`
	UserID        types.String `tfsdk:"user_id"`
}

func (a applicationEmojiAttributes) fields(ctx context.Context) (applicationEmojiFields, error) {
	roles, d := types.SetValueFrom(ctx, types.StringType, append([]string{}, a.Roles...))
	if d.HasError() {
		return applicationEmojiFields{}, fmt.Errorf("building application emoji role set: %v", d.Errors())
	}
	fields := applicationEmojiFields{
		Name: types.StringValue(a.Name), Roles: roles, Animated: types.BoolValue(a.Animated),
		Available: types.BoolValue(a.Available), Managed: types.BoolValue(a.Managed), RequireColons: types.BoolValue(a.RequireColons),
	}
	if a.User != nil {
		fields.UserID = types.StringValue(a.User.ID)
	}
	return fields, nil
}

func applicationEmojiDataAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"name":           schema.StringAttribute{MarkdownDescription: "Emoji name.", Computed: true},
		"animated":       schema.BoolAttribute{MarkdownDescription: "Whether this is an animated emoji.", Computed: true},
		"available":      schema.BoolAttribute{MarkdownDescription: "Whether this emoji is available for use.", Computed: true},
		"managed":        schema.BoolAttribute{MarkdownDescription: "Whether an integration manages this emoji.", Computed: true},
		"roles":          schema.SetAttribute{MarkdownDescription: "Role IDs returned by Discord.", Computed: true, ElementType: types.StringType},
		"require_colons": schema.BoolAttribute{MarkdownDescription: "Whether the emoji must be surrounded by colons.", Computed: true},
		"user_id":        schema.StringAttribute{MarkdownDescription: "Snowflake ID of the user who created the emoji, when returned.", Computed: true},
	}
}

func (d *applicationEmojiDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_emoji"
}

func (d *applicationEmojiDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := applicationEmojiDataAttributes()
	attrs["application_id"] = lookupID("application")
	attrs["emoji_id"] = lookupID("emoji")
	resp.Schema = schema.Schema{MarkdownDescription: "Reads an [application emoji](https://docs.discord.com/developers/resources/emoji#get-application-emoji) by ID.", Attributes: attrs}
}

func (d *applicationEmojiDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data struct {
		ApplicationID types.String `tfsdk:"application_id"`
		EmojiID       types.String `tfsdk:"emoji_id"`
		applicationEmojiFields
	}
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var a applicationEmojiAttributes
	if err := d.client.Get(ctx, "/applications/"+data.ApplicationID.ValueString()+"/emojis/"+data.EmojiID.ValueString(), &a); err != nil {
		resp.Diagnostics.AddError("Unable to read Discord application emoji", err.Error())
		return
	}
	fields, err := a.fields(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to decode Discord application emoji", err.Error())
		return
	}
	data.applicationEmojiFields = fields
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (d *applicationEmojisDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_emojis"
}

func (d *applicationEmojisDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := applicationEmojiDataAttributes()
	attrs["id"] = schema.StringAttribute{MarkdownDescription: "Snowflake ID of the emoji.", Computed: true}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists all [emojis owned by the application](https://docs.discord.com/developers/resources/emoji#list-application-emojis).",
		Attributes: map[string]schema.Attribute{
			"application_id": lookupID("application"),
			"emojis":         schema.ListNestedAttribute{MarkdownDescription: "Application emojis.", Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: attrs}},
		},
	}
}

func (d *applicationEmojisDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data struct {
		ApplicationID types.String `tfsdk:"application_id"`
		Emojis        types.List   `tfsdk:"emojis"`
	}
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// List Application Emojis wraps its array in an items object.
	var result struct {
		Items []applicationEmojiAttributes `json:"items"`
	}
	if err := d.client.Get(ctx, "/applications/"+data.ApplicationID.ValueString()+"/emojis", &result); err != nil {
		resp.Diagnostics.AddError("Unable to read Discord application emojis", err.Error())
		return
	}
	type entry struct {
		ID types.String `tfsdk:"id"`
		applicationEmojiFields
	}
	entries := make([]entry, 0, len(result.Items))
	for _, a := range result.Items {
		fields, err := a.fields(ctx)
		if err != nil {
			resp.Diagnostics.AddError("Unable to decode Discord application emoji", err.Error())
			return
		}
		entries = append(entries, entry{ID: types.StringValue(a.ID), applicationEmojiFields: fields})
	}
	list, diags := types.ListValueFrom(ctx, data.Emojis.ElementType(ctx), entries)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.Emojis = list
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSourceWithConfigure = (*applicationCommandDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*applicationCommandsDataSource)(nil)
)

// NewApplicationCommandDataSource returns a new discord_application_command data source.
func NewApplicationCommandDataSource() datasource.DataSource { return &applicationCommandDataSource{} }

// NewApplicationCommandsDataSource lists global or guild-scoped application commands.
func NewApplicationCommandsDataSource() datasource.DataSource {
	return &applicationCommandsDataSource{}
}

type applicationCommandDataSource struct{ applicationDataSourceClient }
type applicationCommandsDataSource struct{ applicationDataSourceClient }

type applicationCommandDataSourceModel struct {
	ApplicationID types.String `tfsdk:"application_id"`
	GuildID       types.String `tfsdk:"guild_id"`
	CommandID     types.String `tfsdk:"command_id"`
	applicationCommandFields
}

func (a applicationCommandWire) fields(ctx context.Context, diags *diag.Diagnostics) applicationCommandFields {
	var fields applicationCommandFields
	fields.refresh(ctx, a, diags)
	fields.OptionsJSON = types.StringValue("[]")
	if len(a.Options) > 0 && string(a.Options) != "null" {
		fields.OptionsJSON = types.StringValue(string(a.Options))
	}
	return fields
}

func applicationCommandScopeAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"application_id": lookupID("application"),
		"guild_id":       schema.StringAttribute{MarkdownDescription: "Guild ID. Omit or set to an empty string for global commands.", Optional: true, Validators: []validator.String{applicationCommandGuildValidator{}}},
	}
}

func applicationCommandDataAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"name":                       schema.StringAttribute{MarkdownDescription: "Command name.", Computed: true},
		"description":                schema.StringAttribute{MarkdownDescription: "Command description.", Computed: true},
		"type":                       schema.Int64Attribute{MarkdownDescription: "Command type (`1` chat input, `2` user, `3` message, `4` primary entry point).", Computed: true},
		"version":                    schema.StringAttribute{MarkdownDescription: "Snowflake version assigned to the command.", Computed: true},
		"handler":                    schema.Int64Attribute{MarkdownDescription: "Primary entry point handler (`1` app, `2` Discord).", Computed: true},
		"default_member_permissions": schema.StringAttribute{MarkdownDescription: "Default permission bitfield as a decimal string.", Computed: true},
		"dm_permission":              schema.BoolAttribute{MarkdownDescription: "Legacy DM visibility when returned by Discord. Prefer `contexts`.", Computed: true},
		"nsfw":                       schema.BoolAttribute{MarkdownDescription: "Whether this is an age-restricted command.", Computed: true},
		"contexts":                   schema.SetAttribute{MarkdownDescription: "Interaction contexts (`0` guild, `1` bot DM, `2` private channel).", ElementType: types.Int64Type, Computed: true},
		"integration_types":          schema.SetAttribute{MarkdownDescription: "Installation contexts (`0` guild, `1` user).", ElementType: types.Int64Type, Computed: true},
		"name_localizations":         schema.MapAttribute{MarkdownDescription: "Command names by locale.", ElementType: types.StringType, Computed: true},
		"description_localizations":  schema.MapAttribute{MarkdownDescription: "Command descriptions by locale.", ElementType: types.StringType, Computed: true},
		"options_json":               schema.StringAttribute{MarkdownDescription: "Command options returned by Discord as a JSON array, or `[]` when absent.", Computed: true},
	}
}

func (d *applicationCommandDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_command"
}

func (d *applicationCommandDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := applicationCommandScopeAttributes()
	attrs["command_id"] = lookupID("command")
	for name, attribute := range applicationCommandDataAttributes() {
		attrs[name] = attribute
	}
	resp.Schema = schema.Schema{MarkdownDescription: "Reads a global or guild-scoped [application command](https://docs.discord.com/developers/interactions/application-commands) by ID.", Attributes: attrs}
}

func (d *applicationCommandDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data applicationCommandDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var a applicationCommandWire
	if err := d.client.Get(ctx, applicationCommandsPath(data.ApplicationID, data.GuildID)+"/"+data.CommandID.ValueString(), &a); err != nil {
		resp.Diagnostics.AddError("Unable to read Discord application command", err.Error())
		return
	}
	data.applicationCommandFields = a.fields(ctx, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

func (d *applicationCommandsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_commands"
}

func (d *applicationCommandsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := applicationCommandScopeAttributes()
	nested := applicationCommandDataAttributes()
	nested["id"] = schema.StringAttribute{MarkdownDescription: "Snowflake ID of the command.", Computed: true}
	attrs["commands"] = schema.ListNestedAttribute{
		MarkdownDescription: "Commands in the requested scope, including their full localization dictionaries.",
		Computed:            true, NestedObject: schema.NestedAttributeObject{Attributes: nested},
	}
	resp.Schema = schema.Schema{MarkdownDescription: "Lists [application commands](https://docs.discord.com/developers/interactions/application-commands) in one guild or the global scope.", Attributes: attrs}
}

func (d *applicationCommandsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data struct {
		ApplicationID types.String `tfsdk:"application_id"`
		GuildID       types.String `tfsdk:"guild_id"`
		Commands      types.List   `tfsdk:"commands"`
	}
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var commands []applicationCommandWire
	if err := d.client.Get(ctx, applicationCommandsPath(data.ApplicationID, data.GuildID)+"?with_localizations=true", &commands); err != nil {
		resp.Diagnostics.AddError("Unable to read Discord application commands", err.Error())
		return
	}
	type entry struct {
		ID types.String `tfsdk:"id"`
		applicationCommandFields
	}
	entries := make([]entry, 0, len(commands))
	for _, a := range commands {
		entries = append(entries, entry{ID: types.StringValue(a.ID), applicationCommandFields: a.fields(ctx, &resp.Diagnostics)})
	}
	list, diags := types.ListValueFrom(ctx, data.Commands.ElementType(ctx), entries)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.Commands = list
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

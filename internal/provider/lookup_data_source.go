package provider

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// Small GET-only data sources share configuration and state handling. Each
// lookup defines its own schema and decodes only the documented response fields.
type lookupDataSource struct {
	name        string
	description string
	attributes  map[string]schema.Attribute
	read        func(context.Context, *client.Client, lookupFields) error
	// Lookups with partial results can report warnings without losing the other fields.
	readWithDiagnostics func(context.Context, *client.Client, lookupFields, *diag.Diagnostics) error
	client              *client.Client
}

type lookupFields map[string]attr.Value

func (v lookupFields) text(name string) string { return v[name].(types.String).ValueString() }

func (d *lookupDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.name
}

func (d *lookupDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: d.description, Attributes: d.attributes}
}

func (d *lookupDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *lookupDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config types.Object
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fields := lookupFields(config.Attributes())
	var err error
	if d.readWithDiagnostics != nil {
		err = d.readWithDiagnostics(ctx, d.client, fields, &resp.Diagnostics)
	} else {
		err = d.read(ctx, d.client, fields)
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read discord_"+d.name, err.Error())
		return
	}
	state, diags := types.ObjectValue(config.AttributeTypes(ctx), fields)
	resp.Diagnostics.Append(diags...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
}

func lookupID(what string) schema.StringAttribute {
	return schema.StringAttribute{Required: true, MarkdownDescription: "Snowflake ID of the " + what + ".", Validators: []validator.String{snowflakeValidator{}}}
}

// Escape opaque identifiers separately with url.PathEscape when building routes.
func validOpaqueSegment(id string) bool {
	return id != "" && id != "." && id != ".." && strings.IndexFunc(id, unicode.IsControl) < 0
}

func validSnowflake(id string) bool {
	n, err := strconv.ParseUint(id, 10, 64)
	return err == nil && n != 0 && strconv.FormatUint(n, 10) == id
}

type snowflakeValidator struct{ allowMe bool }

func (v snowflakeValidator) Description(context.Context) string {
	if v.allowMe {
		return "A non-zero decimal Discord user ID or @me for the current bot."
	}
	return "A non-zero decimal Discord snowflake ID."
}
func (v snowflakeValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (v snowflakeValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if v.allowMe && req.ConfigValue.ValueString() == "@me" {
		return
	}
	if known(req.ConfigValue) && !validSnowflake(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Discord ID", v.Description(ctx))
	}
}

// lookupList builds a list using the schema's actual element types. Returning
// diagnostics here catches a missing column before a partial result reaches state.
func lookupList[T any](columns map[string]schema.Attribute, items []T, flatten func(T) lookupFields) (types.List, error) {
	objectType := types.ObjectType{AttrTypes: make(map[string]attr.Type, len(columns))}
	for key, column := range columns {
		objectType.AttrTypes[key] = column.GetType()
	}
	rows := make([]attr.Value, 0, len(items))
	for i, item := range items {
		row, diags := types.ObjectValue(objectType.AttrTypes, flatten(item))
		if diags.HasError() {
			return types.List{}, fmt.Errorf("decoding element %d: %v", i, diags.Errors())
		}
		rows = append(rows, row)
	}
	return types.ListValueMust(objectType, rows), nil
}

func lookupRows(description string, columns map[string]schema.Attribute) schema.ListNestedAttribute {
	return schema.ListNestedAttribute{Computed: true, MarkdownDescription: description, NestedObject: schema.NestedAttributeObject{Attributes: columns}}
}

func lookupString(description string) schema.StringAttribute {
	return schema.StringAttribute{Computed: true, MarkdownDescription: description}
}

func lookupInt(description string) schema.Int64Attribute {
	return schema.Int64Attribute{Computed: true, MarkdownDescription: description}
}

func lookupBool(description string) schema.BoolAttribute {
	return schema.BoolAttribute{Computed: true, MarkdownDescription: description}
}

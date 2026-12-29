package provider

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

var (
	_ resource.ResourceWithConfigure      = (*applicationRoleConnectionMetadataResource)(nil)
	_ resource.ResourceWithValidateConfig = (*applicationRoleConnectionMetadataResource)(nil)
	_ resource.ResourceWithImportState    = (*applicationRoleConnectionMetadataResource)(nil)
)

var applicationMetadataKey = regexp.MustCompile("^[a-z0-9_]{1,50}$")

// NewApplicationRoleConnectionMetadataResource manages an application's linked role criteria.
func NewApplicationRoleConnectionMetadataResource() resource.Resource {
	return &applicationRoleConnectionMetadataResource{}
}

type applicationRoleConnectionMetadataResource struct{ resourceClient }

type applicationMetadataModel struct {
	ApplicationID types.String `tfsdk:"application_id"`
	ID            types.String `tfsdk:"id"`
	Records       types.List   `tfsdk:"records"`
}

type applicationMetadataRecord struct {
	Key                      types.String `tfsdk:"key"`
	Type                     types.Int64  `tfsdk:"type"`
	Name                     types.String `tfsdk:"name"`
	NameLocalizations        types.Map    `tfsdk:"name_localizations"`
	Description              types.String `tfsdk:"description"`
	DescriptionLocalizations types.Map    `tfsdk:"description_localizations"`
}

// The PUT owns the full list. Both localization maps are nullable in
// ApplicationRoleConnectionsMetadataItemRequest. Send explicit null when
// omitted so removing translations also works with a merging implementation.
type applicationMetadataWire struct {
	Key                      string            `json:"key"`
	Type                     int64             `json:"type"`
	Name                     string            `json:"name"`
	NameLocalizations        map[string]string `json:"name_localizations"`
	Description              string            `json:"description"`
	DescriptionLocalizations map[string]string `json:"description_localizations"`
}

func (m applicationMetadataModel) endpoint() string {
	return "/applications/" + m.ApplicationID.ValueString() + "/role-connections/metadata"
}

func (r *applicationRoleConnectionMetadataResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_role_connection_metadata"
}

func applicationMetadataRecords(managed bool) schema.ListNestedAttribute {
	comparison := schema.Int64Attribute{
		MarkdownDescription: "Comparison type. Integers use `1` (≤), `2` (≥), `3` (=), `4` (≠). Dates use `5` (≤) or `6` (≥) relative to a number of days ago. Booleans use `7` (=) or `8` (≠).",
		Required:            managed,
		Computed:            !managed,
	}
	if managed {
		comparison.Validators = []validator.Int64{int64Between(1, 8)}
	}
	description := "All linked role metadata records for the application (up to five)."
	if managed {
		description += " Records are matched by key and kept in the configured order. Omitted translations are cleared."
	}
	return schema.ListNestedAttribute{
		MarkdownDescription: description,
		Required:            managed,
		Computed:            !managed,
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"key":                       schema.StringAttribute{MarkdownDescription: "Unique metadata key (1–50 lowercase ASCII letters, digits or underscores).", Required: managed, Computed: !managed},
			"type":                      comparison,
			"name":                      schema.StringAttribute{MarkdownDescription: "Criterion name (1–100 characters).", Required: managed, Computed: !managed},
			"description":               schema.StringAttribute{MarkdownDescription: "Criterion description (1–200 characters).", Required: managed, Computed: !managed},
			"name_localizations":        schema.MapAttribute{MarkdownDescription: "Localized names indexed by Discord locale.", ElementType: types.StringType, Optional: managed, Computed: !managed},
			"description_localizations": schema.MapAttribute{MarkdownDescription: "Localized descriptions indexed by Discord locale.", ElementType: types.StringType, Optional: managed, Computed: !managed},
		}},
	}
}

func (r *applicationRoleConnectionMetadataResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages all [linked role metadata](https://docs.discord.com/developers/resources/application-role-connection-metadata) for one application. Each apply replaces the entire list, and destroy clears it. Use one resource per application and import by application ID. Configure `role_connections_verification_url` on the application to offer verification. Per-user values require a separate OAuth2 flow.",
		Attributes: map[string]schema.Attribute{
			"application_id": schema.StringAttribute{Validators: []validator.String{snowflakeValidator{}}, MarkdownDescription: "Snowflake ID of the application.", Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"id":             schema.StringAttribute{MarkdownDescription: "Application ID.", Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"records":        applicationMetadataRecords(true),
		},
	}
}

func (r *applicationRoleConnectionMetadataResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data applicationMetadataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateApplicationMetadata(ctx, data.Records, &resp.Diagnostics)
}

func validateApplicationMetadata(ctx context.Context, records types.List, diags *diag.Diagnostics) {
	root := path.Root("records")
	if len(records.Elements()) > 5 {
		diags.AddAttributeError(root, "Too many metadata records", "An application can have at most five linked role metadata records.")
	}
	seen := map[string]bool{}
	for i, element := range records.Elements() {
		p := root.AtListIndex(i)
		if element.IsUnknown() {
			continue
		}
		if element.IsNull() {
			diags.AddAttributeError(p, "Invalid metadata record", "Each record must be an object.")
			continue
		}
		var record applicationMetadataRecord
		d := element.(types.Object).As(ctx, &record, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			continue
		}
		if known(record.Key) {
			key := record.Key.ValueString()
			switch {
			case !applicationMetadataKey.MatchString(key):
				diags.AddAttributeError(p.AtName("key"), "Invalid metadata key", "Use 1–50 lowercase ASCII letters, digits or underscores.")
			case seen[key]:
				diags.AddAttributeError(p.AtName("key"), "Duplicate metadata key", fmt.Sprintf("The key %q already appears in this application.", key))
			}
			seen[key] = true
		}
		checkStringLength(diags, p.AtName("name"), record.Name, 1, 100)
		checkStringLength(diags, p.AtName("description"), record.Description, 1, 200)
		checkApplicationLocalizations(diags, p.AtName("name_localizations"), record.NameLocalizations, 100)
		checkApplicationLocalizations(diags, p.AtName("description_localizations"), record.DescriptionLocalizations, 200)
	}
}

func (m *applicationMetadataModel) setRecords(ctx context.Context, wire []applicationMetadataWire, diags *diag.Diagnostics) {
	var prior []applicationMetadataRecord
	if known(m.Records) {
		diags.Append(m.Records.ElementsAs(ctx, &prior, false)...)
		if diags.HasError() {
			return
		}
	}
	// Discord identifies criteria by key and does not guarantee response
	// order. Keep known keys in plan/state order while retaining every new
	// key in the response. Imports and data sources start with API order.
	position := make(map[string]int, len(prior))
	for i, entry := range prior {
		position[entry.Key.ValueString()] = i
	}
	rank := func(key string) int {
		if index, ok := position[key]; ok {
			return index
		}
		return len(prior)
	}
	slices.SortStableFunc(wire, func(a, b applicationMetadataWire) int {
		return cmp.Compare(rank(a.Key), rank(b.Key))
	})
	records := make([]applicationMetadataRecord, 0, len(wire))
	for _, a := range wire {
		var old applicationMetadataRecord
		if index, ok := position[a.Key]; ok {
			old = prior[index]
		}
		records = append(records, applicationMetadataRecord{
			Key: types.StringValue(a.Key), Type: types.Int64Value(a.Type),
			Name: types.StringValue(a.Name), Description: types.StringValue(a.Description),
			NameLocalizations:        applicationLocalizations(ctx, old.NameLocalizations, a.NameLocalizations, diags),
			DescriptionLocalizations: applicationLocalizations(ctx, old.DescriptionLocalizations, a.DescriptionLocalizations, diags),
		})
	}
	value, d := types.ListValueFrom(ctx, applicationMetadataRecords(false).NestedObject.Type(), records)
	diags.Append(d...)
	m.Records = value
	m.ID = m.ApplicationID
}

func (r *applicationRoleConnectionMetadataResource) apply(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var data applicationMetadataModel
	diags.Append(plan.Get(ctx, &data)...)
	if diags.HasError() {
		return
	}
	validateApplicationMetadata(ctx, data.Records, diags)
	var records []applicationMetadataRecord
	diags.Append(data.Records.ElementsAs(ctx, &records, false)...)
	if diags.HasError() {
		return
	}
	body := make([]applicationMetadataWire, 0, len(records))
	for _, record := range records {
		item := applicationMetadataWire{
			Key: record.Key.ValueString(), Type: record.Type.ValueInt64(),
			Name: record.Name.ValueString(), Description: record.Description.ValueString(),
		}
		if !record.NameLocalizations.IsNull() {
			diags.Append(record.NameLocalizations.ElementsAs(ctx, &item.NameLocalizations, false)...)
		}
		if !record.DescriptionLocalizations.IsNull() {
			diags.Append(record.DescriptionLocalizations.ElementsAs(ctx, &item.DescriptionLocalizations, false)...)
		}
		body = append(body, item)
	}
	if diags.HasError() {
		return
	}
	var updated []applicationMetadataWire
	if err := r.client.Write(ctx, "PUT", data.endpoint(), body, &updated); err != nil {
		diags.AddError("Unable to update Discord application role connection metadata", err.Error())
		return
	}
	data.setRecords(ctx, updated, diags)
	if !diags.HasError() {
		diags.Append(state.Set(ctx, &data)...)
	}
}

func (r *applicationRoleConnectionMetadataResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *applicationRoleConnectionMetadataResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *applicationRoleConnectionMetadataResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data applicationMetadataModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var records []applicationMetadataWire
	if err := r.client.Get(ctx, data.endpoint(), &records); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord application role connection metadata", err.Error())
		return
	}
	data.setRecords(ctx, records, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

func (r *applicationRoleConnectionMetadataResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data applicationMetadataModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Write(ctx, "PUT", data.endpoint(), []applicationMetadataWire{}, nil); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Unable to clear Discord application role connection metadata", err.Error())
	}
}

func (r *applicationRoleConnectionMetadataResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !validSnowflake(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected the application's snowflake ID.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("application_id"), req, resp)
}

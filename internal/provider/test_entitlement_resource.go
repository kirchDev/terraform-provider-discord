package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type testEntitlementResource struct{ resourceClient }

type testEntitlementModel struct {
	ID            types.String `tfsdk:"id"`
	ApplicationID types.String `tfsdk:"application_id"`
	SKU           types.String `tfsdk:"sku_id"`
	OwnerID       types.String `tfsdk:"owner_id"`
	OwnerType     types.Int64  `tfsdk:"owner_type"`
	Type          types.Int64  `tfsdk:"type"`
}

func NewTestEntitlementResource() resource.Resource { return &testEntitlementResource{} }

func (r *testEntitlementResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_test_entitlement"
}

func (r *testEntitlementResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Grants a [test entitlement](https://docs.discord.com/developers/resources/entitlement#create-test-entitlement) for an application subscription. **This grants real access to premium features until destroyed.** A guild grant covers everyone in that guild. Use a dedicated test owner. Changing any input replaces the grant. Keep the original application provider configured until deletion. An existing grant can conflict with `create_before_destroy`.\n\nOnly the grant created by this resource can be deleted. Discord does not identify test grants in reads, so import is unsupported. Preserve the private Terraform state. The provider never adopts, consumes or purchases an entitlement.",
		Attributes: map[string]schema.Attribute{
			"id":             schema.StringAttribute{Computed: true, MarkdownDescription: "Entitlement ID returned by the test grant request."},
			"application_id": resourceID("current bot's application"),
			"sku_id":         resourceID("subscription SKU (type 5, with a matching owner flag)"),
			"owner_id":       resourceID("test guild or test user"),
			"owner_type":     schema.Int64Attribute{Required: true, MarkdownDescription: "Owner type (1 guild, 2 user).", Validators: []validator.Int64{int64OneOf(1, 2)}, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
			"type":           schema.Int64Attribute{Computed: true, MarkdownDescription: "Entitlement type observed for the new grant. This value alone cannot identify a test grant."},
		},
	}
}

func (r *testEntitlementResource) checkBot(ctx context.Context, m testEntitlementModel) error {
	_, err := currentApplicationID(ctx, r.client, m.ApplicationID)
	return err
}

func (r *testEntitlementResource) checkSKU(ctx context.Context, m testEntitlementModel) error {
	items, err := applicationSKUs(ctx, r.client, m.ApplicationID.ValueString())
	if err != nil {
		return err
	}
	flag := int64(skuGuildSubscription)
	if m.OwnerType.ValueInt64() == 2 {
		flag = skuUserSubscription
	}
	for _, item := range items {
		if item.ID == m.SKU.ValueString() {
			if item.Type != skuSubscription || item.Flags&flag == 0 {
				return fmt.Errorf("expected a type 5 subscription SKU for the selected owner type")
			}
			return nil
		}
	}
	return fmt.Errorf("subscription SKU does not belong to this application")
}

// Missing dates and an entitlement type do not prove that a purchase was a
// test grant. Keep a second copy of the precise POST scope in private state.
// This detects accidental reassignment. It is not a tamper-proof signature.
const testGrantKey = "test_grant_v1"

type testGrantIdentity struct {
	ID            string `json:"id"`
	ApplicationID string `json:"application_id"`
	SKU           string `json:"sku_id"`
	OwnerID       string `json:"owner_id"`
	OwnerType     int64  `json:"owner_type"`
	Type          int64  `json:"type"`
	Pending       bool   `json:"pending"`
}

func (m testEntitlementModel) identity(pending bool) testGrantIdentity {
	return testGrantIdentity{ID: m.ID.ValueString(), ApplicationID: m.ApplicationID.ValueString(), SKU: m.SKU.ValueString(), OwnerID: m.OwnerID.ValueString(), OwnerType: m.OwnerType.ValueInt64(), Type: m.Type.ValueInt64(), Pending: pending}
}

func (m testEntitlementModel) binding(pending bool) []byte {
	// Only JSON primitives with known field types are encoded.
	data, _ := json.Marshal(m.identity(pending))
	return data
}

func (m testEntitlementModel) verifyBinding(data []byte) (bool, error) {
	var stored testGrantIdentity
	if json.Unmarshal(data, &stored) != nil || stored != m.identity(stored.Pending) || !validSnowflakes(stored.ID, stored.ApplicationID, stored.SKU, stored.OwnerID) || (stored.OwnerType != 1 && stored.OwnerType != 2) || (!stored.Pending && stored.Type == 0) {
		return false, fmt.Errorf("private state does not match the test grant created by this resource. Restore the original state before continuing")
	}
	return stored.Pending, nil
}

func (m testEntitlementModel) path() string {
	return entitlementsPath(m.ApplicationID.ValueString()) + "/" + m.ID.ValueString()
}

// The POST returns a partial object. Check every supplied field immediately
// and require the complete identity from the targeted GET before deletion.
func (m testEntitlementModel) check(e entitlementWire, partial bool) error {
	if e.ID != m.ID.ValueString() || ((!partial || e.ApplicationID != "") && e.ApplicationID != m.ApplicationID.ValueString()) || ((!partial || e.SKU != "") && e.SKU != m.SKU.ValueString()) {
		return fmt.Errorf("entitlement ID, application or SKU does not match the test grant")
	}
	if e.Type == 4 || e.SubscriptionID != nil || e.Start != nil || e.End != nil || e.Consumed != nil && *e.Consumed {
		return fmt.Errorf("refusing to manage a purchase, dated subscription or consumed entitlement as a test grant")
	}
	if !partial && (e.Type <= 0 || e.Deleted == nil) {
		return fmt.Errorf("incomplete test entitlement response")
	}
	if known(m.Type) && e.Type != m.Type.ValueInt64() {
		return fmt.Errorf("entitlement type differs from the original test grant")
	}
	// A guild grant can include a user_id pointing to the application.
	owner := e.GuildID
	if m.OwnerType.ValueInt64() == 2 {
		if e.GuildID != nil {
			return fmt.Errorf("unexpected guild on a user test grant")
		}
		owner = e.UserID
	}
	if owner == nil && !partial || owner != nil && *owner != m.OwnerID.ValueString() {
		return fmt.Errorf("entitlement owner does not match the test grant")
	}
	return nil
}

func missingEntitlement(err error) bool {
	var api *client.APIError
	return errors.As(err, &api) && api.StatusCode == http.StatusNotFound && api.Code == 10029
}

func (r *testEntitlementResource) get(ctx context.Context, m testEntitlementModel, pending bool) (entitlementWire, bool, error) {
	for attempt := 0; ; attempt++ {
		var e entitlementWire
		err := r.client.Get(ctx, m.path(), &e)
		if missingEntitlement(err) {
			if !pending {
				return e, false, nil
			}
			if attempt >= 2 {
				return e, false, fmt.Errorf("the new grant is still unconfirmed. The POST ID was retained. Check this grant before retrying")
			}
			select {
			case <-ctx.Done():
				return e, false, ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 200 * time.Millisecond):
				continue
			}
		}
		if err != nil {
			return e, false, err
		}
		if err = m.check(e, false); err != nil {
			return e, false, err
		}
		return e, !*e.Deleted, nil
	}
}

func (r *testEntitlementResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m testEntitlementModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.checkBot(ctx, m); err != nil {
		resp.Diagnostics.AddError("Cannot verify test application", err.Error())
		return
	}
	if err := r.checkSKU(ctx, m); err != nil {
		resp.Diagnostics.AddError("Cannot verify test SKU", err.Error())
		return
	}
	body := map[string]any{"sku_id": m.SKU.ValueString(), "owner_id": m.OwnerID.ValueString(), "owner_type": m.OwnerType.ValueInt64()}
	var e entitlementWire
	if err := r.client.Write(ctx, http.MethodPost, entitlementsPath(m.ApplicationID.ValueString()), body, &e); err != nil {
		var api *client.APIError
		if errors.As(err, &api) && api.Code == 40074 {
			resp.Diagnostics.AddError("Entitlement already granted", "Discord rejected the duplicate grant (40074). Existing entitlements cannot be adopted.")
			return
		}
		resp.Diagnostics.AddError("Cannot create test entitlement", err.Error()+". Verify whether Discord granted access before retrying.")
		return
	}
	if !validSnowflake(e.ID) {
		resp.Diagnostics.AddError("Missing test entitlement ID", "The grant may have succeeded. Check Discord before retrying. No existing entitlement will be adopted.")
		return
	}
	m.ID = types.StringValue(e.ID)
	m.Type = types.Int64Null()
	if e.Type != 0 {
		m.Type = types.Int64Value(e.Type)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if err := m.check(e, true); err != nil {
		resp.Diagnostics.AddError("Unexpected test grant response", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, testGrantKey, m.binding(true))...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, exists, err := r.get(ctx, m, true)
	if err != nil {
		resp.Diagnostics.AddError("Cannot confirm test entitlement", err.Error())
		return
	}
	if !exists {
		resp.Diagnostics.AddError("Deleted test entitlement", "Discord returned a deleted entitlement immediately after creation. Inspect the grant before retrying.")
		return
	}
	m.Type = types.Int64Value(current.Type)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, testGrantKey, m.binding(false))...)
}

func (r *testEntitlementResource) verify(ctx context.Context, m testEntitlementModel, data []byte, diags *diag.Diagnostics) (entitlementWire, bool) {
	pending, err := m.verifyBinding(data)
	if err != nil {
		diags.AddError("Unverified test entitlement", err.Error())
		return entitlementWire{}, false
	}
	if err := r.checkBot(ctx, m); err != nil {
		diags.AddError("Cannot verify test application", err.Error())
		return entitlementWire{}, false
	}
	e, exists, err := r.get(ctx, m, pending)
	if err != nil {
		diags.AddError("Cannot verify test entitlement", err.Error())
		return entitlementWire{}, false
	}
	return e, exists
}

func (r *testEntitlementResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m testEntitlementModel
	raw, d := req.Private.GetKey(ctx, testGrantKey)
	resp.Diagnostics.Append(d...)
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	e, exists := r.verify(ctx, m, raw, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !exists {
		resp.State.RemoveResource(ctx)
		return
	}
	m.Type = types.Int64Value(e.Type)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, testGrantKey, m.binding(false))...)
}

func (r *testEntitlementResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Immutable test entitlement", "Replace the grant to change its application, SKU or owner.")
}

func (r *testEntitlementResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m testEntitlementModel
	raw, d := req.Private.GetKey(ctx, testGrantKey)
	resp.Diagnostics.Append(d...)
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, exists := r.verify(ctx, m, raw, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !exists {
		return
	}
	if !known(m.Type) {
		resp.Diagnostics.AddError("Unconfirmed test entitlement", "Refresh the test grant to confirm its type before deletion.")
		return
	}
	if err := r.client.Delete(ctx, m.path()); err != nil && !missingEntitlement(err) {
		var api *client.APIError
		if errors.As(err, &api) && api.Code == 40019 {
			resp.Diagnostics.AddError("Discord refused to delete this entitlement", "Discord only permits deletion of sandbox entitlements (40019). Verify the original grant and state.")
			return
		}
		resp.Diagnostics.AddError("Cannot delete test entitlement", err.Error())
	}
}

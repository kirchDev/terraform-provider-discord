package provider

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type entitlementWire struct {
	ID                string  `json:"id"`
	ApplicationID     string  `json:"application_id"`
	SKU               string  `json:"sku_id"`
	UserID            *string `json:"user_id"`
	GuildID           *string `json:"guild_id"`
	SubscriptionID    *string `json:"subscription_id"`
	Type              int64   `json:"type"`
	Deleted           *bool   `json:"deleted"`
	Consumed          *bool   `json:"consumed"`
	Start             *string `json:"starts_at"`
	End               *string `json:"ends_at"`
	FulfilledAt       *string `json:"fulfilled_at"`
	FulfillmentStatus *int64  `json:"fulfillment_status"`
	ParentID          *string `json:"parent_id"`
}

func entitlementsPath(application string) string {
	return "/applications/" + application + "/entitlements"
}

func entitlementColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": lookupString("Entitlement ID."), "application_id": lookupString("Application ID."), "sku_id": lookupString("SKU ID."),
		"user_id": schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "User ID when available."}, "guild_id": lookupString("Guild ID when applicable."),
		"type": lookupInt("Entitlement type as returned by Discord."), "deleted": lookupBool("Whether it was deleted."), "consumed": lookupBool("Consumption status, when applicable."),
		"starts_at": lookupString("Validity start, when present."), "ends_at": lookupString("Validity end, when present."),
		"subscription_id": lookupString("Associated subscription ID, when present."),
		"parent_id":       lookupString("Parent entitlement ID, when returned."), "fulfilled_at": lookupString("Fulfillment timestamp, when returned."), "fulfillment_status": lookupInt("Fulfillment status code, when returned."),
	}
}

func entitlementValues(e entitlementWire) lookupFields {
	return lookupFields{"id": types.StringValue(e.ID), "application_id": types.StringValue(e.ApplicationID), "sku_id": types.StringValue(e.SKU),
		"user_id": types.StringPointerValue(e.UserID), "guild_id": types.StringPointerValue(e.GuildID),
		"type": types.Int64Value(e.Type), "deleted": types.BoolPointerValue(e.Deleted), "consumed": types.BoolPointerValue(e.Consumed),
		"starts_at": types.StringPointerValue(e.Start), "ends_at": types.StringPointerValue(e.End), "subscription_id": types.StringPointerValue(e.SubscriptionID),
		"parent_id": types.StringPointerValue(e.ParentID), "fulfilled_at": types.StringPointerValue(e.FulfilledAt), "fulfillment_status": types.Int64PointerValue(e.FulfillmentStatus)}
}

func NewApplicationEntitlementDataSource() datasource.DataSource {
	fields := entitlementColumns()
	fields["application_id"] = lookupID("application")
	fields["entitlement_id"] = lookupID("entitlement")
	return &lookupDataSource{name: "application_entitlement", description: "Reads a single [application entitlement](https://docs.discord.com/developers/resources/entitlement#get-entitlement) without consuming it.",
		attributes: fields, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var item entitlementWire
			if err := c.Get(ctx, entitlementsPath(v.text("application_id"))+"/"+v.text("entitlement_id"), &item); err != nil {
				return err
			}
			if item.ID != v.text("entitlement_id") || item.ApplicationID != v.text("application_id") || !validSnowflake(item.SKU) {
				return fmt.Errorf("unexpected entitlement identity")
			}
			maps.Copy(v, entitlementValues(item))
			return nil
		}}
}

func commercialWindow() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"before": optionalLookupID("Return records before this ID."), "after": optionalLookupID("Return records after this ID."),
		"limit":     optionalLookupNumber("Maximum entries in this window, 1–100.", 1, 100),
		"all_pages": schema.BoolAttribute{Optional: true, MarkdownDescription: "Explicitly read all matching records. Omit before, after and limit when enabled. The default is one API page."},
	}
}

func readCommercialWindow[T any](ctx context.Context, c *client.Client, route string, params url.Values, all bool, id func(T) string) ([]T, error) {
	if all {
		if params.Has("before") || params.Has("after") || params.Has("limit") {
			return nil, fmt.Errorf("all_pages conflicts with explicit cursors and limit")
		}
		// Request the oldest page first so subsequent after cursors cover all IDs.
		params.Set("after", "0")
		return listAfter(ctx, c, withQuery(route, params), 100, id)
	}
	var items []T
	if err := c.Get(ctx, withQuery(route, params), &items); err != nil {
		return nil, err
	}
	if items == nil {
		return nil, fmt.Errorf("missing result list")
	}
	return items, nil
}

func NewApplicationEntitlementsDataSource() datasource.DataSource {
	attrs := commercialWindow()
	attrs["application_id"] = lookupID("application")
	attrs["user_id"] = optionalLookupID("Filter by user ID.")
	attrs["guild_id"] = optionalLookupID("Filter by guild ID.")
	attrs["sku_ids"] = schema.SetAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Filter by up to 100 SKU IDs."}
	attrs["exclude_ended"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Exclude expired entitlements. Discord defaults to false."}
	attrs["exclude_deleted"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Exclude deleted entitlements. Discord defaults to true."}
	attrs["only_active"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Request active entitlements only, when supported by the v10 API."}
	rows := lookupRows("Matching entitlements. Protect the state containing user IDs and entitlement details.", entitlementColumns())
	rows.Sensitive = true
	attrs["entitlements"] = rows
	return &lookupDataSource{name: "application_entitlements", description: "Lists [application entitlements](https://docs.discord.com/developers/resources/entitlement#list-entitlements). Discord defaults to 100 records. Reads one page unless `all_pages` is explicitly enabled.",
		attributes: attrs, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			query := queryFields(v, "user_id", "guild_id", "before", "after", "limit", "exclude_ended", "exclude_deleted", "only_active")
			ids, _, err := strSet(ctx, v["sku_ids"].(types.Set))
			if err != nil {
				return err
			}
			if len(ids) > 100 {
				return fmt.Errorf("expected up to 100 SKU IDs")
			}
			for _, id := range ids {
				if !validSnowflake(id) {
					return fmt.Errorf("invalid SKU ID")
				}
			}
			if len(ids) > 0 {
				slices.Sort(ids)
				query.Set("sku_ids", strings.Join(ids, ","))
			}
			items, err := readCommercialWindow(ctx, c, entitlementsPath(v.text("application_id")), query, v["all_pages"].(types.Bool).ValueBool(), func(e entitlementWire) string { return e.ID })
			if err != nil {
				return err
			}
			for _, item := range items {
				if !validSnowflake(item.ID) || !validSnowflake(item.SKU) || item.ApplicationID != v.text("application_id") {
					return fmt.Errorf("unexpected entitlement identity")
				}
			}
			v["entitlements"], err = lookupList(entitlementColumns(), items, entitlementValues)
			return err
		}}
}

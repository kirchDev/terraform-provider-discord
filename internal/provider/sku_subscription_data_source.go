package provider

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type subscriptionWire struct {
	ID             string   `json:"id"`
	UserID         string   `json:"user_id"`
	SKUs           []string `json:"sku_ids"`
	EntitlementIDs []string `json:"entitlement_ids"`
	Renewals       []string `json:"renewal_sku_ids"`
	Start          string   `json:"current_period_start"`
	End            string   `json:"current_period_end"`
	Status         int64    `json:"status"`
	CanceledAt     *string  `json:"canceled_at"`
}

func subscriptionColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":                   lookupString("Subscription ID."),
		"user_id":              schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "ID of the subscriber."},
		"sku_ids":              schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "SKUs covered by this subscription."},
		"entitlement_ids":      schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Associated entitlements."},
		"renewal_sku_ids":      schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "SKUs for the next renewal, or null when no change is scheduled."},
		"current_period_start": lookupString("Start of the current billing period."),
		"current_period_end":   lookupString("End of the current billing period."),
		"status":               lookupInt("Subscription status. Values include 0 active, 1 inactive and 2 ending."),
		"canceled_at":          lookupString("Cancellation time, if applicable."),
	}
}

func subscriptionValues(row subscriptionWire) lookupFields {
	renewals := types.SetNull(types.StringType)
	if row.Renewals != nil {
		renewals = stringSetValue(row.Renewals)
	}
	return lookupFields{"id": types.StringValue(row.ID), "user_id": types.StringValue(row.UserID),
		"sku_ids": stringSetValue(row.SKUs), "entitlement_ids": stringSetValue(row.EntitlementIDs), "renewal_sku_ids": renewals,
		"current_period_start": types.StringValue(row.Start), "current_period_end": types.StringValue(row.End),
		"status": types.Int64Value(row.Status), "canceled_at": types.StringPointerValue(row.CanceledAt)}
}

const subscriptionNote = " Use entitlements to determine access. Subscription status can change independently of the current period. The state contains billing dates and subscriber IDs."

func NewSKUSubscriptionDataSource() datasource.DataSource {
	attrs := subscriptionColumns()
	attrs["sku_id"] = lookupID("SKU")
	attrs["subscription_id"] = lookupID("subscription")
	return &lookupDataSource{name: "sku_subscription", description: "Reads a [SKU subscription](https://docs.discord.com/developers/resources/subscription#get-sku-subscription)." + subscriptionNote,
		attributes: attrs, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var row subscriptionWire
			if err := c.Get(ctx, "/skus/"+v.text("sku_id")+"/subscriptions/"+v.text("subscription_id"), &row); err != nil {
				return err
			}
			if row.ID != v.text("subscription_id") || !validSnowflake(row.UserID) || !slices.Contains(row.SKUs, v.text("sku_id")) {
				return fmt.Errorf("unexpected subscription identity")
			}
			maps.Copy(v, subscriptionValues(row))
			return nil
		}}
}

func NewSKUSubscriptionsDataSource() datasource.DataSource {
	attrs := commercialWindow()
	attrs["sku_id"] = lookupID("SKU")
	attrs["user_id"] = lookupID("subscriber")
	rows := lookupRows("Subscriptions containing this SKU for the specified user.", subscriptionColumns())
	rows.Sensitive = true
	attrs["subscriptions"] = rows
	return &lookupDataSource{name: "sku_subscriptions", description: "Lists [subscriptions for a SKU and user](https://docs.discord.com/developers/resources/subscription#list-sku-subscriptions). A bot must specify the user. Defaults to one page of up to 50 records." + subscriptionNote, attributes: attrs,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			query := queryFields(v, "user_id", "before", "after", "limit")
			items, err := readCommercialWindow(ctx, c, "/skus/"+v.text("sku_id")+"/subscriptions", query, v["all_pages"].(types.Bool).ValueBool(), func(row subscriptionWire) string { return row.ID })
			if err != nil {
				return err
			}
			for _, item := range items {
				if !validSnowflake(item.ID) || !slices.Contains(item.SKUs, v.text("sku_id")) || item.UserID != v.text("user_id") {
					return fmt.Errorf("unexpected subscription identity")
				}
			}
			v["subscriptions"], err = lookupList(subscriptionColumns(), items, subscriptionValues)
			return err
		}}
}

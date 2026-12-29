package provider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	ds "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type roleColors struct {
	Primary   int64  `json:"primary_color"`
	Secondary *int64 `json:"secondary_color"`
	Tertiary  *int64 `json:"tertiary_color"`
}

type roleTags struct {
	BotID                 *string `json:"bot_id"`
	IntegrationID         *string `json:"integration_id"`
	SubscriptionListingID *string `json:"subscription_listing_id"`
	// A JSON null means true. Missing keys mean false.
	PremiumSubscriber    json.RawMessage `json:"premium_subscriber"`
	AvailableForPurchase json.RawMessage `json:"available_for_purchase"`
	GuildConnections     json.RawMessage `json:"guild_connections"`
}

var roleColorsType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"primary_color": types.Int64Type, "secondary_color": types.Int64Type, "tertiary_color": types.Int64Type,
}}

var roleTagsType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"bot_id": types.StringType, "integration_id": types.StringType, "subscription_listing_id": types.StringType,
	"premium_subscriber": types.BoolType, "available_for_purchase": types.BoolType, "guild_connections": types.BoolType,
}}

const (
	roleColorsDescription    = "Role colors as decimal RGB values. A gradient or holographic style requires the `ENHANCED_ROLE_COLORS` guild feature."
	rolePrimaryDescription   = "Primary RGB color. Use `0` for no color."
	roleSecondaryDescription = "Secondary RGB color for a gradient."
	roleTertiaryDescription  = "Holographic style. Discord requires primary, secondary and tertiary values of `11127295`, `16759788` and `16761760` respectively."
	roleTagsDescription      = "Role associations and subscription metadata, when present."
)

func roleColorsAttribute() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Optional: true, Computed: true, MarkdownDescription: roleColorsDescription,
		Attributes: map[string]schema.Attribute{
			"primary_color":   schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: rolePrimaryDescription, Validators: []validator.Int64{int64Between(0, 16777215)}},
			"secondary_color": schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: roleSecondaryDescription, Validators: []validator.Int64{int64Between(0, 16777215)}},
			"tertiary_color":  schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: roleTertiaryDescription, Validators: []validator.Int64{int64Between(0, 16777215)}},
		},
	}
}

func roleTagsAttribute() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Computed: true, MarkdownDescription: roleTagsDescription,
		Attributes: map[string]schema.Attribute{
			"bot_id":                  schema.StringAttribute{Computed: true, MarkdownDescription: "Associated bot ID."},
			"integration_id":          schema.StringAttribute{Computed: true, MarkdownDescription: "Associated integration ID."},
			"subscription_listing_id": schema.StringAttribute{Computed: true, MarkdownDescription: "Subscription listing ID."},
			"premium_subscriber":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is the guild's Booster role."},
			"available_for_purchase":  schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this role can be purchased."},
			"guild_connections":       schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is a linked role."},
		},
	}
}

func roleDataColorsAttribute() ds.SingleNestedAttribute {
	return ds.SingleNestedAttribute{
		Computed: true, MarkdownDescription: roleColorsDescription,
		Attributes: map[string]ds.Attribute{
			"primary_color":   ds.Int64Attribute{Computed: true, MarkdownDescription: rolePrimaryDescription},
			"secondary_color": ds.Int64Attribute{Computed: true, MarkdownDescription: roleSecondaryDescription},
			"tertiary_color":  ds.Int64Attribute{Computed: true, MarkdownDescription: roleTertiaryDescription},
		},
	}
}

func roleDataTagsAttribute() ds.SingleNestedAttribute {
	return ds.SingleNestedAttribute{
		Computed: true, MarkdownDescription: roleTagsDescription,
		Attributes: map[string]ds.Attribute{
			"bot_id":                  ds.StringAttribute{Computed: true, MarkdownDescription: "Associated bot ID."},
			"integration_id":          ds.StringAttribute{Computed: true, MarkdownDescription: "Associated integration ID."},
			"subscription_listing_id": ds.StringAttribute{Computed: true, MarkdownDescription: "Subscription listing ID."},
			"premium_subscriber":      ds.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is the guild's Booster role."},
			"available_for_purchase":  ds.BoolAttribute{Computed: true, MarkdownDescription: "Whether this role can be purchased."},
			"guild_connections":       ds.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is a linked role."},
		},
	}
}

func (a roleAttributes) colors() roleColors {
	if a.Colors != nil {
		return *a.Colors
	}
	// Older responses and snapshots can still contain only the scalar.
	return roleColors{Primary: a.Color}
}

func (c roleColors) value() types.Object {
	return types.ObjectValueMust(roleColorsType.AttrTypes, map[string]attr.Value{
		"primary_color":   types.Int64Value(c.Primary),
		"secondary_color": types.Int64PointerValue(c.Secondary),
		"tertiary_color":  types.Int64PointerValue(c.Tertiary),
	})
}

func (t *roleTags) value() types.Object {
	if t == nil {
		return types.ObjectNull(roleTagsType.AttrTypes)
	}
	return types.ObjectValueMust(roleTagsType.AttrTypes, map[string]attr.Value{
		"bot_id":                  types.StringPointerValue(t.BotID),
		"integration_id":          types.StringPointerValue(t.IntegrationID),
		"subscription_listing_id": types.StringPointerValue(t.SubscriptionListingID),
		"premium_subscriber":      types.BoolValue(t.PremiumSubscriber != nil),
		"available_for_purchase":  types.BoolValue(t.AvailableForPurchase != nil),
		"guild_connections":       types.BoolValue(t.GuildConnections != nil),
	})
}

func getRole(ctx context.Context, c *client.Client, guildID, roleID string) (roleAttributes, error) {
	var a roleAttributes
	if err := c.Get(ctx, "/guilds/"+guildID+"/roles/"+roleID, &a); err != nil {
		return a, err
	}
	if a.ID != roleID {
		return a, fmt.Errorf("expected role %q, got %q", roleID, a.ID)
	}
	return a, nil
}

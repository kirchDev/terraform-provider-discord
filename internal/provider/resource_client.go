package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type resourceClient struct {
	client *client.Client
}

func (r *resourceClient) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	r.client = c
}

func resourceID(what string) schema.StringAttribute {
	return schema.StringAttribute{Required: true, MarkdownDescription: "Snowflake ID of the " + what + ".", Validators: []validator.String{snowflakeValidator{}}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}}
}

func assignedID(what string) schema.StringAttribute {
	return schema.StringAttribute{Computed: true, MarkdownDescription: "Snowflake ID of the " + what + ".", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
}

func currentApplicationID(ctx context.Context, c *client.Client, expected types.String) (string, error) {
	var app applicationIDWire
	if err := c.Get(ctx, "/applications/@me", &app); err != nil {
		// A failed bot lookup (including a 404) does not establish that the
		// resource being refreshed is gone.
		return "", fmt.Errorf("cannot verify the bot application: %v", err)
	}
	if !validSnowflake(app.ID) {
		return "", fmt.Errorf("missing bot application ID")
	}
	return app.ID, checkApplicationIdentity("application", expected, app.ID)
}

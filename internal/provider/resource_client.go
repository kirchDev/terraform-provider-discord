package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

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

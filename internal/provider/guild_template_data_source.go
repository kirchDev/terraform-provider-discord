package provider

import (
	"context"
	"fmt"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func templateColumns() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"code": lookupString("Template code."), "name": lookupString("Template name."), "description": lookupString("Template description."),
		"usage_count": lookupInt("Number of uses."), "creator_id": lookupString("Creator ID."), "creator_username": lookupString("Creator username."),
		"created_at": lookupString("Creation time."), "updated_at": lookupString("Last synchronization time."), "source_guild_id": lookupString("Source guild ID."),
		"is_dirty":                     lookupBool("Whether the source guild has unsynchronized changes, when available."),
		"serialized_source_guild_json": lookupString("Partial guild snapshot as JSON. Discord uses integer placeholders for IDs in this snapshot. These are local references within the template."),
	}
}

func templateValues(a templateWire) lookupFields {
	snapshot := types.StringNull()
	if len(a.SerializedSourceGuild) > 0 && string(a.SerializedSourceGuild) != "null" {
		snapshot = types.StringValue(string(a.SerializedSourceGuild))
	}
	return lookupFields{
		"code": types.StringValue(a.Code), "name": types.StringValue(a.Name), "description": types.StringPointerValue(a.Description),
		"usage_count": types.Int64Value(a.UsageCount), "creator_id": nullIfEmpty(&a.CreatorID), "creator_username": nullIfEmpty(&a.Creator.Username),
		"created_at": nullIfEmpty(&a.CreatedAt), "updated_at": nullIfEmpty(&a.UpdatedAt), "source_guild_id": types.StringValue(a.SourceGuildID),
		"is_dirty": types.BoolPointerValue(a.IsDirty), "serialized_source_guild_json": snapshot,
	}
}

func NewGuildTemplateDataSource() datasource.DataSource {
	attrs := templateColumns()
	attrs["code"] = schema.StringAttribute{Required: true, MarkdownDescription: "Template code, without the URL."}
	return &lookupDataSource{
		name: "guild_template", description: "Fetches one [guild template](https://docs.discord.com/developers/resources/guild-template#get-guild-template) by code, including its saved snapshot.",
		attributes: attrs, read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			a, err := getTemplate(ctx, c, v.text("code"))
			if err != nil {
				return err
			}
			maps.Copy(v, templateValues(a))
			return nil
		},
	}
}

func NewGuildTemplatesDataSource() datasource.DataSource {
	columns := templateColumns()
	return &lookupDataSource{
		name: "guild_templates", description: "Lists templates and their snapshots for a guild. Requires `MANAGE_GUILD`.",
		attributes: map[string]schema.Attribute{"server_id": lookupID("source guild"), "templates": lookupRows("Templates of this guild.", columns)},
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var templates []templateWire
			if err := c.Get(ctx, "/guilds/"+v.text("server_id")+"/templates", &templates); err != nil {
				return err
			}
			if templates == nil {
				return fmt.Errorf("expected a list of guild templates")
			}
			for _, a := range templates {
				if !validTemplateCode(a.Code) || a.SourceGuildID != v.text("server_id") {
					return fmt.Errorf("unexpected template code or source guild")
				}
			}
			list, err := lookupList(columns, templates, templateValues)
			v["templates"] = list
			return err
		},
	}
}

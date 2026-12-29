package provider

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

const identityConsent = " The bot must belong to `application_id`. The user must already have authorized the app with `application_identities.write`. Marking inputs and results as sensitive only redacts the display. They remain in state and saved plans. Restrict access to both and their backups. This lookup never links or deletes accounts."

type appIdentity struct {
	UserID     string `json:"user_id"`
	Provider   string `json:"provider_type"`
	ProviderID string `json:"provider_id"`
	ExternalID string `json:"provider_issued_user_id"`
}

// Discord's errors can echo account identifiers, as can transport errors
// containing a full request URL. Only expose the numeric status and code.
func identityError(err error) error {
	var api *client.APIError
	if errors.As(err, &api) {
		return fmt.Errorf("application identity request failed with HTTP %d (Discord code %d). Check application access and user consent", api.StatusCode, api.Code)
	}
	return fmt.Errorf("could not retrieve the application identity from Discord")
}

func identityRoute(app string, key appIdentity) (string, error) {
	if !validSnowflake(app) {
		return "", fmt.Errorf("invalid application ID")
	}
	if key.UserID != "" {
		if !validSnowflake(key.UserID) || key.Provider != "" || key.ProviderID != "" || key.ExternalID != "" {
			return "", fmt.Errorf("specify only user_id or an external identity")
		}
		return "/users/" + key.UserID + "/application-identities/" + app, nil
	}
	if !validOpaqueSegment(key.Provider) || !validOpaqueSegment(key.ExternalID) {
		return "", fmt.Errorf("supply user_id or both provider_type and provider_issued_user_id")
	}
	route := "/applications/" + app + "/application-identities/" + url.PathEscape(key.Provider) + "/" + url.PathEscape(key.ExternalID)
	if key.ProviderID != "" {
		route = withQuery(route, url.Values{"provider_id": {key.ProviderID}})
	}
	return route, nil
}

func appIdentities(ctx context.Context, c *client.Client, application types.String, key appIdentity) ([]appIdentity, error) {
	route, err := identityRoute(application.ValueString(), key)
	if err != nil {
		return nil, err
	}
	if _, err := currentApplicationID(ctx, c, application); err != nil {
		return nil, fmt.Errorf("cannot verify the bot application for this identity")
	}
	var result struct {
		Identities []appIdentity `json:"identities"`
	}
	if err := c.Get(ctx, route, &result); err != nil {
		return nil, identityError(err)
	}
	if result.Identities == nil {
		return nil, fmt.Errorf("missing identities in the Discord response")
	}
	user := key.UserID
	var matches []appIdentity
	for _, row := range result.Identities {
		if user == "" {
			user = row.UserID
		}
		if !validSnowflake(row.UserID) || row.UserID != user || !validOpaqueSegment(row.Provider) || !validOpaqueSegment(row.ExternalID) {
			return nil, fmt.Errorf("incomplete or inconsistent application identity")
		}
		// The reverse lookup may include other accounts for the same user.
		// Return only identities matching this particular external key.
		if key.UserID != "" || (key.Provider == row.Provider && key.ExternalID == row.ExternalID && (key.ProviderID == "" || key.ProviderID == row.ProviderID)) {
			matches = append(matches, row)
		}
	}
	if len(result.Identities) > 0 && len(matches) == 0 {
		return nil, fmt.Errorf("no matching external identity in a non-empty Discord response")
	}
	if key.UserID == "" && len(matches) > 1 {
		return nil, fmt.Errorf("ambiguous external account key. Check the provider_id")
	}
	return matches, nil
}

func NewApplicationIdentitiesDataSource() datasource.DataSource {
	return identityLookup(false)
}

func NewApplicationIdentitiesByExternalIDDataSource() datasource.DataSource {
	return identityLookup(true)
}

func identityLookup(external bool) datasource.DataSource {
	columns := map[string]schema.Attribute{
		"user_id":                 lookupString("Discord user ID."),
		"provider_type":           lookupString("External account provider type. `NONE` denotes a profile-only identity."),
		"provider_issued_user_id": lookupString("External account ID, when explicitly requested."),
		"provider_id":             lookupString("Optional provider identifier, when explicitly requested."),
	}
	rows := lookupRows("Matching identities. An unmatched external key returns an empty list. Keep the results private.", columns)
	rows.Sensitive = true
	attrs := map[string]schema.Attribute{
		"application_id":       lookupID("current application"),
		"include_external_ids": schema.BoolAttribute{Optional: true, MarkdownDescription: "Also store provider IDs and external account IDs in the result. Defaults to false."},
		"identities":           rows,
	}
	name := "application_identities"
	description := "Looks up [application identities for a Discord user](https://docs.discord.com/developers/resources/application-identity-profile#get-application-identities-by-user-id)."
	if external {
		name = "application_identities_by_external_id"
		description = "Resolves an [external account key](https://docs.discord.com/developers/resources/application-identity-profile#get-application-identities-by-external-id) to its Discord user. Other accounts returned for that user are excluded."
		attrs["provider_type"] = schema.StringAttribute{Required: true, Sensitive: true, MarkdownDescription: "External account provider type. Use `NONE` for a profile-only identity."}
		attrs["provider_issued_user_id"] = schema.StringAttribute{Required: true, Sensitive: true, MarkdownDescription: "Stable account identifier in the external system."}
		attrs["provider_id"] = schema.StringAttribute{Optional: true, Sensitive: true, MarkdownDescription: "Provider identifier to disambiguate an external key."}
	} else {
		user := lookupID("Discord user")
		user.Sensitive = true
		attrs["user_id"] = user
	}
	return &lookupDataSource{name: name, description: description + identityConsent, attributes: attrs,
		read: func(ctx context.Context, c *client.Client, v lookupFields) error {
			var key appIdentity
			if external {
				if known(v["provider_id"]) && v.text("provider_id") == "" {
					return fmt.Errorf("omit provider_id instead of setting an empty string")
				}
				key = appIdentity{Provider: v.text("provider_type"), ProviderID: v.text("provider_id"), ExternalID: v.text("provider_issued_user_id")}
			} else {
				key.UserID = v.text("user_id")
			}
			rows, err := appIdentities(ctx, c, v["application_id"].(types.String), key)
			if err != nil {
				return err
			}
			v["identities"], err = lookupList(columns, rows, func(item appIdentity) lookupFields {
				row := lookupFields{"user_id": types.StringValue(item.UserID), "provider_type": types.StringValue(item.Provider), "provider_id": types.StringNull(), "provider_issued_user_id": types.StringNull()}
				if v["include_external_ids"].(types.Bool).ValueBool() {
					row["provider_issued_user_id"] = types.StringValue(item.ExternalID)
					if item.ProviderID != "" {
						row["provider_id"] = types.StringValue(item.ProviderID)
					}
				}
				return row
			})
			return err
		}}
}

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

func profileKeys(what string) schema.SetAttribute {
	return schema.SetAttribute{Optional: true, Sensitive: true, ElementType: types.StringType, MarkdownDescription: "Exact " + what + " to read. Omitted or empty selects none."}
}

func profileValues(what string) schema.MapAttribute {
	return schema.MapAttribute{Computed: true, Sensitive: true, ElementType: types.StringType, MarkdownDescription: "Selected " + what + " keyed by name, each encoded as JSON. Use `jsondecode` on individual values. Absent keys are omitted."}
}

func NewApplicationIdentityProfileDataSource() datasource.DataSource {
	user := lookupID("Discord user")
	user.Sensitive = true
	return &lookupDataSource{name: "application_identity_profile", description: "Checks a single [application identity profile](https://docs.discord.com/developers/resources/application-identity-profile#get-application-identity-profile) after verifying the external ID against that user's application identities. By default only field presence is returned. Select individual fields to store their values in state. Changes in live stats can cause new plans for dependent resources." + identityConsent,
		attributes: map[string]schema.Attribute{
			"application_id": lookupID("current application"), "user_id": user,
			"provider_issued_user_id": schema.StringAttribute{Required: true, Sensitive: true, MarkdownDescription: "Stable account identifier in the external system."},
			"include_username":        schema.BoolAttribute{Optional: true, MarkdownDescription: "Store the external username in state. Defaults to false."},
			"primary_fields":          profileKeys("primary stat names (for example `rank_name` or `total_wins`)"),
			"dynamic_fields":          profileKeys("custom stat names"),
			"metadata_keys":           profileKeys("top-level metadata keys"),
			"has_username":            schema.BoolAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Whether a username is present."},
			"has_data":                schema.BoolAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Whether a stats object is present."},
			"has_metadata":            schema.BoolAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Whether a metadata object is present."},
			"username":                schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "External username if requested and present."},
			"primary_json":            profileValues("primary stats"),
			"dynamic_json":            profileValues("dynamic fields (including type and value)"),
			"metadata_json":           profileValues("metadata values"),
		},
		read: readIdentityProfile}
}

func readIdentityProfile(ctx context.Context, c *client.Client, v lookupFields) error {
	user, external := v.text("user_id"), v.text("provider_issued_user_id")
	if !validSnowflake(user) || !validOpaqueSegment(external) {
		return fmt.Errorf("invalid identity profile selector")
	}
	selections := map[string]map[string]bool{}
	for _, name := range []string{"primary_fields", "dynamic_fields", "metadata_keys"} {
		fields := map[string]bool{}
		for _, item := range v[name].(types.Set).Elements() {
			if !known(item) || item.(types.String).ValueString() == "" {
				return fmt.Errorf("supply non-empty keys in %s", name)
			}
			fields[item.(types.String).ValueString()] = true
		}
		selections[name] = fields
	}
	identities, err := appIdentities(ctx, c, v["application_id"].(types.String), appIdentity{UserID: user})
	if err != nil {
		return err
	}
	matches := 0
	for _, row := range identities {
		if row.ExternalID == external {
			matches++
		}
	}
	if matches != 1 {
		return fmt.Errorf("the external ID must match exactly one identity for this user and application")
	}
	route := "/applications/" + v.text("application_id") + "/users/" + user + "/identities/" + url.PathEscape(external) + "/profile"
	var raw json.RawMessage
	if err := c.Get(ctx, route, &raw); err != nil {
		return identityError(err)
	}
	return projectIdentityProfile(v, selections, raw)
}

func selectedProfileValues(values map[string]any, keys map[string]bool) (types.Map, error) {
	selected := map[string]attr.Value{}
	for key, value := range values {
		if keys[key] {
			encoded, err := json.Marshal(value)
			if err != nil {
				return types.Map{}, fmt.Errorf("could not encode an application profile field")
			}
			selected[key] = types.StringValue(string(encoded))
		}
	}
	return types.MapValueMust(types.StringType, selected), nil
}

func projectIdentityProfile(v lookupFields, selections map[string]map[string]bool, raw json.RawMessage) error {
	// A profile may contain arbitrary precision counters. Retain the original
	// numbers and put only keys the caller explicitly selected into state.
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var profile struct {
		Username json.RawMessage `json:"username"`
		Metadata map[string]any  `json:"metadata"`
		Data     *struct {
			Primary map[string]any `json:"primary"`
			Dynamic []struct {
				Name  string `json:"name"`
				Type  int    `json:"type"`
				Value any    `json:"value"`
			} `json:"dynamic"`
		} `json:"data"`
	}
	if d.Decode(&profile) != nil || (profile.Username == nil && profile.Data == nil && profile.Metadata == nil) {
		return fmt.Errorf("invalid application identity profile")
	}
	var username *string
	if profile.Username != nil && json.Unmarshal(profile.Username, &username) != nil {
		return fmt.Errorf("invalid application profile username")
	}
	v["has_username"] = types.BoolValue(username != nil)
	v["has_data"] = types.BoolValue(profile.Data != nil)
	v["has_metadata"] = types.BoolValue(profile.Metadata != nil)
	if v["include_username"].(types.Bool).ValueBool() {
		v["username"] = types.StringPointerValue(username)
	}
	var primary map[string]any
	dynamic := map[string]any{}
	if profile.Data != nil {
		primary = profile.Data.Primary
		for _, field := range profile.Data.Dynamic {
			if !selections["dynamic_fields"][field.Name] {
				continue
			}
			if dynamic[field.Name] != nil || field.Type < 1 || field.Value == nil {
				return fmt.Errorf("invalid or duplicate selected dynamic field")
			}
			dynamic[field.Name] = map[string]any{"type": field.Type, "value": field.Value}
		}
	}
	var err error
	if v["primary_json"], err = selectedProfileValues(primary, selections["primary_fields"]); err != nil {
		return err
	}
	if v["dynamic_json"], err = selectedProfileValues(dynamic, selections["dynamic_fields"]); err != nil {
		return err
	}
	v["metadata_json"], err = selectedProfileValues(profile.Metadata, selections["metadata_keys"])
	return err
}

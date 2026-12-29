package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type lobbyWire struct {
	ID            string            `json:"id"`
	ApplicationID string            `json:"application_id"`
	Metadata      map[string]string `json:"metadata"`
	Members       []lobbyMemberWire `json:"members"`
	Linked        *struct {
		ID string `json:"id"`
	} `json:"linked_channel"`
	Flags       *int64          `json:"flags"`
	OverrideURL json.RawMessage `json:"override_event_webhooks_url"`
}

type lobbyMemberWire struct {
	ID       string            `json:"id"`
	Metadata map[string]string `json:"metadata"`
	Flags    *int64            `json:"flags"`
	Name     *string           `json:"additional_name"`
}

func (l lobbyWire) linkedID() types.String {
	if l.Linked == nil {
		return types.StringNull()
	}
	return types.StringValue(l.Linked.ID)
}

func (l lobbyWire) member(id string) *lobbyMemberWire {
	for i := range l.Members {
		if l.Members[i].ID == id {
			return &l.Members[i]
		}
	}
	return nil
}

func (l lobbyWire) valid(id, app string) error {
	if !validSnowflake(l.ID) || (id != "" && id != l.ID) || l.ApplicationID != app {
		return fmt.Errorf("lobby ID or application does not match the requested lobby")
	}
	if l.Linked != nil && !validSnowflake(l.Linked.ID) {
		return fmt.Errorf("missing or invalid linked channel ID")
	}
	if l.Members == nil {
		return fmt.Errorf("missing lobby members")
	}
	seen := map[string]bool{}
	for _, member := range l.Members {
		if !validSnowflake(member.ID) || seen[member.ID] {
			return fmt.Errorf("invalid or duplicate lobby member ID")
		}
		seen[member.ID] = true
	}
	return nil
}

func lobbyMissing(err error) bool {
	var api *client.APIError
	return errors.As(err, &api) && api.StatusCode == http.StatusNotFound && api.Code == 10031
}

// A failed bot lookup is never evidence that a lobby expired. Only a
// validated pair of application IDs can safely be included in a diagnostic.
func lobbyApplicationID(ctx context.Context, c *client.Client, expected types.String) (string, error) {
	const failure = "cannot verify the bot application at /applications/@me"
	const advice = ". Check bot credentials and application access"
	var app applicationIDWire
	if err := c.Get(ctx, "/applications/@me", &app); err != nil {
		// Do not wrap the API error. A 404 here is unrelated to the
		// lifetime of the lobby and the body may contain private data.
		var api *client.APIError
		if errors.As(err, &api) {
			status := fmt.Sprintf(": status %d", api.StatusCode)
			if api.Code != 0 {
				status += fmt.Sprintf(" (code %d)", api.Code)
			}
			return "", errors.New(failure + status + advice)
		}
		return "", errors.New(failure + advice)
	}
	if !validSnowflake(app.ID) || known(expected) && !validSnowflake(expected.ValueString()) {
		return "", errors.New(failure + advice)
	}
	return app.ID, checkApplicationIdentity("application", expected, app.ID)
}

func readLobby(ctx context.Context, c *client.Client, id string, expectedApp types.String) (lobbyWire, error) {
	var result lobbyWire
	app, err := lobbyApplicationID(ctx, c, expectedApp)
	if err != nil {
		return result, err
	}
	if err = c.Get(ctx, "/lobbies/"+id, &result); err != nil {
		return result, lobbyRequestError(err)
	}
	return result, result.valid(id, app)
}

func lobbyMetadataSchema() schema.MapAttribute {
	return schema.MapAttribute{Optional: true, Computed: true, Sensitive: true, ElementType: types.StringType,
		MarkdownDescription: "Lobby metadata, up to 25 entries and 1000 characters in total. Set an empty map to clear or omit to leave unmanaged. Stored in state."}
}

func checkLobbyMetadata(d *diag.Diagnostics, metadata types.Map) {
	if !known(metadata) {
		return
	}
	count := 0
	for k, v := range metadata.Elements() {
		if v.IsNull() {
			d.AddAttributeError(path.Root("metadata").AtMapKey(k), "Invalid lobby metadata", "Every key must have a string value.")
			continue
		}
		if known(v) {
			count += utf8.RuneCountInString(k) + utf8.RuneCountInString(v.(types.String).ValueString())
		}
	}
	if count > 1000 || len(metadata.Elements()) > 25 {
		d.AddAttributeError(path.Root("metadata"), "Lobby metadata too large", "Use at most 25 entries with a combined key and value length of 1000 characters.")
	}
}

func lobbyMetadataValue(data map[string]string) types.Map {
	fields := map[string]attr.Value{}
	for k, v := range data {
		fields[k] = types.StringValue(v)
	}
	return types.MapValueMust(types.StringType, fields)
}

func lobbyMetadataBody(ctx context.Context, metadata types.Map) (map[string]any, error) {
	body := map[string]any{}
	if known(metadata) {
		var values map[string]string
		if d := metadata.ElementsAs(ctx, &values, false); d.HasError() {
			return nil, fmt.Errorf("invalid lobby metadata")
		}
		if len(values) == 0 {
			body["metadata"] = nil
		} else {
			body["metadata"] = values
		}
	}
	return body, nil
}

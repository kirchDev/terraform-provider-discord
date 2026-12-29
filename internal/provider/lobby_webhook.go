package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

const (
	lobbyWebhookKey  = "override_event_webhooks_url"
	lobbyPendingRead = "lobby_pending_read_v1"
)

const lobbyReadRecovery = "The lobby ID is still bound. Discard any replacement plan. Restore access with the original bot and refresh. " + lobbyLossRecovery

const lobbyUpdateRecovery = "Refresh the lobby and verify the event destination before allowing traffic."

const lobbyLossRecovery = "A 404 or missing access alone never proves expiry. Only after independently confirming expiry or deletion of this exact lobby ID for the original bot and application, " +
	"make a protected state backup, remove only that binding with `tofu state rm ADDRESS` or `terraform state rm ADDRESS`, and review a fresh plan. Never force recreation."

// A matching POST echo can verify the URL before the lobby is visible by
// ID. Never derive visibility from the URL or put it in private state.
func checkLobbyRead(pending []byte, d diag.Diagnostics) diag.Diagnostics {
	if len(pending) > 0 {
		d.AddError("New lobby not yet verified", lobbyReadRecovery)
	}
	return d
}

func (r *lobbyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	resp.Diagnostics.Append(checkLobbyRead(req.Private.GetKey(ctx, lobbyPendingRead))...)
}

// Discord may echo a callback URL, including its private path and query,
// in an error body. Retain the numeric codes used to identify expired lobbies.
func lobbyRequestError(err error) error {
	var api *client.APIError
	if errors.As(err, &api) {
		return &client.APIError{
			StatusCode: api.StatusCode, Code: api.Code, Method: api.Method, Path: api.Path,
			Body: "Response omitted to protect private lobby data",
		}
	}
	return errors.New("could not confirm the Discord response. Check application access and the lobby before retrying")
}

// Keep URL diagnostics on the resource. Pointing at an argument can
// make the CLI include an entire source line containing a literal URL.
func checkLobbyWebhook(value types.String, applying bool, d *diag.Diagnostics) {
	if value.IsUnknown() && applying {
		d.AddError("Unknown lobby event URL", "Resolve the URL before applying the lobby change.")
	}
	if !known(value) {
		return
	}
	raw := value.ValueString()
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" || strings.IndexFunc(raw, unicode.IsSpace) >= 0 || utf8.RuneCountInString(raw) > 512 {
		d.AddError("Invalid lobby event URL", "Use an absolute HTTP or HTTPS URL with at most 512 characters. Omit the argument to stop managing it.")
	}
}

// A missing response member does not establish that the URL was cleared.
// Decode it separately so even a malformed echo cannot hide a new lobby ID.
func (l lobbyWire) webhook() (types.String, bool, error) {
	if len(l.OverrideURL) == 0 {
		return types.StringNull(), false, nil
	}
	var value *string
	if err := json.Unmarshal(l.OverrideURL, &value); err != nil {
		return types.StringNull(), false, fmt.Errorf("invalid lobby event URL response")
	}
	return types.StringPointerValue(value), true, nil
}

func (m *lobbyModel) applyWebhook(l lobbyWire, checkWrite bool, d *diag.Diagnostics) {
	if !known(m.OverrideURL) {
		// In particular, never import an unrequested secret.
		m.OverrideURLVerified = types.BoolNull()
		return
	}
	value, reported, err := l.webhook()
	m.OverrideURLVerified = types.BoolValue(reported)
	if err != nil {
		d.AddWarning("Unverified lobby event URL", "Discord returned an invalid type for the override. State retains the requested or last reported URL with override_event_webhooks_url_verified set to false. Verify the destination before allowing lobby traffic.")
		return
	}
	if !reported {
		d.AddWarning("Unverified lobby event URL", "Discord omitted the override. State retains the requested or last reported URL with override_event_webhooks_url_verified set to false. Verify delivery independently before relying on it.")
		return
	}
	matches := m.OverrideURL.Equal(value)
	m.OverrideURL = value
	if !checkWrite && value.IsNull() {
		// There is no stored URL to verify after an external removal.
		m.OverrideURLVerified = types.BoolNull()
	}
	if checkWrite && !matches {
		m.OverrideURLVerified = types.BoolValue(false)
		cause := "Discord returned a different override."
		if value.IsNull() {
			cause = "Discord explicitly reported null."
		}
		d.AddError("Conflicting lobby event URL", cause+" Check the lobby ID and application. A failed create can mark the lobby for replacement. Discard any replacement plan.")
	}
}

// Read each new lobby by ID once, even when the POST already confirms
// the URL. A PATCH needs a readback only if its echo is inconclusive or
// conflicting. The boolean reports visibility, never URL status.
func (r *lobbyResource) confirmLobby(ctx context.Context, l lobbyWire, want types.String, recovery string, d *diag.Diagnostics) (lobbyWire, bool) {
	var fresh lobbyWire
	if err := r.client.Get(ctx, "/lobbies/"+l.ID, &fresh); err != nil {
		var syntax *json.SyntaxError
		var field *json.UnmarshalTypeError
		if errors.As(err, &syntax) || errors.As(err, &field) {
			d.AddError("Unexpected lobby returned during verification", "Discord did not return a readable lobby. "+recovery)
		} else {
			summary := "Unable to verify newly created lobby"
			if known(want) {
				summary = "Unable to verify lobby event URL after write"
			}
			d.AddWarning(summary, lobbyRequestError(err).Error()+". "+recovery)
		}
		return l, false
	}
	if err := fresh.valid(l.ID, l.ApplicationID); err != nil {
		d.AddError("Unexpected lobby returned during verification", err.Error()+". "+recovery)
		return l, false
	}
	// An omitted or unreadable GET never retracts an explicit conflict.
	value, reported, invalid := l.webhook()
	if _, ok, err := fresh.webhook(); known(want) && !ok && (reported && !value.Equal(want) || invalid != nil && err == nil) {
		fresh.OverrideURL = l.OverrideURL
	}
	return fresh, true
}

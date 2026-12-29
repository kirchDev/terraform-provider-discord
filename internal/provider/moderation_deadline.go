package provider

import (
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Discord exposes temporary restrictions as absolute instants. Never turn
// these into a sliding interval that would renew on each Terraform refresh.
const (
	incidentLimit = 24 * time.Hour
	timeoutLimit  = 28 * 24 * time.Hour
)

func checkDeadline(d *diag.Diagnostics, key string, value types.String, maxDelay time.Duration, now time.Time) {
	if !known(value) || value.ValueString() == "" {
		return
	}
	at, err := time.Parse(time.RFC3339Nano, value.ValueString())
	if err != nil {
		d.AddAttributeError(path.Root(key), "Invalid expiry time", "Use an absolute RFC3339 timestamp with a time zone, or an empty string to lift the restriction.")
		return
	}
	if at.After(now.Add(maxDelay)) {
		d.AddAttributeError(path.Root(key), "Expiry exceeds Discord's limit", fmt.Sprintf("The expiry can be at most %d hours in the future.", int(maxDelay.Hours())))
	}
}

func deadlineStatus(current *string, now time.Time) (time.Time, bool, error) {
	if current == nil {
		return time.Time{}, false, nil
	}
	at, err := time.Parse(time.RFC3339Nano, *current)
	if err != nil {
		return at, false, fmt.Errorf("invalid expiry returned by Discord: %w", err)
	}
	return at, at.After(now), nil
}

func refreshDeadline(value types.String, current *string, now time.Time) (types.String, types.Bool, error) {
	_, active, err := deadlineStatus(current, now)
	if err != nil {
		return types.StringNull(), types.BoolNull(), err
	}
	status := types.BoolValue(active)
	if !known(value) {
		return types.StringNull(), status, nil
	}
	// Once the configured deadline has elapsed, leave any subsequent manual
	// restriction alone, even if it is active when another attribute changes.
	if value.ValueString() != "" {
		prior, err := time.Parse(time.RFC3339Nano, value.ValueString())
		if err != nil {
			return value, status, err
		}
		if !prior.After(now) {
			return value, status, nil
		}
	}
	if !active {
		return types.StringValue(""), status, nil
	}
	return keepTimestamp(value, *current), status, nil
}

func addDeadline(body map[string]any, key string, value types.String, current *string, maxDelay time.Duration, now time.Time) error {
	if !known(value) {
		return nil
	}
	existing, active, err := deadlineStatus(current, now)
	if err != nil {
		return err
	}
	if value.ValueString() == "" {
		if active {
			body[key] = nil
		}
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, value.ValueString())
	if err != nil {
		return fmt.Errorf("invalid timestamp for %s", key)
	}
	if !at.After(now) || existing.Equal(at) {
		return nil
	}
	if at.After(now.Add(maxDelay)) {
		return fmt.Errorf("expiry for %s exceeds Discord's time limit", key)
	}
	body[key] = at.UTC().Format(time.RFC3339Nano)
	return nil
}

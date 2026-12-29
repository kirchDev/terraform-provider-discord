package provider

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

const (
	inviteJSONTargetLimit = 1000
	unknownInviteCode     = 10006
	noInviteTargetJob     = 10124
	noInviteTargets       = 10129
	inviteFileUnprocessed = 40115
)

func inviteAPIError(err error, code int) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.Code == code
}

func inviteTargetsPath(code string) string {
	return invitePath(code) + "/target-users"
}

func readInviteTargets(ctx context.Context, c *client.Client, code string) ([]string, error) {
	data, err := c.GetRaw(ctx, inviteTargetsPath(code))
	if inviteAPIError(err, noInviteTargets) {
		// 10129 explicitly means the invite exists without target users.
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	return parseInviteTargets(data)
}

// Since February 2026 Discord always sends a user_id header. Reject malformed
// responses rather than mistaking them for an empty list during refresh.
func parseInviteTargets(data []byte) ([]string, error) {
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
	reader.FieldsPerRecord = 1
	header, err := reader.Read()
	if err != nil || header[0] != "user_id" {
		return nil, fmt.Errorf("expected a single user_id column in the Discord invite target CSV")
	}
	ids := make([]string, 0)
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading Discord invite target CSV: %w", err)
		}
		if !validInviteSnowflake(record[0]) {
			line, _ := reader.FieldPos(0)
			return nil, fmt.Errorf("invalid Discord user ID in invite target CSV on line %d", line)
		}
		ids = append(ids, record[0])
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

type inviteTargetsJob struct {
	Status         *int64  `json:"status"`
	TotalUsers     *int64  `json:"total_users"`
	ProcessedUsers *int64  `json:"processed_users"`
	CreatedAt      *string `json:"created_at"`
	CompletedAt    *string `json:"completed_at"`
	ErrorMessage   *string `json:"error_message"`
}

func readInviteTargetsJob(ctx context.Context, c *client.Client, code string) (inviteTargetsJob, error) {
	var job inviteTargetsJob
	if err := c.Get(ctx, inviteTargetsPath(code)+"/job-status", &job); err != nil {
		if inviteAPIError(err, noInviteTargetJob) {
			return inviteTargetsJob{}, nil
		}
		return job, err
	}
	if job.Status == nil {
		return job, fmt.Errorf("missing status in Discord invite target users job")
	}
	return job, nil
}

func inviteIDDifference(ids, exclude []string) []string {
	ignored := make(map[string]bool, len(exclude))
	for _, id := range exclude {
		ignored[id] = true
	}
	var diff []string
	for _, id := range ids {
		if !ignored[id] {
			diff = append(diff, id)
		}
	}
	return diff
}

// Use deltas instead of replacing the CSV. This avoids overwriting users added
// concurrently. Add before removing so a swap never temporarily clears all IDs.
func updateInviteTargets(ctx context.Context, c *client.Client, code string, before, desired types.Set) error {
	old, _, err := strSet(ctx, before)
	if err != nil {
		return err
	}
	want, _, err := strSet(ctx, desired)
	if err != nil {
		return err
	}
	if len(want) == 0 {
		return fmt.Errorf("cannot safely clear an invite's target list")
	}
	slices.Sort(want)
	current, err := readInviteTargets(ctx, c, code)
	if err != nil {
		return err
	}
	if slices.Equal(current, want) {
		return nil
	}
	remove := inviteIDDifference(current, want)
	if len(inviteIDDifference(remove, old)) > 0 {
		return fmt.Errorf("the invite has target users outside the plan. Refresh and review the plan, or include existing users when first adopting the list")
	}
	add := inviteIDDifference(want, current)
	if err := writeInviteTargets(ctx, c, code, "bulk-add", add); err != nil {
		return err
	}
	if len(add) > 0 && len(remove) > 0 {
		// If an addition has not taken effect, deleting the old audience
		// could remove the last restriction on the invite.
		afterAdd, err := readInviteTargets(ctx, c, code)
		if err != nil {
			return err
		}
		if len(inviteIDDifference(want, afterAdd)) > 0 {
			return fmt.Errorf("the API has not confirmed all requested target users. Existing target users were left in place")
		}
	}
	if err := writeInviteTargets(ctx, c, code, "bulk-delete", remove); err != nil {
		return err
	}
	return confirmInviteTargets(ctx, c, code, want)
}

func writeInviteTargets(ctx context.Context, c *client.Client, code, action string, ids []string) error {
	for batch := range slices.Chunk(ids, inviteJSONTargetLimit) {
		body := map[string]any{"user_ids": batch}
		if err := c.Write(ctx, "POST", inviteTargetsPath(code)+"/"+action, body, nil); err != nil {
			return err
		}
	}
	return nil
}

// want and the downloaded IDs are both sorted lexicographically.
func confirmInviteTargets(ctx context.Context, c *client.Client, code string, want []string) error {
	actual, err := readInviteTargets(ctx, c, code)
	if err != nil {
		return err
	}
	if !slices.Equal(actual, want) {
		return fmt.Errorf("received a different target user list after the update. Check for other resources managing the same invite")
	}
	return nil
}

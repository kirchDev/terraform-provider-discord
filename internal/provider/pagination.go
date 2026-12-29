package provider

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// listAfter reads collections whose cursor is the highest snowflake on the
// previous page. Reject non-advancing pages rather than loop or return a
// truncated inventory that might drive for_each deletions.
func listAfter[T any](ctx context.Context, c *client.Client, route string, limit int, id func(T) string) ([]T, error) {
	return listAfterPages(route, limit, id, func(pageRoute string) ([]T, error) {
		var page []T
		err := c.Get(ctx, pageRoute, &page)
		return page, err
	})
}

// listAfterPages also supports endpoints that wrap each page in an object.
func listAfterPages[T any](route string, limit int, id func(T) string, fetch func(string) ([]T, error)) ([]T, error) {
	u, err := url.Parse(route)
	if err != nil {
		return nil, err
	}
	query := u.Query()
	query.Set("limit", strconv.Itoa(limit))
	var result []T
	var after string
	for {
		if after != "" {
			query.Set("after", after)
		}
		u.RawQuery = query.Encode()
		page, err := fetch(u.String())
		if err != nil {
			return nil, err
		}
		if page == nil {
			return nil, fmt.Errorf("expected a list from %s", route)
		}
		next := after
		seen := make(map[string]struct{}, len(page))
		for _, item := range page {
			current := id(item)
			if !validSnowflake(current) || !snowflakeLess(after, current) {
				return nil, fmt.Errorf("invalid or non-advancing pagination cursor from %s", route)
			}
			if _, duplicate := seen[current]; duplicate {
				return nil, fmt.Errorf("duplicate snowflake in %s", route)
			}
			seen[current] = struct{}{}
			if snowflakeLess(next, current) {
				next = current
			}
		}
		result = append(result, page...)
		if len(page) < limit {
			return result, nil
		}
		after = next
	}
}

// listBefore handles Discord's descending pin and archive collections. The
// cursor is a timestamp except on the joined private threads route. A short
// page may still have more results. Fail closed if Discord stops advancing.
func listBefore[T any](route string, limit int, fetch func(string) ([]T, *bool, error), id func(T) string, timestamp func(T) string) ([]T, error) {
	var result []T
	var before string
	var last time.Time
	seen := map[string]bool{}
	for {
		query := url.Values{"limit": {strconv.Itoa(limit)}}
		if before != "" {
			query.Set("before", before)
		}
		page, more, err := fetch(route + "?" + query.Encode())
		if err != nil {
			return nil, err
		}
		if page == nil || more == nil || (*more && len(page) == 0) {
			return nil, fmt.Errorf("incomplete page from %s", route)
		}
		for _, row := range page {
			key := id(row)
			if !validSnowflake(key) || seen[key] {
				return nil, fmt.Errorf("missing or duplicate ID in %s", route)
			}
			seen[key] = true
			if timestamp == nil {
				if before != "" && !snowflakeLess(key, before) {
					return nil, fmt.Errorf("non-advancing ID in %s", route)
				}
				before = key
			} else {
				ts := timestamp(row)
				instant, err := time.Parse(time.RFC3339Nano, ts)
				if err != nil || (!last.IsZero() && !instant.Before(last)) {
					return nil, fmt.Errorf("invalid or non-advancing timestamp in %s", route)
				}
			}
		}
		result = append(result, page...)
		if !*more {
			return result, nil
		}
		if timestamp != nil {
			before = timestamp(page[len(page)-1])
			last, _ = time.Parse(time.RFC3339Nano, before)
		}
	}
}

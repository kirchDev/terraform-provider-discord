package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The frequency table, examples and v10 RecurrenceRuleFrequencies enum agree.
// Some numeric references in the prose on system limitations are inconsistent.
const (
	eventYearly = iota
	eventMonthly
	eventWeekly
	eventDaily
)

type scheduledEventRule struct {
	Start      time.Time `json:"start"`
	Frequency  *int      `json:"frequency"`
	Interval   *int      `json:"interval"`
	ByWeekday  []*int    `json:"by_weekday"`
	ByNWeekday []struct {
		N   int  `json:"n"`
		Day *int `json:"day"`
	} `json:"by_n_weekday"`
	ByMonth    []int   `json:"by_month"`
	ByMonthDay []int   `json:"by_month_day"`
	End        *string `json:"end"`
	ByYearDay  []int   `json:"by_year_day"`
	Count      *int    `json:"count"`
}

// Return a normalized value for comparison only. The request keeps the
// caller's JSON, including the original time zone and weekday ordering.
func parseScheduledEventRule(raw []byte) (scheduledEventRule, error) {
	return decodeScheduledEventRule(raw, false)
}

// Discord can return fields clients cannot set. Compare only the writable
// part of responses, keeping configuration validation strict.
func decodeScheduledEventRule(raw []byte, response bool) (scheduledEventRule, error) {
	var rule scheduledEventRule
	if !json.Valid(raw) {
		return rule, fmt.Errorf("recurrence_rule_json must be a single valid JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if !response {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(&rule); err != nil {
		return rule, fmt.Errorf("invalid recurrence rule: %w", err)
	}
	if rule.Start.IsZero() || rule.Frequency == nil || *rule.Frequency < eventYearly || *rule.Frequency > eventDaily {
		return rule, fmt.Errorf("specify an RFC 3339 start and a frequency from 0 to 3")
	}
	frequency := *rule.Frequency
	if response {
		rule.End, rule.ByYearDay, rule.Count = nil, nil, nil
	} else if rule.End != nil || rule.ByYearDay != nil || rule.Count != nil {
		return rule, fmt.Errorf("the API does not allow clients to set end, by_year_day or count")
	}
	if rule.Interval == nil {
		rule.Interval = new(1)
	}
	if *rule.Interval != 1 && (frequency != eventWeekly || *rule.Interval != 2) {
		return rule, fmt.Errorf("interval must be 1, or 2 for a weekly event")
	}
	if rule.ByWeekday != nil {
		for _, day := range rule.ByWeekday {
			if day == nil || *day < 0 || *day > 6 {
				return rule, fmt.Errorf("by_weekday entries must be weekdays from 0 to 6")
			}
		}
		slices.SortFunc(rule.ByWeekday, func(a, b *int) int { return *a - *b })
		switch frequency {
		case eventWeekly:
			if len(rule.ByWeekday) != 1 {
				return rule, fmt.Errorf("weekly events allow only one day in by_weekday")
			}
		case eventDaily:
			if !dailyEventWeekdays(rule.ByWeekday) {
				return rule, fmt.Errorf("daily by_weekday must use a supported five-day workweek or two-day weekend")
			}
		default:
			return rule, fmt.Errorf("by_weekday is only available for weekly or daily events")
		}
	}
	if rule.ByNWeekday != nil {
		if frequency != eventMonthly || len(rule.ByNWeekday) != 1 {
			return rule, fmt.Errorf("by_n_weekday must select one weekday in a monthly event")
		}
		nth := rule.ByNWeekday[0]
		if nth.N < 1 || nth.N > 5 || nth.Day == nil || *nth.Day < 0 || *nth.Day > 6 {
			return rule, fmt.Errorf("by_n_weekday requires n from 1 to 5 and day from 0 to 6")
		}
	}
	if rule.ByMonth != nil || rule.ByMonthDay != nil {
		if frequency != eventYearly || len(rule.ByMonth) != 1 || len(rule.ByMonthDay) != 1 {
			return rule, fmt.Errorf("by_month and by_month_day must select a single date in a yearly event")
		}
		month, day := rule.ByMonth[0], rule.ByMonthDay[0]
		// The v10 request schema also accepts -1 for by_month_day.
		if month < 1 || month > 12 || (day != -1 && (day < 1 || day > 31)) {
			return rule, fmt.Errorf("invalid by_month or by_month_day for a yearly event")
		}
	}
	return rule, nil
}

// Discord permits only these weekday sets. The entries are sorted for
// comparison, including the two sets that wrap across Sunday and Monday.
func dailyEventWeekdays(days []*int) bool {
	for _, allowed := range [][]int{{0, 1, 2, 3, 4}, {1, 2, 3, 4, 5}, {0, 1, 2, 3, 6}, {4, 5}, {5, 6}, {0, 6}} {
		if slices.EqualFunc(days, allowed, func(a *int, b int) bool { return *a == b }) {
			return true
		}
	}
	return false
}

// Configuration is strict, whereas an imported or refreshed rule may have
// response-only keys on either side of the comparison.
func sameEventRuleSchedule(prior, raw []byte, priorResponse bool) bool {
	a, err1 := decodeScheduledEventRule(prior, priorResponse)
	b, err2 := decodeScheduledEventRule(raw, true)
	a.Start, b.Start = a.Start.UTC(), b.Start.UTC()
	return err1 == nil && err2 == nil && reflect.DeepEqual(a, b)
}

// Preserve formatting only for a semantically equal rule. A different rule
// or a server-side removal must surface as drift, including after import.
func scheduledEventRuleValue(current types.String, raw json.RawMessage) types.String {
	if len(raw) == 0 || string(raw) == "null" {
		return types.StringNull()
	}
	if known(current) {
		if current.ValueString() == string(raw) {
			return current
		}
		if sameEventRuleSchedule([]byte(current.ValueString()), raw, false) {
			return current
		}
	}
	// Encode the response in stable key order, retaining any API-only fields.
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err == nil {
		if normalized, err := json.Marshal(obj); err == nil {
			return types.StringValue(string(normalized))
		}
	}
	return types.StringValue(string(raw))
}

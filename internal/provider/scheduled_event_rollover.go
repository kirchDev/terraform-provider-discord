package provider

import (
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The resource manages a reference occurrence. Data sources always show the
// wire dates. When the rule is unchanged, compare later occurrences on the
// same calendar date as the reference so time and duration drift stay visible.
func (m *scheduledEventResourceModel) refresh(event scheduledEventAttributes) {
	prior := *m
	m.scheduledEventFields.refresh(event)
	m.CurrentStartTime = keepTimestamp(prior.CurrentStartTime, event.ScheduledStartTime)
	m.CurrentEndTime = eventTimeValue(prior.CurrentEndTime, event.ScheduledEndTime)
	if (event.EntityType == 1 || event.EntityType == 2) && (prior.EntityType.ValueInt64() == 1 || prior.EntityType.ValueInt64() == 2) {
		m.Location = prior.Location
	}
	if !known(m.RecurrenceRuleJSON) {
		return
	}
	// Import has no reference occurrence. Older states have a reference
	// date but may have never read the rule. In both cases, the first API
	// response supplies the schedule used to check the two dates.
	if prior.CurrentStartTime.IsNull() && prior.RecurrenceRuleJSON.IsNull() {
		if prior.ScheduledStartTime.IsNull() {
			rule, err := decodeScheduledEventRule(event.RecurrenceRule, true)
			if err != nil {
				return
			}
			prior.ScheduledStartTime = types.StringValue(rule.Start.Format(time.RFC3339Nano))
		}
		prior.RecurrenceRuleJSON = m.RecurrenceRuleJSON
	}
	if !m.RecurrenceRuleJSON.Equal(prior.RecurrenceRuleJSON) && !sameEventRuleSchedule([]byte(prior.RecurrenceRuleJSON.ValueString()), event.RecurrenceRule, true) {
		return
	}
	prior.CurrentStartTime = m.CurrentStartTime
	days := prior.occurrenceShift(prior.ScheduledStartTime)
	if days == 0 {
		return
	}
	m.ScheduledStartTime = keepTimestamp(prior.ScheduledStartTime, shiftEventTime(m.CurrentStartTime, -days).ValueString())
	m.ScheduledEndTime = eventTimeValue(prior.ScheduledEndTime, strPtrOrNil(shiftEventTime(m.CurrentEndTime, -days)))
}

// Shift only across dates allowed by the same rule. A different configured
// date is an explicit reschedule. Changing a clock time or duration on the
// reference date must target the current occurrence, never an old date.
func (m scheduledEventResourceModel) occurrenceShift(plannedStart types.String) int {
	if !known(m.RecurrenceRuleJSON) || !known(m.CurrentStartTime) || eventTimesEqual(m.ScheduledStartTime, m.CurrentStartTime) {
		return 0
	}
	rule, err := decodeScheduledEventRule([]byte(m.RecurrenceRuleJSON.ValueString()), true)
	if err != nil {
		return 0
	}
	reference, err1 := time.Parse(time.RFC3339, m.ScheduledStartTime.ValueString())
	current, err2 := time.Parse(time.RFC3339, m.CurrentStartTime.ValueString())
	planned, err3 := time.Parse(time.RFC3339, plannedStart.ValueString())
	if err1 != nil || err2 != nil || err3 != nil || !current.After(reference) {
		return 0
	}
	// The API supplies an offset, not a time zone database identifier.
	// Use that offset, independent of the machine's time zone or DST rules.
	_, offset := rule.Start.Zone()
	zone := time.FixedZone("", offset)
	anchor := rule.Start.In(zone)
	from, to := reference.In(zone), current.In(zone)
	if !sameEventDate(from, planned.In(zone)) || !rule.includesDate(anchor, from) || !rule.includesDate(anchor, to) {
		return 0
	}
	return eventDayNumber(to) - eventDayNumber(from)
}

func sameEventDate(a, b time.Time) bool {
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

func eventDayNumber(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

func (rule scheduledEventRule) includesDate(anchor, date time.Time) bool {
	days := eventDayNumber(date) - eventDayNumber(anchor)
	if days < 0 {
		return false
	}
	// Discord numbers weekdays from Monday (0) through Sunday (6).
	weekday := int(date.Weekday()+6) % 7
	switch *rule.Frequency {
	case eventDaily:
		return len(rule.ByWeekday) == 0 || slices.ContainsFunc(rule.ByWeekday, func(day *int) bool { return *day == weekday })
	case eventWeekly:
		day := int(anchor.Weekday()+6) % 7
		weeks := (days + day) / 7
		if len(rule.ByWeekday) > 0 {
			day = *rule.ByWeekday[0]
		}
		return weekday == day && weeks%*rule.Interval == 0
	case eventMonthly:
		if len(rule.ByNWeekday) == 0 {
			return anchor.Day() == date.Day()
		}
		nth := rule.ByNWeekday[0]
		// In Discord's ByNWeekday schema 5 denotes the last such day.
		if nth.N == 5 {
			return weekday == *nth.Day && date.AddDate(0, 0, 7).Month() != date.Month()
		}
		return weekday == *nth.Day && (date.Day()-1)/7+1 == nth.N
	case eventYearly:
		if len(rule.ByMonth) == 0 {
			return anchor.Month() == date.Month() && anchor.Day() == date.Day()
		}
		day := rule.ByMonthDay[0]
		return int(date.Month()) == rule.ByMonth[0] && (day == date.Day() || day == -1 && date.AddDate(0, 0, 1).Month() != date.Month())
	}
	return false
}

func shiftEventTime(value types.String, days int) types.String {
	if days == 0 || !known(value) {
		return value
	}
	t, err := time.Parse(time.RFC3339, value.ValueString())
	if err != nil {
		return value
	}
	return types.StringValue(t.UTC().AddDate(0, 0, days).Format(time.RFC3339Nano))
}

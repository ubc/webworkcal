package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	maxOpenAheadDays = 90  // ignore assignments opening further away than this
	maxDueAheadDays  = 180 // ignore assignments due further away than this
	day              = 24 * time.Hour
)

// Assignment is one WeBWorK problem set that should appear on the calendar.
type Assignment struct {
	Course   string
	SetID    string
	Students int
	Open     time.Time
	Due      time.Time
}

// Key identifies an assignment independent of the student count.
func (a Assignment) Key() string { return a.Course + "-" + a.SetID }

// Summary is the calendar event title: STUDENT_COUNT-COURSE_NAME-ASSIGNMENT_NAME.
func (a Assignment) Summary() string { return fmt.Sprintf("%d-%s", a.Students, a.Key()) }

// CalEvent is the subset of a Google Calendar event the planner cares about.
// Start/End are zero for events without a dateTime (e.g. all-day events).
type CalEvent struct {
	ID      string
	Summary string
	Start   time.Time
	End     time.Time
}

// Update changes an existing event to match an assignment.
type Update struct {
	EventID string
	Summary string
	Start   time.Time
	End     time.Time
}

// Plan is the set of calendar changes needed to match the database.
type Plan struct {
	Updates []Update
	Deletes []CalEvent
	Inserts []Assignment
}

// splitCourseID strips the leading student count from an event summary.
func splitCourseID(summary string) string {
	count, rest, found := strings.Cut(summary, "-")
	if found && count != "" && strings.Trim(count, "0123456789") == "" {
		return rest
	}
	return summary
}

// inWindow reports whether an assignment is close enough to now to be listed.
// Distances are absolute whole days, matching the original PHP behaviour.
func inWindow(now, open, due time.Time) bool {
	return wholeDays(now, open) < maxOpenAheadDays && wholeDays(now, due) < maxDueAheadDays
}

func wholeDays(a, b time.Time) int {
	d := b.Sub(a)
	if d < 0 {
		d = -d
	}
	return int(d / day)
}

// BuildPlan diffs the existing calendar events against the desired assignments.
// Events with no matching assignment (including duplicates) are deleted.
func BuildPlan(existing []CalEvent, desired []Assignment) Plan {
	byKey := make(map[string]Assignment, len(desired))
	for _, a := range desired {
		byKey[a.Key()] = a
	}

	var plan Plan
	matched := make(map[string]bool, len(desired))
	for _, ev := range existing {
		key := splitCourseID(ev.Summary)
		a, ok := byKey[key]
		if !ok || matched[key] {
			plan.Deletes = append(plan.Deletes, ev)
			continue
		}
		matched[key] = true
		if ev.Summary != a.Summary() || !ev.Start.Equal(a.Open) || !ev.End.Equal(a.Due) {
			plan.Updates = append(plan.Updates, Update{
				EventID: ev.ID, Summary: a.Summary(), Start: a.Open, End: a.Due,
			})
		}
	}

	for key, a := range byKey {
		if !matched[key] {
			plan.Inserts = append(plan.Inserts, a)
		}
	}
	sort.Slice(plan.Inserts, func(i, j int) bool { return plan.Inserts[i].Key() < plan.Inserts[j].Key() })
	return plan
}

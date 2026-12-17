package main

import (
	"fmt"
	"regexp"
	"sort"
	"time"
)

const (
	maxOpenAheadDays = 90  // ignore assignments opening further away than this
	maxDueAheadDays  = 180 // ignore assignments due further away than this
	day              = 24 * time.Hour
)

// AssignKey identifies an assignment. Course and set are kept apart: both may
// contain hyphens, so a joined "course-set" string is ambiguous.
type AssignKey struct {
	Course string
	SetID  string
}

// Assignment is one WeBWorK problem set that should appear on the calendar.
type Assignment struct {
	Course   string
	SetID    string
	Students int
	Open     time.Time
	Due      time.Time
}

func (a Assignment) Key() AssignKey { return AssignKey{a.Course, a.SetID} }

// Label is the display form of the key: COURSE_NAME-ASSIGNMENT_NAME.
func (a Assignment) Label() string { return a.Course + "-" + a.SetID }

// Summary is the calendar event title: STUDENT_COUNT-COURSE_NAME-ASSIGNMENT_NAME.
// It is for people; matching uses the ids stored on the event.
func (a Assignment) Summary() string { return fmt.Sprintf("%d-%s", a.Students, a.Label()) }

// CalEvent is the subset of a Google Calendar event the planner cares about.
// Start/End are zero for events without a dateTime (e.g. all-day events).
type CalEvent struct {
	ID      string
	Summary string
	Start   time.Time
	End     time.Time

	// Managed is true for events this tool created: they carry a private marker
	// and the exact course and set. Everything else on the calendar belongs to
	// someone else, unless its title is in this tool's old format (see BuildPlan).
	Managed bool
	Course  string
	SetID   string
}

// Update changes an existing event to match an assignment, and marks it as
// managed so that it is matched by ids from now on.
type Update struct {
	EventID string
	Summary string
	Start   time.Time
	End     time.Time
	Course  string
	SetID   string
}

// Plan is the set of calendar changes needed to match the database.
type Plan struct {
	Updates []Update
	Deletes []CalEvent
	Inserts []Assignment
}

// legacyTitle matches the titles this tool wrote before events were marked:
// STUDENT_COUNT-COURSE-SET, so a number, then at least one more hyphen.
var legacyTitle = regexp.MustCompile(`^\d+-(.+-.+)$`)

// legacyRest returns "COURSE-SET" from an old-format title.
func legacyRest(summary string) (string, bool) {
	m := legacyTitle.FindStringSubmatch(summary)
	if m == nil {
		return "", false
	}
	return m[1], true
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
//
// Only events this tool owns are ever changed or deleted:
//   - marked events, matched by their stored course and set;
//   - unmarked events with an old-format title (N-course-set). These are adopted
//     (marked) when they match an assignment and deleted when they do not, which
//     is what the tool always did to them.
//
// Any other event on the calendar is left alone. A second event for the same
// assignment is a duplicate and is deleted.
func BuildPlan(existing []CalEvent, desired []Assignment) Plan {
	byKey := make(map[AssignKey]Assignment, len(desired))
	byLabel := make(map[string][]AssignKey, len(desired))
	for _, a := range desired {
		byKey[a.Key()] = a
	}
	for k := range byKey {
		label := k.Course + "-" + k.SetID
		byLabel[label] = append(byLabel[label], k)
	}
	for _, keys := range byLabel {
		sort.Slice(keys, func(i, j int) bool { return keys[i].Course < keys[j].Course })
	}

	var plan Plan
	matched := make(map[AssignKey]bool, len(desired))
	update := func(ev CalEvent, a Assignment, force bool) {
		if force || ev.Summary != a.Summary() || !ev.Start.Equal(a.Open) || !ev.End.Equal(a.Due) {
			plan.Updates = append(plan.Updates, Update{
				EventID: ev.ID, Summary: a.Summary(), Start: a.Open, End: a.Due,
				Course: a.Course, SetID: a.SetID,
			})
		}
	}

	// marked events first, so adoption below cannot take their assignments
	for _, ev := range existing {
		if !ev.Managed {
			continue
		}
		key := AssignKey{ev.Course, ev.SetID}
		a, ok := byKey[key]
		if !ok || matched[key] {
			plan.Deletes = append(plan.Deletes, ev)
			continue
		}
		matched[key] = true
		update(ev, a, false)
	}

	for _, ev := range existing {
		if ev.Managed {
			continue
		}
		rest, isLegacy := legacyRest(ev.Summary)
		if !isLegacy {
			continue // not ours
		}
		var adopted bool
		for _, key := range byLabel[rest] {
			if !matched[key] {
				matched[key] = true
				update(ev, byKey[key], true) // always: it needs the marker
				adopted = true
				break
			}
		}
		if !adopted {
			plan.Deletes = append(plan.Deletes, ev)
		}
	}

	for key, a := range byKey {
		if !matched[key] {
			plan.Inserts = append(plan.Inserts, a)
		}
	}
	sort.Slice(plan.Inserts, func(i, j int) bool {
		a, b := plan.Inserts[i], plan.Inserts[j]
		if a.Course != b.Course {
			return a.Course < b.Course
		}
		return a.SetID < b.SetID
	})
	return plan
}

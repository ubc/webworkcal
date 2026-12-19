package main

import (
	"fmt"
	"regexp"
	"sort"
	"time"
	_ "time/tzdata" // the distroless image has no zoneinfo
)

const (
	maxDueAheadDays = 180 // ignore assignments due further away than this
	day             = 24 * time.Hour

	// markerLength is how long each calendar event is. The event ends at the due
	// time, so an assignment shows on its due day only and a 23:59 deadline does
	// not spill into the next day. The open date goes in the description.
	markerLength = 30 * time.Minute

	// Google Calendar event colours (colorId), by class size, so the busiest
	// due dates stand out when picking a maintenance window.
	colorSmall  = "2"  // sage:      under 100 students
	colorMedium = "5"  // banana:    100-199
	colorLarge  = "6"  // tangerine: 200-399
	colorHuge   = "11" // tomato:    400 or more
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

// ColorID is the calendar colour for the class size.
func (a Assignment) ColorID() string {
	switch {
	case a.Students >= 400:
		return colorHuge
	case a.Students >= 200:
		return colorLarge
	case a.Students >= 100:
		return colorMedium
	}
	return colorSmall
}

// Start and End are the calendar event's window: a short marker ending at the due time.
func (a Assignment) Start() time.Time { return a.Due.Add(-markerLength) }
func (a Assignment) End() time.Time   { return a.Due }

// descriptionZone is the zone the description is written in: where the maintenance
// windows are planned, whatever zone the pod runs in.
var descriptionZone = mustLoadZone("America/Vancouver")

func mustLoadZone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// Description tells people when the assignment opens; the event itself only marks the due time.
func (a Assignment) Description() string {
	const layout = "2006-01-02 15:04 MST"
	return fmt.Sprintf("Opens %s; due %s", a.Open.In(descriptionZone).Format(layout), a.Due.In(descriptionZone).Format(layout))
}

// Summary is the calendar event title: STUDENT_COUNT-COURSE_NAME-ASSIGNMENT_NAME.
// It is for people; matching uses the ids stored on the event.
func (a Assignment) Summary() string { return fmt.Sprintf("%d-%s", a.Students, a.Label()) }

// CalEvent is the subset of a Google Calendar event the planner cares about.
// Start/End are zero for events without a dateTime (e.g. all-day events).
type CalEvent struct {
	ID          string
	Summary     string
	Description string
	ColorID     string
	Start       time.Time
	End         time.Time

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
	EventID     string
	Summary     string
	Description string
	ColorID     string
	Start       time.Time
	End         time.Time
	Course      string
	SetID       string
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

// inWindow reports whether an assignment is due close enough to now to be listed.
// The distance is in absolute whole days, as in the original PHP.
func inWindow(now, due time.Time) bool {
	return wholeDays(now, due) < maxDueAheadDays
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
		if force || ev.Summary != a.Summary() || ev.Description != a.Description() || ev.ColorID != a.ColorID() ||
			!ev.Start.Equal(a.Start()) || !ev.End.Equal(a.End()) {
			plan.Updates = append(plan.Updates, Update{
				EventID: ev.ID, Summary: a.Summary(), Description: a.Description(), ColorID: a.ColorID(),
				Start: a.Start(), End: a.End(), Course: a.Course, SetID: a.SetID,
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

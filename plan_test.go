package main

import (
	"strings"
	"testing"
	"time"
)

var (
	open  = time.Date(2026, 2, 1, 8, 0, 0, 0, time.FixedZone("UTC-7", -7*3600))
	due   = time.Date(2026, 2, 8, 23, 59, 0, 0, time.FixedZone("UTC-7", -7*3600))
	later = due.Add(24 * time.Hour)
)

func asg(course, set string, students int, open, due time.Time) Assignment {
	return Assignment{Course: course, SetID: set, Students: students, Open: open, Due: due}
}

// managed is an event this tool created: it carries the marker and the ids.
func managed(id, course, set string, students int, open, due time.Time) CalEvent {
	a := asg(course, set, students, open, due)
	return CalEvent{
		ID: id, Summary: a.Summary(), Description: a.Description(),
		ColorID: a.ColorID(), Start: a.Start(), End: a.End(), Managed: true, Course: course, SetID: set,
	}
}

// legacy is an event from before markers existed: only the title identifies it.
func legacy(id, summary string, open, due time.Time) CalEvent {
	return CalEvent{ID: id, Summary: summary, Start: open, End: due}
}

func updatesByID(p Plan) map[string]Update {
	m := map[string]Update{}
	for _, u := range p.Updates {
		m[u.EventID] = u
	}
	return m
}

func deletedIDs(p Plan) map[string]bool {
	m := map[string]bool{}
	for _, e := range p.Deletes {
		m[e.ID] = true
	}
	return m
}

func TestLegacyRest(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"25-Math100-hw1", "Math100-hw1", true},
		{"298-MATH_V_100_101-WW1", "MATH_V_100_101-WW1", true},
		{"5-MATH-A-hw1", "MATH-A-hw1", true},
		{"MATH_V_100_101-WW1", "", false}, // no count: not ours
		{"Office hours", "", false},
		{"2-hour", "", false}, // needs both a course and a set
		{"25", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := legacyRest(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("legacyRest(%q) = %q,%v want %q,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestInWindow(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	d := 24 * time.Hour
	cases := []struct {
		name string
		due  time.Time
		want bool
	}{
		{"inside", now.Add(20 * d), true},
		{"due too far out", now.Add(180 * d), false},
		{"just inside", now.Add(179 * d), true},
	}
	for _, c := range cases {
		if got := inWindow(now, c.due); got != c.want {
			t.Errorf("%s: inWindow = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestColorBySize(t *testing.T) {
	cases := []struct {
		students int
		want     string
	}{
		{0, colorSmall}, {99, colorSmall},
		{100, colorMedium}, {199, colorMedium},
		{200, colorLarge}, {399, colorLarge},
		{400, colorHuge}, {902, colorHuge},
	}
	for _, c := range cases {
		if got := asg("A", "hw1", c.students, open, due).ColorID(); got != c.want {
			t.Errorf("%d students: colour %q, want %q", c.students, got, c.want)
		}
	}
}

func TestColorFollowsClassSize(t *testing.T) {
	ev := managed("1", "A", "hw1", 150, open, due) // medium
	p := BuildPlan([]CalEvent{ev}, []Assignment{asg("A", "hw1", 450, open, due)})
	u, ok := updatesByID(p)["1"]
	if !ok || u.ColorID != colorHuge {
		t.Errorf("a class that grew into a bigger band must be recoloured: %+v", p.Updates)
	}
	// same band, different count: only the title changes, the colour is kept
	p = BuildPlan([]CalEvent{ev}, []Assignment{asg("A", "hw1", 151, open, due)})
	if u := updatesByID(p)["1"]; u.ColorID != colorMedium {
		t.Errorf("colour = %q, want %q", u.ColorID, colorMedium)
	}
}

func TestMarkerWindowEndsAtDueTime(t *testing.T) {
	a := asg("A", "hw1", 3, open, due)
	if !a.End().Equal(due) {
		t.Errorf("End = %v, want the due time %v", a.End(), due)
	}
	if got := a.End().Sub(a.Start()); got != markerLength {
		t.Errorf("marker length = %v, want %v", got, markerLength)
	}
	// a 23:59 deadline must stay on its own day
	if a.Start().Day() != due.Day() {
		t.Errorf("marker starts on day %d, want %d", a.Start().Day(), due.Day())
	}
}

func TestDescriptionCarriesOpenAndDue(t *testing.T) {
	d := asg("A", "hw1", 3, open, due).Description()
	for _, want := range []string{"Opens 2026-02-01 07:00 PST", "due 2026-02-08 22:59 PST"} {
		if !strings.Contains(d, want) {
			t.Errorf("description %q lacks %q", d, want)
		}
	}
}

func TestLongSpanEventIsShortenedOnce(t *testing.T) {
	a := asg("A", "hw1", 10, open, due)
	long := managed("1", "A", "hw1", 10, open, due)
	long.Start, long.End, long.Description = open, due, "" // what the old tool wrote
	p := BuildPlan([]CalEvent{long}, []Assignment{a})
	u, ok := updatesByID(p)["1"]
	if !ok || !u.Start.Equal(a.Start()) || !u.End.Equal(due) || u.Description != a.Description() {
		t.Fatalf("want the event shortened with a description, got %+v", p.Updates)
	}
	if p := BuildPlan([]CalEvent{managed("1", "A", "hw1", 10, open, due)}, []Assignment{a}); len(p.Updates) != 0 {
		t.Errorf("a marker already in place must be left alone: %+v", p.Updates)
	}
}

func TestOpenDateChangeUpdatesDescription(t *testing.T) {
	ev := managed("1", "A", "hw1", 10, open, due)
	p := BuildPlan([]CalEvent{ev}, []Assignment{asg("A", "hw1", 10, open.Add(-24*time.Hour), due)})
	if len(p.Updates) != 1 {
		t.Errorf("a new open date must refresh the description: %+v", p.Updates)
	}
}

func TestBuildPlanManagedEvents(t *testing.T) {
	desired := []Assignment{
		asg("A", "hw1", 10, open, due),   // unchanged
		asg("B", "hw1", 20, open, later), // due date changed
		asg("C", "hw1", 31, open, due),   // student count changed
		asg("D", "hw1", 5, open, due),    // new
	}
	existing := []CalEvent{
		managed("1", "A", "hw1", 10, open, due),
		managed("2", "B", "hw1", 20, open, due),
		managed("3", "C", "hw1", 30, open, due),
		managed("4", "gone", "hw1", 9, open, due), // no longer wanted
		managed("5", "A", "hw1", 10, open, due),   // duplicate of 1
	}

	p := BuildPlan(existing, desired)

	ups := updatesByID(p)
	if len(ups) != 2 {
		t.Fatalf("want 2 updates, got %+v", p.Updates)
	}
	if u := ups["2"]; !u.End.Equal(later) {
		t.Errorf("event 2 end = %v, want %v", u.End, later)
	}
	if u := ups["3"]; u.Summary != "31-C-hw1" {
		t.Errorf("event 3 summary = %q", u.Summary)
	}
	del := deletedIDs(p)
	if len(del) != 2 || !del["4"] || !del["5"] {
		t.Errorf("want events 4 and 5 deleted, got %v", del)
	}
	if len(p.Inserts) != 1 || p.Inserts[0].Course != "D" {
		t.Errorf("want one insert for D, got %+v", p.Inserts)
	}
}

func TestBuildPlanNeverTouchesForeignEvents(t *testing.T) {
	existing := []CalEvent{
		legacy("1", "manual event", open, due),
		legacy("2", "Office hours", open, due),
		legacy("3", "2-hour", open, due), // starts with a number, but not count-course-set
		legacy("4", "team-sync-notes", open, due),
		{ID: "5"}, // all-day event: no summary, no times
	}
	p := BuildPlan(existing, nil)
	if len(p.Deletes) != 0 || len(p.Updates) != 0 || len(p.Inserts) != 0 {
		t.Errorf("foreign events must be left alone: %+v", p)
	}
}

func TestBuildPlanMarkedEventIsMatchedByIDsNotTitle(t *testing.T) {
	// the title was edited by hand, but the marker still says what it is
	ev := managed("1", "A", "hw1", 10, open, due)
	ev.Summary = "my own title"
	p := BuildPlan([]CalEvent{ev}, []Assignment{asg("A", "hw1", 10, open, due)})
	ups := updatesByID(p)
	if len(p.Deletes) != 0 || len(p.Inserts) != 0 || ups["1"].Summary != "10-A-hw1" {
		t.Errorf("want the title restored, nothing else: %+v", p)
	}
}

func TestBuildPlanAdoptsLegacyEvents(t *testing.T) {
	desired := []Assignment{
		asg("A", "hw1", 10, open, due),
		asg("B", "hw1", 20, open, later),
	}
	existing := []CalEvent{
		legacy("1", "10-A-hw1", open, due),
		legacy("2", "20-B-hw1", open, due),   // adopted and its due date fixed
		legacy("3", "7-gone-hw1", open, due), // tool format, no assignment: stale
		legacy("4", "10-A-hw1", open, due),   // legacy duplicate
	}
	p := BuildPlan(existing, desired)

	ups := updatesByID(p)
	if len(ups) != 2 {
		t.Fatalf("want events 1 and 2 adopted, got %+v", p.Updates)
	}
	if u := ups["1"]; u.Course != "A" || u.SetID != "hw1" {
		t.Errorf("event 1 not marked with its ids: %+v", u)
	}
	if u := ups["2"]; u.Course != "B" || !u.End.Equal(later) {
		t.Errorf("event 2: %+v", u)
	}
	del := deletedIDs(p)
	if len(del) != 2 || !del["3"] || !del["4"] {
		t.Errorf("want stale 3 and duplicate 4 deleted, got %v", del)
	}
	if len(p.Inserts) != 0 {
		t.Errorf("adoption must not create duplicates: %+v", p.Inserts)
	}
}

func TestBuildPlanLegacyAdoptionDoesNotStealAManagedEventsAssignment(t *testing.T) {
	// A already has a marked event, so a legacy twin is a duplicate, not a new owner
	existing := []CalEvent{
		managed("1", "A", "hw1", 10, open, due),
		legacy("2", "10-A-hw1", open, due),
	}
	p := BuildPlan(existing, []Assignment{asg("A", "hw1", 10, open, due)})
	if del := deletedIDs(p); len(del) != 1 || !del["2"] || len(p.Updates) != 0 {
		t.Errorf("want only the legacy twin deleted: %+v", p)
	}
}

// MATH/A-hw1 and MATH-A/hw1 both render as "MATH-A-hw1". They are different
// assignments and must stay different events.
func TestBuildPlanHyphenatedNamesDoNotCollide(t *testing.T) {
	desired := []Assignment{
		asg("MATH", "A-hw1", 5, open, due),
		asg("MATH-A", "hw1", 6, open, due),
	}

	t.Run("both are inserted", func(t *testing.T) {
		p := BuildPlan(nil, desired)
		if len(p.Inserts) != 2 {
			t.Errorf("want 2 inserts, got %+v", p.Inserts)
		}
	})

	t.Run("marked events stay separate", func(t *testing.T) {
		existing := []CalEvent{
			managed("1", "MATH", "A-hw1", 5, open, due),
			managed("2", "MATH-A", "hw1", 6, open, due),
		}
		p := BuildPlan(existing, desired)
		if len(p.Updates)+len(p.Deletes)+len(p.Inserts) != 0 {
			t.Errorf("want no changes, got %+v", p)
		}
	})

	t.Run("one legacy event is adopted by one, the other is inserted", func(t *testing.T) {
		p := BuildPlan([]CalEvent{legacy("1", "5-MATH-A-hw1", open, due)}, desired)
		if len(p.Updates) != 1 || len(p.Inserts) != 1 || len(p.Deletes) != 0 {
			t.Errorf("want 1 adoption + 1 insert, got %+v", p)
		}
	})
}

func TestBuildPlanEqualInstantsDifferentZones(t *testing.T) {
	ev := managed("1", "A", "x", 1, open.UTC(), due.UTC())
	p := BuildPlan([]CalEvent{ev}, []Assignment{asg("A", "x", 1, open, due)})
	if len(p.Updates)+len(p.Deletes)+len(p.Inserts) != 0 {
		t.Errorf("same instants in another zone should be a no-op: %+v", p)
	}
}

func TestBuildPlanManagedAllDayEventIsRewritten(t *testing.T) {
	// someone turned a managed event into an all-day event: no dateTime to compare
	ev := CalEvent{ID: "1", Summary: "1-A-x", Managed: true, Course: "A", SetID: "x"}
	p := BuildPlan([]CalEvent{ev}, []Assignment{asg("A", "x", 1, open, due)})
	if len(p.Updates) != 1 {
		t.Errorf("want 1 update, got %+v", p)
	}
}

package main

import (
	"testing"
	"time"
)

var vancouver = mustLoc("America/Vancouver")

func mustLoc(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

func TestSplitCourseID(t *testing.T) {
	cases := map[string]string{
		"25-Math100-hw1":         "Math100-hw1",
		"298-MATH_V_100_101-WW1": "MATH_V_100_101-WW1",
		"MATH_V_100_101-WW1":     "MATH_V_100_101-WW1",
		"Office hours":           "Office hours",
		"Math100-hw1":            "Math100-hw1",
		"Math-100-hw1":           "Math-100-hw1",
		"25":                     "25",
		"":                       "",
	}
	for in, want := range cases {
		if got := splitCourseID(in); got != want {
			t.Errorf("splitCourseID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInWindow(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	cases := []struct {
		name      string
		open, due time.Time
		want      bool
	}{
		{"inside", now.Add(10 * day), now.Add(20 * day), true},
		{"opens too far out", now.Add(90 * day), now.Add(100 * day), false},
		{"due too far out", now.Add(10 * day), now.Add(180 * day), false},
		{"just inside", now.Add(89 * day), now.Add(179 * day), true},
		{"opened recently", now.Add(-30 * day), now.Add(5 * day), true},
		{"opened long ago", now.Add(-200 * day), now.Add(5 * day), false},
	}
	for _, c := range cases {
		if got := inWindow(now, c.open, c.due); got != c.want {
			t.Errorf("%s: inWindow = %v, want %v", c.name, got, c.want)
		}
	}
}

func asg(course, set string, students int, open, due time.Time) Assignment {
	return Assignment{Course: course, SetID: set, Students: students, Open: open, Due: due}
}

func TestBuildPlan(t *testing.T) {
	open := time.Date(2026, 2, 1, 8, 0, 0, 0, vancouver)
	due := time.Date(2026, 2, 8, 23, 59, 0, 0, vancouver)
	later := due.Add(24 * time.Hour)

	desired := []Assignment{
		asg("A", "hw1", 10, open, due),   // unchanged
		asg("B", "hw1", 20, open, later), // due date changed
		asg("C", "hw1", 31, open, due),   // student count changed
		asg("D", "hw1", 5, open, due),    // new
	}
	existing := []CalEvent{
		{ID: "1", Summary: "10-A-hw1", Start: open, End: due},
		{ID: "2", Summary: "20-B-hw1", Start: open, End: due},
		{ID: "3", Summary: "30-C-hw1", Start: open, End: due},
		{ID: "4", Summary: "9-gone-hw1", Start: open, End: due},   // no longer wanted
		{ID: "5", Summary: "10-A-hw1", Start: open, End: due},     // duplicate of 1
		{ID: "6", Summary: "manual event", Start: open, End: due}, // foreign event
	}

	p := BuildPlan(existing, desired)

	updates := map[string]Update{}
	for _, u := range p.Updates {
		updates[u.EventID] = u
	}
	if len(updates) != 2 {
		t.Fatalf("want 2 updates, got %d: %+v", len(updates), p.Updates)
	}
	if u := updates["2"]; !u.End.Equal(later) || u.Summary != "20-B-hw1" {
		t.Errorf("event 2 update wrong: %+v", u)
	}
	if u := updates["3"]; u.Summary != "31-C-hw1" {
		t.Errorf("event 3 summary not refreshed: %+v", u)
	}

	deleted := map[string]bool{}
	for _, e := range p.Deletes {
		deleted[e.ID] = true
	}
	for _, id := range []string{"4", "5", "6"} {
		if !deleted[id] {
			t.Errorf("event %s should be deleted", id)
		}
	}
	if len(deleted) != 3 {
		t.Errorf("want 3 deletes, got %v", deleted)
	}

	if len(p.Inserts) != 1 || p.Inserts[0].Key() != "D-hw1" {
		t.Errorf("want one insert D-hw1, got %+v", p.Inserts)
	}
}

func TestBuildPlanEqualInstantsDifferentZones(t *testing.T) {
	open := time.Date(2026, 2, 1, 8, 0, 0, 0, vancouver)
	due := open.Add(time.Hour)
	existing := []CalEvent{{ID: "1", Summary: "1-A-x", Start: open.UTC(), End: due.UTC()}}
	p := BuildPlan(existing, []Assignment{asg("A", "x", 1, open, due)})
	if len(p.Updates)+len(p.Deletes)+len(p.Inserts) != 0 {
		t.Errorf("same instants in another zone should be a no-op: %+v", p)
	}
}

func TestBuildPlanAllDayEventIsRewritten(t *testing.T) {
	open := time.Date(2026, 2, 1, 8, 0, 0, 0, vancouver)
	due := open.Add(time.Hour)
	// all-day events have no dateTime, so Start/End are zero
	existing := []CalEvent{{ID: "1", Summary: "1-A-x"}}
	p := BuildPlan(existing, []Assignment{asg("A", "x", 1, open, due)})
	if len(p.Updates) != 1 {
		t.Errorf("want 1 update, got %+v", p)
	}
}

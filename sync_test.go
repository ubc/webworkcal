package main

import (
	"context"
	"testing"
	"time"
)

// An assignment that expires while the database query runs is dropped by the
// procedure (it filters on its own, later, clock). Listing calendar events from
// an earlier instant would still include its event, find no assignment for it
// and delete it. The listing must start after the query has finished.
func TestSyncDoesNotDeleteEventThatExpiredDuringTheQuery(t *testing.T) {
	t0 := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	clock := t0
	expiring := CalEvent{ID: "1", Summary: "5-A-hw1", Start: t0.Add(-time.Hour), End: t0.Add(30 * time.Second)}

	var fetchedAt, listedFrom time.Time
	var applied Plan
	err := syncCalendar(context.Background(), syncDeps{
		now: func() time.Time { return clock },
		fetch: func(_ context.Context, now time.Time) ([]Assignment, error) {
			fetchedAt = now
			clock = clock.Add(time.Minute) // the query takes a while; the assignment expires meanwhile
			return nil, nil                // so the procedure no longer returns it
		},
		list: func(_ context.Context, from time.Time) ([]CalEvent, error) {
			listedFrom = from
			if expiring.End.After(from) { // what the calendar's timeMin filter does
				return []CalEvent{expiring}, nil
			}
			return nil, nil
		},
		apply: func(_ context.Context, p Plan) int { applied = p; return 0 },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !listedFrom.After(fetchedAt) {
		t.Errorf("events were listed from %v, which is not after the query started at %v", listedFrom, fetchedAt)
	}
	if len(applied.Deletes) != 0 {
		t.Errorf("an event that ended during the query was deleted: %+v", applied.Deletes)
	}
}

func TestSyncReportsFailedOperations(t *testing.T) {
	err := syncCalendar(context.Background(), syncDeps{
		now:   time.Now,
		fetch: func(context.Context, time.Time) ([]Assignment, error) { return nil, nil },
		list:  func(context.Context, time.Time) ([]CalEvent, error) { return nil, nil },
		apply: func(context.Context, Plan) int { return 2 },
	})
	if err == nil {
		t.Error("want an error when calendar operations failed")
	}
}

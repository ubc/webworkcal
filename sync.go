package main

import (
	"context"
	"fmt"
	"time"
)

// syncDeps are the moving parts of one sync run, injectable so the ordering of
// the steps can be tested.
type syncDeps struct {
	now   func() time.Time
	fetch func(ctx context.Context, now time.Time) ([]Assignment, error)
	list  func(ctx context.Context, from time.Time) ([]CalEvent, error)
	apply func(ctx context.Context, p Plan) (failures int)
}

// syncCalendar makes the calendar match the database.
func syncCalendar(ctx context.Context, d syncDeps) error {
	assignments, err := d.fetch(ctx, d.now())
	if err != nil {
		return err
	}

	// List calendar events only after the database query has finished.
	// assignment_due() drops assignments whose due date has passed at the moment
	// it runs. Listing from an instant before that would include an event that
	// ended in between, find no assignment for it and delete it.
	existing, err := d.list(ctx, d.now())
	if err != nil {
		return err
	}

	plan := BuildPlan(existing, assignments)
	if failures := d.apply(ctx, plan); failures > 0 {
		return fmt.Errorf("%d calendar operation(s) failed", failures)
	}
	return nil
}

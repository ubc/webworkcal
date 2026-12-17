// Command webworkcal syncs WeBWorK assignment due dates to a Google Calendar.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"
	_ "time/tzdata" // the distroless runtime image ships no zoneinfo
)

func main() {
	log.SetFlags(0)
	if err := run(context.Background()); err != nil {
		log.Fatalf("Error: %v", err)
	}
}

func run(ctx context.Context) error {
	cfg, err := LoadConfig(osGetenv)
	if err != nil {
		return err
	}
	if err := checkCredentials(osGetenv); err != nil {
		return err
	}

	now := time.Now()
	assignments, err := FetchAssignments(ctx, cfg, now)
	if err != nil {
		return err
	}

	svc, err := NewCalendarService(ctx)
	if err != nil {
		return err
	}
	existing, err := ListFutureEvents(ctx, svc, cfg.CalendarID, now)
	if err != nil {
		return err
	}

	plan := BuildPlan(existing, assignments)
	if failures := Apply(ctx, svc, cfg.CalendarID, plan); failures > 0 {
		return fmt.Errorf("%d calendar operation(s) failed", failures)
	}
	fmt.Fprintln(os.Stdout, "Done.")
	return nil
}

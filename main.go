// Command webworkcal syncs WeBWorK assignment due dates to a Google Calendar.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// runTimeout bounds one whole run. A hung run would otherwise block every
// later one when the scheduler forbids overlapping runs.
const runTimeout = 15 * time.Minute

func main() {
	log.SetFlags(0)
	os.Exit(realMain())
}

func realMain() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	if err := run(ctx); err != nil {
		log.Printf("Error: %v", err)
		return 1
	}
	fmt.Println("Done.")
	return 0
}

func run(ctx context.Context) error {
	cfg, err := LoadConfig(osGetenv)
	if err != nil {
		return err
	}
	if err := checkCredentials(osGetenv); err != nil {
		return err
	}
	svc, err := NewCalendarService(ctx)
	if err != nil {
		return err
	}
	retry := defaultRetryer()

	return syncCalendar(ctx, syncDeps{
		now: time.Now,
		fetch: func(ctx context.Context, now time.Time) ([]Assignment, error) {
			return FetchAssignments(ctx, cfg, now)
		},
		list: func(ctx context.Context, from time.Time) ([]CalEvent, error) {
			return ListFutureEvents(ctx, svc, cfg.CalendarID, from, retry)
		},
		apply: func(ctx context.Context, p Plan) int {
			return Apply(ctx, svc, cfg.CalendarID, p, retry)
		},
	})
}

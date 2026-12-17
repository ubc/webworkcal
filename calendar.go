package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"google.golang.org/api/calendar/v3"
	"google.golang.org/api/option"
)

const (
	eventLocation = "UBC WeBWorK"
	listPageSize  = 250
)

// NewCalendarService authenticates with Application Default Credentials
// (GOOGLE_APPLICATION_CREDENTIALS) and returns a Calendar client.
func NewCalendarService(ctx context.Context) (*calendar.Service, error) {
	svc, err := calendar.NewService(ctx, option.WithScopes(calendar.CalendarScope))
	if err != nil {
		return nil, fmt.Errorf("create calendar service: %w", err)
	}
	return svc, nil
}

// ListFutureEvents returns all events ending after now, across all result pages.
func ListFutureEvents(ctx context.Context, svc *calendar.Service, calendarID string, now time.Time) ([]CalEvent, error) {
	var events []CalEvent
	call := svc.Events.List(calendarID).
		MaxResults(listPageSize).
		TimeMin(now.Format(time.RFC3339)).
		SingleEvents(true).
		Context(ctx)
	err := call.Pages(ctx, func(page *calendar.Events) error {
		for _, it := range page.Items {
			events = append(events, toCalEvent(it))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list calendar events: %w", err)
	}
	return events, nil
}

func toCalEvent(it *calendar.Event) CalEvent {
	ev := CalEvent{ID: it.Id, Summary: it.Summary}
	if it.Start != nil {
		ev.Start, _ = time.Parse(time.RFC3339, it.Start.DateTime)
	}
	if it.End != nil {
		ev.End, _ = time.Parse(time.RFC3339, it.End.DateTime)
	}
	return ev
}

// Apply executes the plan and returns the number of operations that failed.
// A failing operation is logged and does not stop the remaining ones.
func Apply(ctx context.Context, svc *calendar.Service, calendarID string, plan Plan) (failures int) {
	for _, u := range plan.Updates {
		patch := &calendar.Event{
			Summary: u.Summary,
			Start:   &calendar.EventDateTime{DateTime: u.Start.Format(time.RFC3339)},
			End:     &calendar.EventDateTime{DateTime: u.End.Format(time.RFC3339)},
		}
		if _, err := svc.Events.Patch(calendarID, u.EventID, patch).Context(ctx).Do(); err != nil {
			log.Printf("Updating event %s failed: %v", u.Summary, err)
			failures++
			continue
		}
		fmt.Printf("Event %s has been updated!\n", u.Summary)
	}

	for _, ev := range plan.Deletes {
		if err := svc.Events.Delete(calendarID, ev.ID).Context(ctx).Do(); err != nil {
			log.Printf("Deleting event %s failed: %v", ev.Summary, err)
			failures++
			continue
		}
		fmt.Printf("Event %s has been deleted!\n", ev.Summary)
	}

	for _, a := range plan.Inserts {
		ev := &calendar.Event{
			Summary:  a.Summary(),
			Location: eventLocation,
			Start:    &calendar.EventDateTime{DateTime: a.Open.Format(time.RFC3339)},
			End:      &calendar.EventDateTime{DateTime: a.Due.Format(time.RFC3339)},
		}
		if _, err := svc.Events.Insert(calendarID, ev).Context(ctx).Do(); err != nil {
			log.Printf("Adding event %s failed: %v", a.Key(), err)
			failures++
			continue
		}
		fmt.Printf("Event %s has been added!\n", a.Key())
	}
	return failures
}

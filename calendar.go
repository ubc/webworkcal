package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"google.golang.org/api/calendar/v3"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

const (
	eventLocation = "UBC WeBWorK"
	listPageSize  = 250

	// Private extended properties: invisible in the calendar UI and not copied
	// to guests. They tell the tool's own events apart from anyone else's.
	propMarker = "webworkcal"
	propCourse = "webworkcal_course"
	propSet    = "webworkcal_set"
)

func markerProps(course, setID string) *calendar.EventExtendedProperties {
	return &calendar.EventExtendedProperties{Private: map[string]string{
		propMarker: "1", propCourse: course, propSet: setID,
	}}
}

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
// Each page is fetched with retries, so a transient error does not restart the
// listing and duplicate earlier pages.
func ListFutureEvents(ctx context.Context, svc *calendar.Service, calendarID string, now time.Time, r retryer) ([]CalEvent, error) {
	var events []CalEvent
	call := svc.Events.List(calendarID).
		MaxResults(listPageSize).
		TimeMin(now.Format(time.RFC3339)).
		SingleEvents(true).
		Context(ctx)
	for {
		var page *calendar.Events
		err := r.do(ctx, func(c context.Context) (err error) {
			page, err = call.Context(c).Do()
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("list calendar events: %w", err)
		}
		for _, it := range page.Items {
			events = append(events, toCalEvent(it))
		}
		if page.NextPageToken == "" {
			return events, nil
		}
		call.PageToken(page.NextPageToken)
	}
}

// newEventID returns a random id in Google Calendar's allowed alphabet
// (lowercase a-v and 0-9, 5 to 1024 characters).
func newEventID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Errorf("read random bytes: %w", err)) // crypto/rand does not fail on supported platforms
	}
	return hex.EncodeToString(b)
}

func isConflict(err error) bool {
	var apiErr *googleapi.Error
	return errors.As(err, &apiErr) && apiErr.Code == http.StatusConflict
}

func toCalEvent(it *calendar.Event) CalEvent {
	ev := CalEvent{ID: it.Id, Summary: it.Summary, Description: it.Description, ColorID: it.ColorId}
	if p := it.ExtendedProperties; p != nil && p.Private[propMarker] == "1" {
		ev.Managed = true
		ev.Course, ev.SetID = p.Private[propCourse], p.Private[propSet]
	}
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
func Apply(ctx context.Context, svc *calendar.Service, calendarID string, plan Plan, r retryer) (failures int) {
	for _, u := range plan.Updates {
		patch := &calendar.Event{
			Summary:            u.Summary,
			Description:        u.Description,
			ColorId:            u.ColorID,
			ExtendedProperties: markerProps(u.Course, u.SetID),
			Start:              &calendar.EventDateTime{DateTime: u.Start.Format(time.RFC3339)},
			End:                &calendar.EventDateTime{DateTime: u.End.Format(time.RFC3339)},
		}
		err := r.do(ctx, func(c context.Context) error {
			_, err := svc.Events.Patch(calendarID, u.EventID, patch).Context(c).Do()
			return err
		})
		if err != nil {
			log.Printf("Updating event %s failed: %v", u.Summary, err)
			failures++
			continue
		}
		fmt.Printf("Event %s has been updated!\n", u.Summary)
	}

	for _, ev := range plan.Deletes {
		err := r.do(ctx, func(c context.Context) error {
			return svc.Events.Delete(calendarID, ev.ID).Context(c).Do()
		})
		if err != nil {
			log.Printf("Deleting event %s failed: %v", ev.Summary, err)
			failures++
			continue
		}
		fmt.Printf("Event %s has been deleted!\n", ev.Summary)
	}

	for _, a := range plan.Inserts {
		ev := &calendar.Event{
			// A client-chosen id that stays the same across retries makes the
			// insert idempotent: if an attempt was committed but its response
			// was lost, the retry gets 409 instead of creating a second event.
			Id:                 newEventID(),
			Summary:            a.Summary(),
			Description:        a.Description(),
			ColorId:            a.ColorID(),
			Location:           eventLocation,
			ExtendedProperties: markerProps(a.Course, a.SetID),
			Start:              &calendar.EventDateTime{DateTime: a.Start().Format(time.RFC3339)},
			End:                &calendar.EventDateTime{DateTime: a.End().Format(time.RFC3339)},
		}
		attempts := 0
		err := r.do(ctx, func(c context.Context) error {
			attempts++
			_, err := svc.Events.Insert(calendarID, ev).Context(c).Do()
			if attempts > 1 && isConflict(err) {
				return nil // our own earlier attempt was committed; the id is random, so nobody else can own it
			}
			return err
		})
		if err != nil {
			log.Printf("Adding event %s failed: %v", a.Label(), err)
			failures++
			continue
		}
		fmt.Printf("Event %s has been added!\n", a.Label())
	}
	return failures
}

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"google.golang.org/api/calendar/v3"
	"google.golang.org/api/option"
)

// fakeCalendar is a minimal in-memory Google Calendar API.
type fakeCalendar struct {
	mu     sync.Mutex
	events map[string]map[string]any

	// failure injection
	insertCommitThen503 int // next N inserts are stored but answered 503
	insertAlways403     bool
	failListCall        int // the Nth list request answers 503 (1-based, 0 = never)

	pageSize    int
	listCalls   int
	insertCalls int
}

func newFakeCalendar(t *testing.T) (*fakeCalendar, *calendar.Service) {
	t.Helper()
	f := &fakeCalendar{events: map[string]map[string]any{}, pageSize: 2}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /calendars/{cal}/events", f.insert)
	mux.HandleFunc("GET /calendars/{cal}/events", f.list)
	mux.HandleFunc("PATCH /calendars/{cal}/events/{id}", f.patch)
	mux.HandleFunc("DELETE /calendars/{cal}/events/{id}", f.remove)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	svc, err := calendar.NewService(context.Background(),
		option.WithEndpoint(srv.URL+"/"), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	return f, svc
}

func apiError(w http.ResponseWriter, code int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
		"code": code, "message": reason, "errors": []map[string]string{{"reason": reason}},
	}})
}

func (f *fakeCalendar) insert(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.insertCalls++
	if f.insertAlways403 {
		apiError(w, 403, "forbidden")
		return
	}
	var ev map[string]any
	json.NewDecoder(r.Body).Decode(&ev)
	id, _ := ev["id"].(string)
	if id == "" {
		id = "server" + strconv.Itoa(len(f.events))
		ev["id"] = id
	}
	if _, exists := f.events[id]; exists {
		apiError(w, 409, "duplicate")
		return
	}
	f.events[id] = ev
	if f.insertCommitThen503 > 0 {
		f.insertCommitThen503--
		apiError(w, 503, "backendError")
		return
	}
	json.NewEncoder(w).Encode(ev)
}

func (f *fakeCalendar) list(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listCalls++
	if f.failListCall == f.listCalls {
		apiError(w, 503, "backendError")
		return
	}
	ids := make([]string, 0, len(f.events))
	for id := range f.events {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	from, _ := strconv.Atoi(r.URL.Query().Get("pageToken"))
	to := from + f.pageSize
	resp := map[string]any{}
	if to < len(ids) {
		resp["nextPageToken"] = strconv.Itoa(to)
	} else {
		to = len(ids)
	}
	items := []map[string]any{}
	for _, id := range ids[from:to] {
		items = append(items, f.events[id])
	}
	resp["items"] = items
	json.NewEncoder(w).Encode(resp)
}

func (f *fakeCalendar) patch(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ev, ok := f.events[r.PathValue("id")]
	if !ok {
		apiError(w, 404, "notFound")
		return
	}
	var p map[string]any
	json.NewDecoder(r.Body).Decode(&p)
	for k, v := range p {
		ev[k] = v
	}
	json.NewEncoder(w).Encode(ev)
}

func (f *fakeCalendar) remove(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.events[r.PathValue("id")]; !ok {
		apiError(w, 404, "notFound")
		return
	}
	delete(f.events, r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeCalendar) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events)
}

func instantRetryer() retryer {
	return retryer{retries: 5, delay: time.Millisecond, timeout: 5 * time.Second,
		sleep: func(context.Context, time.Duration) error { return nil }}
}

func insertPlan(keys ...string) Plan {
	open := time.Date(2026, 2, 1, 8, 0, 0, 0, time.UTC)
	var p Plan
	for _, k := range keys {
		p.Inserts = append(p.Inserts, Assignment{Course: k, SetID: "hw1", Students: 3, Open: open, Due: open.Add(time.Hour)})
	}
	return p
}

func TestInsertIsNotDuplicatedWhenServerCommitsThenAnswers503(t *testing.T) {
	f, svc := newFakeCalendar(t)
	f.insertCommitThen503 = 1 // the first attempt is stored, but the caller sees a 503

	failures := Apply(context.Background(), svc, "cal", insertPlan("A"), instantRetryer())

	if failures != 0 {
		t.Errorf("the insert did succeed server-side, want 0 failures, got %d", failures)
	}
	if f.count() != 1 {
		t.Errorf("want exactly 1 event, got %d (a retry duplicated it)", f.count())
	}
	if f.insertCalls != 2 {
		t.Errorf("want 2 insert calls (the failed one and the retry), got %d", f.insertCalls)
	}
}

func TestInsertSendsValidClientEventID(t *testing.T) {
	f, svc := newFakeCalendar(t)
	Apply(context.Background(), svc, "cal", insertPlan("A", "B"), instantRetryer())

	valid := regexp.MustCompile(`^[0-9a-v]+$`) // Google's event id alphabet; length must be 5-1024
	if f.count() != 2 {
		t.Fatalf("want 2 events, got %d", f.count())
	}
	for id := range f.events {
		if !valid.MatchString(id) || len(id) < 5 || len(id) > 1024 {
			t.Errorf("event id %q is not a valid Google Calendar id", id)
		}
	}
}

func TestInsertPermanentErrorIsReportedNotRetried(t *testing.T) {
	f, svc := newFakeCalendar(t)
	f.insertAlways403 = true

	failures := Apply(context.Background(), svc, "cal", insertPlan("A", "B"), instantRetryer())

	if failures != 2 || f.insertCalls != 2 {
		t.Errorf("want 2 failures after 2 calls, got failures=%d calls=%d", failures, f.insertCalls)
	}
}

func TestListFuturePagesAreNotDuplicatedByARetry(t *testing.T) {
	f, svc := newFakeCalendar(t)
	Apply(context.Background(), svc, "cal", insertPlan("A", "B", "C", "D", "E"), instantRetryer())
	f.failListCall = 2 // the second page fails once

	events, err := ListFutureEvents(context.Background(), svc, "cal", time.Now(), instantRetryer())
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 5 {
		t.Errorf("want 5 events across 3 pages, got %d", len(events))
	}
	seen := map[string]bool{}
	for _, e := range events {
		if seen[e.ID] {
			t.Errorf("event %s listed twice", e.ID)
		}
		seen[e.ID] = true
	}
}

func TestInsertWritesDueMarkerAndDescription(t *testing.T) {
	_, svc := newFakeCalendar(t)
	a := asg("A", "hw1", 250, open, due)
	Apply(context.Background(), svc, "cal", Plan{Inserts: []Assignment{a}}, instantRetryer())

	events, err := ListFutureEvents(context.Background(), svc, "cal", time.Time{}, instantRetryer())
	if err != nil || len(events) != 1 {
		t.Fatalf("setup: %v %v", events, err)
	}
	e := events[0]
	if e.ColorID != a.ColorID() {
		t.Errorf("colour = %q, want %q", e.ColorID, a.ColorID())
	}
	if !e.Start.Equal(a.Start()) || !e.End.Equal(due) || e.Description != a.Description() {
		t.Errorf("stored %v-%v %q, want %v-%v %q", e.Start, e.End, e.Description, a.Start(), due, a.Description())
	}
	if p := BuildPlan(events, []Assignment{a}); len(p.Updates)+len(p.Deletes)+len(p.Inserts) != 0 {
		t.Errorf("second run should change nothing: %+v", p)
	}
}

func TestApplyUpdatesAndDeletes(t *testing.T) {
	f, svc := newFakeCalendar(t)
	Apply(context.Background(), svc, "cal", insertPlan("A", "B"), instantRetryer())
	events, err := ListFutureEvents(context.Background(), svc, "cal", time.Now(), instantRetryer())
	if err != nil || len(events) != 2 {
		t.Fatalf("setup: %v %v", events, err)
	}

	newEnd := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	plan := Plan{
		Updates: []Update{{EventID: events[0].ID, Summary: "9-renamed", Start: events[0].Start, End: newEnd}},
		Deletes: []CalEvent{events[1]},
	}
	if failures := Apply(context.Background(), svc, "cal", plan, instantRetryer()); failures != 0 {
		t.Fatalf("failures = %d", failures)
	}
	if f.count() != 1 {
		t.Errorf("want 1 event left, got %d", f.count())
	}
	if got := f.events[events[0].ID]["summary"]; got != "9-renamed" {
		t.Errorf("summary = %v", got)
	}
}

func TestInsertedEventsAreMarkedAndReadBackAsManaged(t *testing.T) {
	_, svc := newFakeCalendar(t)
	// MATH/A-hw1 and MATH-A/hw1 have the same title but must stay distinguishable
	open := time.Date(2026, 2, 1, 8, 0, 0, 0, time.UTC)
	plan := Plan{Inserts: []Assignment{
		{Course: "MATH", SetID: "A-hw1", Students: 1, Open: open, Due: open.Add(time.Hour)},
		{Course: "MATH-A", SetID: "hw1", Students: 2, Open: open, Due: open.Add(time.Hour)},
	}}
	if failures := Apply(context.Background(), svc, "cal", plan, instantRetryer()); failures != 0 {
		t.Fatalf("failures = %d", failures)
	}

	events, err := ListFutureEvents(context.Background(), svc, "cal", time.Now(), instantRetryer())
	if err != nil {
		t.Fatal(err)
	}
	got := map[AssignKey]bool{}
	for _, e := range events {
		if !e.Managed {
			t.Errorf("event %q was not marked as managed", e.Summary)
		}
		got[AssignKey{e.Course, e.SetID}] = true
	}
	if !got[AssignKey{"MATH", "A-hw1"}] || !got[AssignKey{"MATH-A", "hw1"}] {
		t.Errorf("ids did not round trip: %v", got)
	}
}

func TestAdoptingALegacyEventMarksIt(t *testing.T) {
	f, svc := newFakeCalendar(t)
	f.events["legacy1"] = map[string]any{"id": "legacy1", "summary": "4-A-hw1"} // an old, unmarked event

	existing, err := ListFutureEvents(context.Background(), svc, "cal", time.Now(), instantRetryer())
	if err != nil || len(existing) != 1 || existing[0].Managed {
		t.Fatalf("setup: %+v %v", existing, err)
	}
	open := time.Date(2026, 2, 1, 8, 0, 0, 0, time.UTC)
	plan := BuildPlan(existing, []Assignment{{Course: "A", SetID: "hw1", Students: 4, Open: open, Due: open.Add(time.Hour)}})
	if failures := Apply(context.Background(), svc, "cal", plan, instantRetryer()); failures != 0 {
		t.Fatalf("failures = %d", failures)
	}

	after, _ := ListFutureEvents(context.Background(), svc, "cal", time.Now(), instantRetryer())
	if len(after) != 1 || !after[0].Managed || after[0].Course != "A" || after[0].SetID != "hw1" {
		t.Errorf("legacy event was not adopted in place: %+v", after)
	}
	// and now a re-run is a no-op
	if p := BuildPlan(after, []Assignment{{Course: "A", SetID: "hw1", Students: 4, Open: open, Due: open.Add(time.Hour)}}); len(p.Updates)+len(p.Deletes)+len(p.Inserts) != 0 {
		t.Errorf("second run should change nothing: %+v", p)
	}
}

func TestForeignEventsSurviveASync(t *testing.T) {
	f, svc := newFakeCalendar(t)
	f.events["mine1"] = map[string]any{"id": "mine1", "summary": "Dentist"}
	f.events["mine2"] = map[string]any{"id": "mine2", "summary": "2-hour"}

	events, _ := ListFutureEvents(context.Background(), svc, "cal", time.Now(), instantRetryer())
	plan := BuildPlan(events, nil)
	Apply(context.Background(), svc, "cal", plan, instantRetryer())
	if f.count() != 2 {
		t.Errorf("foreign events were deleted: %d left", f.count())
	}
}

package main

import (
	"testing"
	"time"
)

func TestParseDBDateIsUTC(t *testing.T) {
	// 23:59 in BC on 2026-12-01 (permanent UTC-7) is 06:59Z the next day. The
	// session time_zone is +00:00, so the database returns the UTC wall time.
	got, err := parseDBDate("2026-12-02 06:59:00")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 1, 23, 59, 0, 0, time.FixedZone("UTC-7", -7*3600))
	if !got.Equal(want) {
		t.Errorf("got %v, want the instant %v", got, want)
	}
	if got.Location() != time.UTC {
		t.Errorf("want UTC location, got %v", got.Location())
	}
}

func TestParseDBDateRejectsGarbage(t *testing.T) {
	for _, in := range []string{"not a date", "", "2026-13-40 00:00:00"} {
		if _, err := parseDBDate(in); err == nil {
			t.Errorf("parseDBDate(%q) should fail", in)
		}
	}
}

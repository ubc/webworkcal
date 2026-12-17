package main

import (
	"strings"
	"testing"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadConfig(t *testing.T) {
	full := map[string]string{
		"DB_HOST": "h", "DB_USER": "u", "DB_PASSWORD": "p", "DB_NAME": "n", "CALENDAR": "c",
	}
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
		check   func(*testing.T, Config)
	}{
		{"defaults", full, "", func(t *testing.T, c Config) {
			if c.DBPort != "3306" || c.Location.String() != defaultTimezone {
				t.Errorf("unexpected defaults: %+v", c)
			}
		}},
		{"missing", map[string]string{"DB_HOST": "h"}, "CALENDAR, DB_NAME, DB_USER", nil},
		{"bad timezone", merge(full, "TIMEZONE", "Nope/Nowhere"), "invalid TIMEZONE", nil},
		{"custom timezone", merge(full, "TIMEZONE", "UTC"), "", func(t *testing.T, c Config) {
			if c.Location.String() != "UTC" {
				t.Errorf("got %v", c.Location)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := LoadConfig(envFrom(tc.env))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, cfg)
		})
	}
}

func merge(m map[string]string, k, v string) map[string]string {
	out := map[string]string{k: v}
	for a, b := range m {
		out[a] = b
	}
	return out
}

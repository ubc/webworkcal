package main

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

const defaultTimezone = "America/Vancouver"

// Config holds everything read from the environment.
type Config struct {
	DBHost     string
	DBPort     string
	DBUser     string
	DBPassword string
	DBName     string
	CalendarID string
	Location   *time.Location
}

// LoadConfig reads configuration from environment variables.
//
// Required: DB_HOST, DB_USER, DB_PASSWORD, DB_NAME, CALENDAR.
// Optional: DB_PORT (default 3306), TIMEZONE (default America/Vancouver).
func LoadConfig(getenv func(string) string) (Config, error) {
	cfg := Config{
		DBHost:     getenv("DB_HOST"),
		DBPort:     getenv("DB_PORT"),
		DBUser:     getenv("DB_USER"),
		DBPassword: getenv("DB_PASSWORD"),
		DBName:     getenv("DB_NAME"),
		CalendarID: getenv("CALENDAR"),
	}
	if cfg.DBPort == "" {
		cfg.DBPort = "3306"
	}

	var missing []string
	for name, v := range map[string]string{
		"DB_HOST": cfg.DBHost, "DB_USER": cfg.DBUser, "DB_NAME": cfg.DBName, "CALENDAR": cfg.CalendarID,
	} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return Config{}, fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}

	tz := getenv("TIMEZONE")
	if tz == "" {
		tz = defaultTimezone
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return Config{}, fmt.Errorf("invalid TIMEZONE %q: %w", tz, err)
	}
	cfg.Location = loc
	return cfg, nil
}

var errNoCredentials = errors.New("GOOGLE_APPLICATION_CREDENTIALS is not set")

// checkCredentials gives a clear error before the Google client fails obscurely.
func checkCredentials(getenv func(string) string) error {
	if getenv("GOOGLE_APPLICATION_CREDENTIALS") == "" {
		return errNoCredentials
	}
	return nil
}

func osGetenv(k string) string { return os.Getenv(k) }

package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net"
	"time"

	"github.com/go-sql-driver/mysql"
)

const mysqlDateTime = "2006-01-02 15:04:05"

// parseDBDate reads a DATETIME returned by assignment_due(). The connection
// sets time_zone to +00:00, so FROM_UNIXTIME yields UTC wall time and reading it
// as UTC gives the exact instant. That keeps the result independent of the
// database server's time_zone and of any bundled tz data.
func parseDBDate(s string) (time.Time, error) {
	return time.ParseInLocation(mysqlDateTime, s, time.UTC)
}

// FetchAssignments calls the assignment_due() stored procedure and returns the
// assignments that fall inside the listing window.
func FetchAssignments(ctx context.Context, cfg Config, now time.Time) ([]Assignment, error) {
	dsn := mysql.NewConfig()
	dsn.User = cfg.DBUser
	dsn.Passwd = cfg.DBPassword
	dsn.Net = "tcp"
	dsn.Addr = net.JoinHostPort(cfg.DBHost, cfg.DBPort)
	dsn.DBName = cfg.DBName
	dsn.Timeout = 15 * time.Second    // connecting
	dsn.ReadTimeout = 2 * time.Minute // a stalled query or result
	dsn.WriteTimeout = 30 * time.Second
	// have FROM_UNIXTIME in assignment_due() return UTC (see parseDBDate)
	dsn.Params = map[string]string{"time_zone": "'+00:00'"}

	db, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	defer db.Close()

	rows, err := db.QueryContext(ctx, "CALL assignment_due()")
	if err != nil {
		return nil, fmt.Errorf("call assignment_due: %w", err)
	}
	defer rows.Close()

	byKey := map[AssignKey]Assignment{}
	for rows.Next() {
		var course, setID string
		var open, due sql.NullString
		var students int
		if err := rows.Scan(&course, &setID, &open, &due, &students); err != nil {
			return nil, fmt.Errorf("scan assignment row: %w", err)
		}
		// ignore null date assignments
		if !open.Valid || !due.Valid {
			continue
		}
		openT, err1 := parseDBDate(open.String)
		dueT, err2 := parseDBDate(due.String)
		if err1 != nil || err2 != nil {
			log.Printf("Warning: invalid open (%s) or due (%s) date. Skipped %s assignment.", open.String, due.String, setID)
			continue
		}
		if !inWindow(now, openT, dueT) {
			continue
		}
		a := Assignment{Course: course, SetID: setID, Students: students, Open: openT, Due: dueT}
		byKey[a.Key()] = a
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read assignment rows: %w", err)
	}

	out := make([]Assignment, 0, len(byKey))
	for _, a := range byKey {
		out = append(out, a)
	}
	return out, nil
}

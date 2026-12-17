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

// FetchAssignments calls the assignment_due() stored procedure and returns the
// assignments that fall inside the listing window. Dates from the database carry
// no timezone, so they are interpreted in cfg.Location.
func FetchAssignments(ctx context.Context, cfg Config, now time.Time) ([]Assignment, error) {
	dsn := mysql.NewConfig()
	dsn.User = cfg.DBUser
	dsn.Passwd = cfg.DBPassword
	dsn.Net = "tcp"
	dsn.Addr = net.JoinHostPort(cfg.DBHost, cfg.DBPort)
	dsn.DBName = cfg.DBName
	dsn.Timeout = 15 * time.Second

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

	byKey := map[string]Assignment{}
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
		openT, err1 := time.ParseInLocation(mysqlDateTime, open.String, cfg.Location)
		dueT, err2 := time.ParseInLocation(mysqlDateTime, due.String, cfg.Location)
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

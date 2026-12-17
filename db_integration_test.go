package main

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// TestFetchAssignmentsExactInstants runs FetchAssignments against a real MySQL
// or MariaDB with synthetic data and checks the dates are exact whatever the
// server's time_zone is. It is skipped unless WWCAL_TEST_DB_HOST is set, and the
// database must already have the assignment_due() procedure loaded
// (assignmentDueProcedure.sql). It creates and drops tables named wwcaltest_*.
func TestFetchAssignmentsExactInstants(t *testing.T) {
	host := os.Getenv("WWCAL_TEST_DB_HOST")
	if host == "" {
		t.Skip("WWCAL_TEST_DB_HOST not set")
	}
	cfg := Config{
		DBHost: host, DBPort: envOr("WWCAL_TEST_DB_PORT", "3306"),
		DBUser: envOr("WWCAL_TEST_DB_USER", "root"), DBPassword: os.Getenv("WWCAL_TEST_DB_PASSWORD"),
		DBName: envOr("WWCAL_TEST_DB_NAME", "webwork"),
	}

	mc := mysql.NewConfig()
	mc.User, mc.Passwd, mc.DBName = cfg.DBUser, cfg.DBPassword, cfg.DBName
	mc.Net, mc.Addr = "tcp", net.JoinHostPort(cfg.DBHost, cfg.DBPort)
	db, err := sql.Open("mysql", mc.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() }) // registered first, so it runs after the table cleanup

	now := time.Now().Truncate(time.Second)
	open, due := now.Add(24*time.Hour), now.Add(7*24*time.Hour)
	stmts := []string{
		"DROP TABLE IF EXISTS wwcaltest_set",
		"DROP TABLE IF EXISTS wwcaltest_user",
		"CREATE TABLE wwcaltest_set (set_id VARCHAR(255), open_date BIGINT, due_date BIGINT, answer_date BIGINT)",
		"CREATE TABLE wwcaltest_user (user_id VARCHAR(255))",
		fmt.Sprintf("INSERT INTO wwcaltest_set VALUES ('hw1', %d, %d, 0)", open.Unix(), due.Unix()),
		"INSERT INTO wwcaltest_user VALUES ('s1'),('s2')",
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	t.Cleanup(func() {
		db.Exec("DROP TABLE IF EXISTS wwcaltest_set")
		db.Exec("DROP TABLE IF EXISTS wwcaltest_user")
	})

	got, err := FetchAssignments(context.Background(), cfg, now)
	if err != nil {
		t.Fatal(err)
	}
	var a *Assignment
	for i := range got {
		if got[i].Course == "wwcaltest" {
			a = &got[i]
		}
	}
	if a == nil {
		t.Fatalf("wwcaltest assignment not returned: %+v", got)
	}
	if !a.Open.Equal(open) || !a.Due.Equal(due) || a.Students != 2 {
		t.Errorf("open=%v due=%v students=%d, want open=%v due=%v students=2", a.Open, a.Due, a.Students, open, due)
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

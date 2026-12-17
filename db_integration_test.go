package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// These tests run against a real MySQL/MariaDB with synthetic data. They are
// skipped unless WWCAL_TEST_DB_HOST is set. Settings:
//
//	WWCAL_TEST_DB_HOST / _PORT / _USER / _PASSWORD / _NAME
//	WWCAL_TEST_DB_DISPOSABLE=1  the database is throwaway (CI): the tests load
//	  assignmentDueProcedure.sql themselves, change the server time_zone and
//	  make exact assertions about the whole database.
//
// Without DISPOSABLE the procedure must already be loaded and the tests only
// create and drop tables with a random wwcaltest<hex> prefix.

type testDB struct {
	cfg        Config
	db         *sql.DB
	disposable bool
}

func openTestDB(t *testing.T) testDB {
	t.Helper()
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
	mc.MultiStatements = false
	db, err := sql.Open("mysql", mc.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() }) // registered first, so it runs after the table cleanups
	td := testDB{cfg: cfg, db: db, disposable: os.Getenv("WWCAL_TEST_DB_DISPOSABLE") == "1"}
	if td.disposable {
		td.loadProcedure(t)
	}
	return td
}

// loadProcedure installs assignmentDueProcedure.sql without the mysql client:
// DELIMITER lines are a client feature, so strip them and split on $$.
func (td testDB) loadProcedure(t *testing.T) {
	t.Helper()
	raw, err := os.ReadFile("assignmentDueProcedure.sql")
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "DELIMITER") {
			sb.WriteString(line + "\n")
		}
	}
	for _, stmt := range strings.Split(sb.String(), "$$") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if _, err := td.db.Exec(stmt); err != nil {
			t.Fatalf("load procedure: %v", err)
		}
	}
}

func randomPrefix() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "wwcaltest" + hex.EncodeToString(b)
}

// addCourse creates <course>_set and <course>_user with one assignment.
func (td testDB) addCourse(t *testing.T, course string, students int, open, due time.Time) {
	t.Helper()
	stmts := []string{
		fmt.Sprintf("CREATE TABLE `%s_set` (set_id VARCHAR(255), open_date BIGINT, due_date BIGINT, answer_date BIGINT)", course),
		fmt.Sprintf("CREATE TABLE `%s_user` (user_id VARCHAR(255))", course),
		fmt.Sprintf("INSERT INTO `%s_set` VALUES ('hw1', %d, %d, 0)", course, open.Unix(), due.Unix()),
	}
	for i := 0; i < students; i++ {
		stmts = append(stmts, fmt.Sprintf("INSERT INTO `%s_user` VALUES ('s%d')", course, i))
	}
	t.Cleanup(func() {
		td.db.Exec(fmt.Sprintf("DROP TABLE IF EXISTS `%s_set`, `%s_user`", course, course))
	})
	for _, s := range stmts {
		if _, err := td.db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

// rawCourseCounts calls the procedure directly and counts rows per course
// (FetchAssignments de-duplicates, which would hide a course returned twice).
func (td testDB) rawCourseCounts(t *testing.T) map[string]int {
	t.Helper()
	rows, err := td.db.Query("CALL assignment_due()")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	counts := map[string]int{}
	for rows.Next() {
		vals := make([]any, len(cols))
		raws := make([]sql.RawBytes, len(cols))
		for i := range vals {
			vals[i] = &raws[i]
		}
		if err := rows.Scan(vals...); err != nil {
			t.Fatal(err)
		}
		counts[string(raws[0])]++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return counts
}

func TestProcedureReturnsNothingWithoutCourseTables(t *testing.T) {
	td := openTestDB(t)
	if !td.disposable {
		t.Skip("needs a disposable database with no course tables")
	}
	if got := td.rawCourseCounts(t); len(got) != 0 {
		t.Errorf("want no rows, got %v", got)
	}
}

func TestProcedureReturnsEachCourseOnce(t *testing.T) {
	td := openTestDB(t)
	now := time.Now().Truncate(time.Second)
	open, due := now.Add(24*time.Hour), now.Add(7*24*time.Hour)

	// one, two and three course tables: the old cursor loop skipped the first
	// and repeated the last, so every size is worth checking
	for n := 1; n <= 3; n++ {
		prefix := randomPrefix()
		var names []string
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("%s%c", prefix, 'a'+i)
			names = append(names, name)
			td.addCourse(t, name, i+1, open, due)
		}
		counts := td.rawCourseCounts(t)
		for _, name := range names {
			if counts[name] != 1 {
				t.Errorf("%d course table(s): %s returned %d times, want once (all: %v)", n, name, counts[name], counts)
			}
		}
	}
}

func TestProcedureKeepsPermanentTmpAssignmentsTable(t *testing.T) {
	td := openTestDB(t)
	if !td.disposable {
		t.Skip("creates a permanent tmp_assignments table; disposable databases only")
	}
	ctx := context.Background()
	// The procedure's TEMPORARY table shadows a permanent one of the same name
	// on its own connection, so use one dedicated connection and look the
	// permanent table up in information_schema rather than by name.
	conn, err := td.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() }) // registered first, so it runs after the table cleanup
	dropBoth := func() {
		for _, stmt := range []string{"DROP TEMPORARY TABLE IF EXISTS tmp_assignments", "DROP TABLE IF EXISTS tmp_assignments"} {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				t.Errorf("%s: %v", stmt, err)
			}
		}
	}
	dropBoth()
	if _, err := conn.ExecContext(ctx, "CREATE TABLE tmp_assignments (marker INT)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dropBoth)

	if _, err := conn.ExecContext(ctx, "CALL assignment_due()"); err != nil {
		t.Fatal(err)
	}
	var n int
	err = conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.tables "+
		"WHERE table_schema = DATABASE() AND table_name = 'tmp_assignments' AND table_type = 'BASE TABLE'").Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Error("the procedure dropped a permanent table named tmp_assignments")
	}
}

func TestFetchAssignmentsExactInstants(t *testing.T) {
	td := openTestDB(t)
	zones := []string{""} // "" keeps the server's own time zone
	if td.disposable {
		var orig string
		if err := td.db.QueryRow("SELECT @@global.time_zone").Scan(&orig); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { td.db.Exec("SET GLOBAL time_zone = ?", orig) })
		zones = []string{"+00:00", "-08:00", "+05:30", "-07:00"}
	}

	now := time.Now().Truncate(time.Second)
	open, due := now.Add(24*time.Hour), now.Add(7*24*time.Hour)
	course := randomPrefix()
	td.addCourse(t, course, 2, open, due)

	for _, zone := range zones {
		if zone != "" {
			if _, err := td.db.Exec("SET GLOBAL time_zone = ?", zone); err != nil {
				t.Fatal(err)
			}
		}
		got, err := FetchAssignments(context.Background(), td.cfg, now)
		if err != nil {
			t.Fatalf("zone %q: %v", zone, err)
		}
		var a *Assignment
		for i := range got {
			if got[i].Course == course {
				a = &got[i]
			}
		}
		if a == nil {
			t.Fatalf("zone %q: assignment not returned: %+v", zone, got)
		}
		if !a.Open.Equal(open) || !a.Due.Equal(due) || a.Students != 2 {
			t.Errorf("zone %q: open=%v due=%v students=%d, want open=%v due=%v students=2",
				zone, a.Open, a.Due, a.Students, open, due)
		}
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

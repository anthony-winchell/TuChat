package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// SQLite, step d1: the schema from the plan (Phase A step 7), created by goose
// migrations. The .sql files in server/migrations are embedded in the binary;
// openStore runs the ones the database hasn't had yet (goose records them in
// its goose_db_version table). Foreign keys are switched on for the store's
// connection.
//
// The API these tests expect, on top of s1:
//
//	func migrationProvider(db *sql.DB) (*goose.Provider, error) // goose, set up with the embedded migrations
//
// These tests use SQL directly (st.db), because the schema itself is what this
// step builds. The users code from s2 must keep working on the new schema.

// mustExec runs SQL that the test needs to succeed.
func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()

	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func count(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()

	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// versions returns the database's migration version and the latest one the
// server has.
func versions(t *testing.T, db *sql.DB) (current, latest int64) {
	t.Helper()

	provider, err := migrationProvider(db)
	if err != nil {
		t.Fatal(err)
	}
	current, latest, err = provider.GetVersions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return current, latest
}

// addTestUser inserts a user and returns its id.
func addTestUser(t *testing.T, db *sql.DB, username string) int64 {
	t.Helper()

	result, err := db.Exec(
		`INSERT INTO users (username, password_hash, created_at) VALUES (?, 'hash', 0)`, username)
	if err != nil {
		t.Fatalf("insert user %s: %v", username, err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// addTestRoom inserts a room owned by ownerID and returns its id.
func addTestRoom(t *testing.T, db *sql.DB, name string, ownerID int64) int64 {
	t.Helper()

	result, err := db.Exec(
		`INSERT INTO rooms (name, owner_id, created_at) VALUES (?, ?, 0)`, name, ownerID)
	if err != nil {
		t.Fatalf("insert room %s: %v", name, err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestNewDatabaseGetsEveryMigration(t *testing.T) {
	st := openTestStore(t, ":memory:")

	current, latest := versions(t, st.db)
	if latest < 1 {
		t.Fatal("expected at least one migration")
	}
	if current != latest {
		t.Errorf("expected the database at version %d, got %d", latest, current)
	}
}

// Reopening must not run a migration twice: migration 1 would fail on tables
// that already exist, or add a second #general.
func TestMigrationsRunOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tuchat.db")

	first, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()

	st := openTestStore(t, path)

	if current, latest := versions(t, st.db); current != latest {
		t.Errorf("expected the database at version %d, got %d", latest, current)
	}
	if n := count(t, st.db, `SELECT count(*) FROM rooms WHERE name = 'general'`); n != 1 {
		t.Errorf("expected one #general, got %d", n)
	}
}

// Running an old server binary on a database a newer one has migrated could
// corrupt it, so refuse to open it.
func TestOpenStoreRefusesANewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tuchat.db")

	st, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	// What goose writes after running a migration numbered 1000.
	mustExec(t, st.db, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (1000, 1)`)
	st.Close()

	newer, err := openStore(path)
	if err == nil {
		newer.Close()
		t.Fatal("expected an error for a database at version 1000")
	}
}

func TestGeneralIsCreatedWithNoOwner(t *testing.T) {
	st := openTestStore(t, ":memory:")

	var ownerID sql.NullInt64
	err := st.db.QueryRow(`SELECT owner_id FROM rooms WHERE name = 'general'`).Scan(&ownerID)
	if err != nil {
		t.Fatalf("expected a #general row: %v", err)
	}
	if ownerID.Valid {
		t.Errorf("expected #general to have no owner, got %d", ownerID.Int64)
	}
}

// SQLite ignores REFERENCES unless foreign keys are switched on for the
// connection. Checked on a reopened file too, since the setting isn't saved in
// the database.
func TestForeignKeysAreEnforced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tuchat.db")
	first, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()

	st := openTestStore(t, path)

	if _, err := st.db.Exec(`INSERT INTO room_admins (room_id, user_id) VALUES (1, 999)`); err == nil {
		t.Error("expected an admin row for a user that doesn't exist to be refused")
	}
	if _, err := st.db.Exec(
		`INSERT INTO messages (room_id, user_id, body, created_at) VALUES (999, 1, 'hi', 0)`); err == nil {
		t.Error("expected a message in a room that doesn't exist to be refused")
	}
}

func TestDeletingARoomDeletesItsAdminsAndMessages(t *testing.T) {
	st := openTestStore(t, ":memory:")
	owner := addTestUser(t, st.db, "owner")
	alice := addTestUser(t, st.db, "alice")
	lounge := addTestRoom(t, st.db, "lounge", owner)
	mustExec(t, st.db, `INSERT INTO room_admins (room_id, user_id) VALUES (?, ?)`, lounge, alice)
	mustExec(t, st.db,
		`INSERT INTO messages (room_id, user_id, body, created_at) VALUES (?, ?, 'hi', 0)`, lounge, alice)

	mustExec(t, st.db, `DELETE FROM rooms WHERE id = ?`, lounge)

	if n := count(t, st.db, `SELECT count(*) FROM room_admins WHERE room_id = ?`, lounge); n != 0 {
		t.Errorf("expected the room's admins to be deleted, %d left", n)
	}
	if n := count(t, st.db, `SELECT count(*) FROM messages WHERE room_id = ?`, lounge); n != 0 {
		t.Errorf("expected the room's messages to be deleted, %d left", n)
	}
}

// A room whose owner's account is deleted stays, with no owner.
func TestDeletingAUserKeepsTheirRoom(t *testing.T) {
	st := openTestStore(t, ":memory:")
	owner := addTestUser(t, st.db, "owner")
	lounge := addTestRoom(t, st.db, "lounge", owner)

	mustExec(t, st.db, `DELETE FROM users WHERE id = ?`, owner)

	var ownerID sql.NullInt64
	if err := st.db.QueryRow(`SELECT owner_id FROM rooms WHERE id = ?`, lounge).Scan(&ownerID); err != nil {
		t.Fatalf("expected #lounge to remain: %v", err)
	}
	if ownerID.Valid {
		t.Errorf("expected no owner, got %d", ownerID.Int64)
	}
}

func TestSchemaRefusesBadRows(t *testing.T) {
	st := openTestStore(t, ":memory:")
	owner := addTestUser(t, st.db, "owner")
	addTestRoom(t, st.db, "lounge", owner)

	refused := []struct {
		why   string
		query string
	}{
		{"uppercase username", `INSERT INTO users (username, password_hash, created_at) VALUES ('Alice', 'hash', 0)`},
		{"duplicate username", `INSERT INTO users (username, password_hash, created_at) VALUES ('owner', 'hash', 0)`},
		{"user without a password hash", `INSERT INTO users (username, created_at) VALUES ('bob', 0)`},
		{"duplicate room name", `INSERT INTO rooms (name, created_at) VALUES ('lounge', 0)`},
		{"uppercase room name", `INSERT INTO rooms (name, created_at) VALUES ('Lounge2', 0)`},
		{"duplicate admin row", `INSERT INTO room_admins (room_id, user_id) VALUES (1, 1), (1, 1)`},
	}
	for _, tc := range refused {
		if _, err := st.db.Exec(tc.query); err == nil {
			t.Errorf("expected the schema to refuse a %s", tc.why)
		}
	}
}

func TestRoomDefaults(t *testing.T) {
	st := openTestStore(t, ":memory:")
	owner := addTestUser(t, st.db, "owner")
	lounge := addTestRoom(t, st.db, "lounge", owner)

	var topic string
	var passwordHash sql.NullString
	err := st.db.QueryRow(`SELECT topic, password_hash FROM rooms WHERE id = ?`, lounge).
		Scan(&topic, &passwordHash)
	if err != nil {
		t.Fatal(err)
	}
	if topic != "" {
		t.Errorf("expected an empty topic, got %q", topic)
	}
	if passwordHash.Valid {
		t.Errorf("expected no password (NULL), got %q", passwordHash.String)
	}
}

// "The last N messages in a room" must use the index, not read the whole table.
func TestHistoryQueryUsesTheIndex(t *testing.T) {
	st := openTestStore(t, ":memory:")

	rows, err := st.db.Query(
		`EXPLAIN QUERY PLAN SELECT id FROM messages WHERE room_id = 1 ORDER BY id DESC LIMIT 20`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	usesIndex := false
	var plan []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
		if detail == "SEARCH messages USING COVERING INDEX messages_by_room (room_id=?)" ||
			detail == "SEARCH messages USING INDEX messages_by_room (room_id=?)" {
			usesIndex = true
		}
	}
	if !usesIndex {
		t.Errorf("expected the query to search messages_by_room, plan: %q", plan)
	}
}

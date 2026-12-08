package main

import (
	"os"
	"path/filepath"
	"testing"
)

// SQLite, step s1: a Store type that owns the database. Nothing is stored in it
// yet; later steps move users, rooms, settings and history into it.
//
// The API these tests expect:
//
//	func openStore(path string) (*Store, error) // opens or creates the file, creates the tables
//	func (st *Store) Close() error
//
// The tests don't look at the tables themselves, so the schema is up to you.
// Steps s2 to s5 test it through the server: change something, restart on the
// same database file, check it's still there.

// openTestStore opens a store in a temp folder and closes it when the test
// ends (Windows can't delete a temp folder with an open file in it).
func openTestStore(t *testing.T, path string) *Store {
	t.Helper()

	st, err := openStore(path)
	if err != nil {
		t.Fatalf("openStore(%q): %v", path, err)
	}
	t.Cleanup(func() { st.Close() })

	return st
}

func TestOpenStoreCreatesTheDatabaseFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tuchat.db")

	openTestStore(t, path)

	if _, err := os.Stat(path); err != nil {
		t.Errorf("expected %s to exist: %v", path, err)
	}
}

// Every server start after the first opens an existing database, so creating
// the tables must work when they're already there.
func TestOpenStoreReopensAnExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tuchat.db")

	first, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	openTestStore(t, path)
}

// The server should refuse to start rather than run without saving anything.
func TestOpenStoreFailsForAFolderThatDoesNotExist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "tuchat.db")

	st, err := openStore(path)
	if err == nil {
		st.Close()
		t.Fatal("expected an error")
	}
}

// SQLite opens files lazily, so a store that never touches the file would
// accept anything. Creating the tables touches it, and fails on a file that
// isn't a database.
func TestOpenStoreFailsForAFileThatIsNotADatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("this is not a database, just some text that is long enough"), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := openStore(path)
	if err == nil {
		st.Close()
		t.Fatal("expected an error")
	}
}

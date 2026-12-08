package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// SQLite, step s1: a Store type that owns the database. Nothing is stored in it
// yet; later steps move users, rooms, settings and history into it.
//
// The API these tests expect:
//
//	func openStore(path string) (*Store, error) // opens or creates the file, runs the goose migrations (schema_test.go)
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

// SQLite, step s2: users live in the store. RegisterUser saves the new user to
// the database, and on start the server loads users from it with loadUsers.
// config.json keeps rooms and settings until later steps, but no users.
//
// The API these tests expect, on top of s1:
//
//	s.store                   // the Server's *Store; newTestServer gives each test server one in memory
//	func (s *Server) loadUsers() error
//
// How the Store saves and reads users is up to you.

// useStoreFile switches a test server to a database file, so a server
// restarted on the same file can load what this one saved.
func useStoreFile(t *testing.T, s *Server, path string) {
	t.Helper()

	s.store.Close()
	s.store = openTestStore(t, path)
}

// restartTestServer starts a new server on the database file, the way main
// does: rooms and settings from config.json if there is one, users from the
// store.
func restartTestServer(t *testing.T, path string) *Server {
	t.Helper()

	s := newTestServer()
	useStoreFile(t, s, path)

	if err := s.loadConfig(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("loadConfig: %v", err)
	}
	if err := s.loadUsers(); err != nil {
		t.Fatalf("loadUsers: %v", err)
	}
	return s
}

func TestRegisteredUserSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tuchat.db")
	s := newTestServer()
	useStoreFile(t, s, path)

	if _, err := s.RegisterUser("Alice", "password"); err != nil {
		t.Fatal(err)
	}

	restarted := restartTestServer(t, path)

	user, err := restarted.AuthenticateUser("alice", "password")
	if err != nil {
		t.Fatalf("expected alice to log in after a restart, got %v", err)
	}
	if user.Username() != "alice" {
		t.Errorf("expected alice, got %q", user.Username())
	}
	if _, err := restarted.AuthenticateUser("alice", "wrong"); err == nil {
		t.Error("expected the wrong password to fail after a restart")
	}
}

func TestNameStaysTakenAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tuchat.db")
	s := newTestServer()
	useStoreFile(t, s, path)

	if _, err := s.RegisterUser("alice", "password"); err != nil {
		t.Fatal(err)
	}

	restarted := restartTestServer(t, path)

	if _, err := restarted.RegisterUser("Alice", "other"); !errors.Is(err, ErrUsernameTaken) {
		t.Errorf("expected ErrUsernameTaken, got %v", err)
	}
	if _, err := restarted.AuthenticateUser("alice", "password"); err != nil {
		t.Errorf("expected alice's original password to still work, got %v", err)
	}
}

// Before, a failed save was only logged: the user could chat, then their
// account was gone after a restart. Now registering fails, and the name stays
// free.
func TestRegisterFailsWhenTheUserCannotBeSaved(t *testing.T) {
	s := newTestServer()
	s.store.Close()

	if _, err := s.RegisterUser("alice", "password"); err == nil {
		t.Fatal("expected an error when the database is closed")
	}
	if _, err := s.FindUser("alice"); err == nil {
		t.Error("expected alice not to be registered")
	}
}

// Many clients register at once on a busy server. Every one of them must be
// saved (SQLite allows one writer at a time).
func TestConcurrentRegistrationsAreAllSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tuchat.db")
	s := newTestServer()
	useStoreFile(t, s, path)

	const count = 20
	var wg sync.WaitGroup
	errs := make(chan error, count)
	for i := range count {
		wg.Go(func() {
			if _, err := s.RegisterUser(fmt.Sprintf("user%d", i), "password"); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("register: %v", err)
	}

	restarted := restartTestServer(t, path)
	for i := range count {
		name := fmt.Sprintf("user%d", i)
		if _, err := restarted.FindUser(name); err != nil {
			t.Errorf("expected %s after a restart: %v", name, err)
		}
	}
}

func TestConfigJSONHasNoUsers(t *testing.T) {
	t.Chdir(t.TempDir())
	s := newTestServer()

	if _, err := s.RegisterUser("alice", "password"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveConfig(); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile("config.json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "alice") {
		t.Errorf("expected no users in config.json, got:\n%s", data)
	}
}

// Every server start after the first loads users; the first start has none.
func TestLoadUsersWithAnEmptyDatabase(t *testing.T) {
	s := newTestServer()

	if err := s.loadUsers(); err != nil {
		t.Fatalf("loadUsers: %v", err)
	}
	if len(s.usersSnapshot()) != 0 {
		t.Errorf("expected no users, got %d", len(s.usersSnapshot()))
	}
}

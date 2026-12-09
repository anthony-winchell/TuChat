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

	"tuchat/protocol"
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

// SQLite, step d2: users live only in the store. There is no copy in memory:
// Server.users, AddUser, loadUsers and usersSnapshot are gone, and every lookup
// is a query. The database's UNIQUE on username is the only duplicate check.
//
// The API these tests expect, on top of s1 and d1:
//
//	s.store                                                    // the Server's *Store; newTestServer gives each test server one in memory
//	func (st *Store) CreateUser(username, passwordHash string) (int64, error) // new row's id; a UNIQUE violation is ErrUsernameTaken
//	func (st *Store) UserByName(username string) (*User, error)              // ErrUserNotFound when there is no row
//	func (u *User) ID() int64
//
// Store methods take the name already lowercased; the Server lowercases it.

// useStoreFile switches a test server to a database file, so a server
// restarted on the same file sees what this one saved.
func useStoreFile(t *testing.T, s *Server, path string) {
	t.Helper()

	s.store.Close()
	s.store = openTestStore(t, path)
}

// restartTestServer starts a new server on the database file, the way main
// does. Rooms and settings still come from config.json until d3; users need
// no loading at all.
func restartTestServer(t *testing.T, path string) *Server {
	t.Helper()

	s := newTestServer()
	useStoreFile(t, s, path)

	if err := s.loadConfig(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("loadConfig: %v", err)
	}
	return s
}

// --- Store ---

func TestCreateUserReturnsTheRowID(t *testing.T) {
	st := openTestStore(t, ":memory:")

	id, err := st.CreateUser("alice", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	var name string
	if err := st.db.QueryRow(`SELECT username FROM users WHERE id = ?`, id).Scan(&name); err != nil {
		t.Fatalf("expected a row with id %d: %v", id, err)
	}
	if name != "alice" {
		t.Errorf("expected alice at id %d, got %q", id, name)
	}
}

func TestCreateUserGivesEachUserItsOwnID(t *testing.T) {
	st := openTestStore(t, ":memory:")

	first, err := st.CreateUser("alice", "hash")
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateUser("bob", "hash")
	if err != nil {
		t.Fatal(err)
	}

	if first == 0 || second == 0 || first == second {
		t.Errorf("expected two different nonzero ids, got %d and %d", first, second)
	}
}

func TestCreateUserTakenNameIsErrUsernameTaken(t *testing.T) {
	st := openTestStore(t, ":memory:")

	if _, err := st.CreateUser("alice", "hash"); err != nil {
		t.Fatal(err)
	}

	_, err := st.CreateUser("alice", "other")
	if !errors.Is(err, ErrUsernameTaken) {
		t.Errorf("expected ErrUsernameTaken, got %v", err)
	}
}

// Only a UNIQUE violation means "taken". Any other failure (here the CHECK
// that names are lowercase) must not be reported as a taken name.
func TestCreateUserOtherFailuresAreNotErrUsernameTaken(t *testing.T) {
	st := openTestStore(t, ":memory:")

	_, err := st.CreateUser("Alice", "hash")
	if err == nil {
		t.Fatal("expected the lowercase CHECK to refuse Alice")
	}
	if errors.Is(err, ErrUsernameTaken) {
		t.Errorf("expected a CHECK failure, not ErrUsernameTaken: %v", err)
	}
}

func TestUserByNameReturnsTheSavedUser(t *testing.T) {
	st := openTestStore(t, ":memory:")
	saved, err := NewUser("alice", "password")
	if err != nil {
		t.Fatal(err)
	}

	id, err := st.CreateUser(saved.Username(), saved.PasswordHash())
	if err != nil {
		t.Fatal(err)
	}

	user, err := st.UserByName("alice")
	if err != nil {
		t.Fatalf("UserByName: %v", err)
	}
	if user.ID() != id {
		t.Errorf("expected id %d, got %d", id, user.ID())
	}
	if user.Username() != "alice" {
		t.Errorf("expected alice, got %q", user.Username())
	}
	if err := user.CheckPassword("password"); err != nil {
		t.Errorf("expected the saved password to check: %v", err)
	}
}

func TestUserByNameMissingIsErrUserNotFound(t *testing.T) {
	st := openTestStore(t, ":memory:")

	_, err := st.UserByName("ghost")
	if !errors.Is(err, ErrUserNotFound) {
		t.Errorf("expected ErrUserNotFound, got %v", err)
	}
}

// A closed or broken database is not "no such user".
func TestUserByNameDatabaseErrorIsNotErrUserNotFound(t *testing.T) {
	st, err := openStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	_, err = st.UserByName("alice")
	if err == nil {
		t.Fatal("expected an error from a closed database")
	}
	if errors.Is(err, ErrUserNotFound) {
		t.Errorf("expected a database error, not ErrUserNotFound: %v", err)
	}
}

// --- Server ---

// Proves there's no copy in memory: a row added straight to the database is
// found without any loading step.
func TestFindUserReadsTheDatabase(t *testing.T) {
	s := newTestServer()

	id, err := s.store.CreateUser("alice", "hash")
	if err != nil {
		t.Fatal(err)
	}

	user, err := s.FindUser("Alice")
	if err != nil {
		t.Fatalf("expected FindUser to see a row added to the database: %v", err)
	}
	if user.ID() != id {
		t.Errorf("expected id %d, got %d", id, user.ID())
	}
}

func TestRegisterUserReturnsTheSavedID(t *testing.T) {
	s := newTestServer()

	user, err := s.RegisterUser("Alice", "password")
	if err != nil {
		t.Fatal(err)
	}
	if user.ID() == 0 {
		t.Fatal("expected the registered user to have its database id")
	}

	found, err := s.FindUser("alice")
	if err != nil {
		t.Fatal(err)
	}
	if found.ID() != user.ID() {
		t.Errorf("expected FindUser to return id %d, got %d", user.ID(), found.ID())
	}
}

func TestAuthenticateUserReturnsTheSavedID(t *testing.T) {
	s := newTestServer()

	registered, err := s.RegisterUser("alice", "password")
	if err != nil {
		t.Fatal(err)
	}

	user, err := s.AuthenticateUser("ALICE", "password")
	if err != nil {
		t.Fatal(err)
	}
	if user.ID() != registered.ID() {
		t.Errorf("expected id %d, got %d", registered.ID(), user.ID())
	}
}

func TestRegisteredUserSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tuchat.db")
	s := newTestServer()
	useStoreFile(t, s, path)

	registered, err := s.RegisterUser("Alice", "password")
	if err != nil {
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
	if user.ID() != registered.ID() {
		t.Errorf("expected alice to keep id %d, got %d", registered.ID(), user.ID())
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

// A failed save is a failed registration, and the name stays free.
func TestRegisterFailsWhenTheUserCannotBeSaved(t *testing.T) {
	s := newTestServer()
	s.store.Close()

	_, err := s.RegisterUser("alice", "password")
	if err == nil {
		t.Fatal("expected an error when the database is closed")
	}
	if errors.Is(err, ErrUsernameTaken) {
		t.Error("a closed database is not a taken name")
	}
}

// A broken database must not look like a mistyped password, or the owner
// would never find out the server can't read its users.
func TestAuthenticateUserDatabaseErrorIsNotInvalidCredentials(t *testing.T) {
	s := newTestServer()
	if _, err := s.RegisterUser("alice", "password"); err != nil {
		t.Fatal(err)
	}
	s.store.Close()

	_, err := s.AuthenticateUser("alice", "password")
	if err == nil {
		t.Fatal("expected an error when the database is closed")
	}
	if err.Error() == protocol.AuthInvalidCredentials {
		t.Errorf("expected a database error, got %q", err)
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

// Two people pick the same name at the same moment. With no check-then-insert
// in Go, the database's UNIQUE decides: exactly one wins, the rest are told
// the name is taken.
func TestConcurrentRegistrationsOfOneNameHaveOneWinner(t *testing.T) {
	s := newTestServer()

	const count = 10
	var wg sync.WaitGroup
	errs := make(chan error, count)
	for i := range count {
		wg.Go(func() {
			name := "alice"
			if i%2 == 1 {
				name = "ALICE"
			}
			_, err := s.RegisterUser(name, "password")
			errs <- err
		})
	}
	wg.Wait()
	close(errs)

	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrUsernameTaken):
		default:
			t.Errorf("expected nil or ErrUsernameTaken, got %v", err)
		}
	}
	if wins != 1 {
		t.Errorf("expected exactly one registration to win, got %d", wins)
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

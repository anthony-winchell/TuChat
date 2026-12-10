package main

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// SQLite, step d3a: the store methods for rooms. Nothing in the server uses
// them yet; d3b switches the server over (and adds /create).
//
// Two types, like Client and User:
//   - RoomInfo is the saved row: plain data, no mutex, loaded when needed.
//   - Room stays the live part (its id and the clients in it). Unchanged in d3a.
//
// The API these tests expect, on top of d2:
//
//	type RoomInfo struct {
//	    ID           int64
//	    Name         string
//	    Topic        string
//	    PasswordHash string // "" when the column is NULL
//	    OwnerID      int64  // 0 when owner_id is NULL (#general)
//	}
//	func (r *RoomInfo) HasPassword() bool
//	func (r *RoomInfo) CheckPassword(password string) bool // true for any password when the room has none
//
//	func (st *Store) CreateRoom(name string, ownerID int64, passwordHash string) (int64, error) // ErrRoomExists; "" stores NULL
//	func (st *Store) RoomByName(name string) (*RoomInfo, error)          // ErrRoomNotFound
//	func (st *Store) RoomByID(id int64) (*RoomInfo, error)               // ErrRoomNotFound
//	func (st *Store) Rooms() ([]RoomInfo, error)                         // every room, #general included, ordered by name
//	func (st *Store) RenameRoom(id int64, name string) error             // ErrRoomExists, ErrRoomNotFound
//	func (st *Store) DeleteRoom(id int64) error                          // ErrRoomNotFound
//	func (st *Store) SetRoomTopic(id int64, topic string) error          // ErrRoomNotFound
//	func (st *Store) SetRoomPassword(id int64, passwordHash string) error // "" stores NULL; ErrRoomNotFound
//	func (st *Store) AddRoomAdmin(roomID, userID int64) error            // ErrAlreadyAdmin
//	func (st *Store) RemoveRoomAdmin(roomID, userID int64) error         // ErrNotAdmin
//	func (st *Store) RoomAdmins(roomID int64) ([]string, error)          // usernames in room_admins, ordered; the owner isn't listed
//	func (st *Store) IsRoomAdmin(roomID, userID int64) (bool, error)     // owner or listed
//
//	var ErrRoomExists, ErrRoomNotFound, ErrAlreadyAdmin, ErrNotAdmin error
//
// Like the user methods, store methods take names already lowercased; the
// server lowercases them. "Not found" means no row was there (for the update
// methods: no row was changed), never a database error.

// newRoomTestStore opens an empty store with one user, the owner of the rooms
// the tests create.
func newRoomTestStore(t *testing.T) (*Store, int64) {
	t.Helper()

	st := openTestStore(t, ":memory:")
	owner, err := st.CreateUser("owner", "hash")
	if err != nil {
		t.Fatal(err)
	}
	return st, owner
}

func createTestRoom(t *testing.T, st *Store, name string, ownerID int64) int64 {
	t.Helper()

	id, err := st.CreateRoom(name, ownerID, "")
	if err != nil {
		t.Fatalf("CreateRoom(%q): %v", name, err)
	}
	return id
}

func createTestUser(t *testing.T, st *Store, name string) int64 {
	t.Helper()

	id, err := st.CreateUser(name, "hash")
	if err != nil {
		t.Fatalf("CreateUser(%q): %v", name, err)
	}
	return id
}

func roomByID(t *testing.T, st *Store, id int64) *RoomInfo {
	t.Helper()

	room, err := st.RoomByID(id)
	if err != nil {
		t.Fatalf("RoomByID(%d): %v", id, err)
	}
	return room
}

// --- Creating and finding rooms ---

func TestCreateRoomSavesTheRoom(t *testing.T) {
	st, owner := newRoomTestStore(t)

	id := createTestRoom(t, st, "lounge", owner)

	room, err := st.RoomByName("lounge")
	if err != nil {
		t.Fatalf("RoomByName: %v", err)
	}
	if room.ID != id {
		t.Errorf("expected id %d, got %d", id, room.ID)
	}
	if room.Name != "lounge" {
		t.Errorf("expected name lounge, got %q", room.Name)
	}
	if room.OwnerID != owner {
		t.Errorf("expected owner %d, got %d", owner, room.OwnerID)
	}
	if room.Topic != "" {
		t.Errorf("expected no topic, got %q", room.Topic)
	}
	if room.HasPassword() {
		t.Error("expected no password")
	}
}

func TestCreateRoomGivesEachRoomItsOwnID(t *testing.T) {
	st, owner := newRoomTestStore(t)

	first := createTestRoom(t, st, "lounge", owner)
	second := createTestRoom(t, st, "games", owner)

	if first == 0 || second == 0 || first == second {
		t.Errorf("expected two different nonzero ids, got %d and %d", first, second)
	}
}

// /create <room> <password> sets the password in the same insert, so the room
// is never open, not even for a moment.
func TestCreateRoomWithAPassword(t *testing.T) {
	st, owner := newRoomTestStore(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}

	id, err := st.CreateRoom("vault", owner, string(hash))
	if err != nil {
		t.Fatal(err)
	}

	room := roomByID(t, st, id)
	if !room.HasPassword() {
		t.Fatal("expected the room to have a password")
	}
	if !room.CheckPassword("secret") {
		t.Error("expected the right password to check")
	}
	if room.CheckPassword("wrong") {
		t.Error("expected the wrong password to fail")
	}
}

// No password is NULL in the database, not an empty string, so "has a
// password" has one meaning in SQL and in Go.
func TestRoomWithoutAPasswordStoresNull(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)

	nulls := count(t, st.db, `SELECT COUNT(*) FROM rooms WHERE id = ? AND password_hash IS NULL`, id)
	if nulls != 1 {
		t.Error("expected password_hash to be NULL")
	}

	if !roomByID(t, st, id).CheckPassword("anything") {
		t.Error("expected any password to get into a room without one")
	}
}

func TestCreateRoomTakenNameIsErrRoomExists(t *testing.T) {
	st, owner := newRoomTestStore(t)
	createTestRoom(t, st, "lounge", owner)

	_, err := st.CreateRoom("lounge", owner, "")
	if !errors.Is(err, ErrRoomExists) {
		t.Errorf("expected ErrRoomExists, got %v", err)
	}
}

// #general is created by the migration, so its name is taken from the start.
func TestCreateRoomGeneralIsErrRoomExists(t *testing.T) {
	st, owner := newRoomTestStore(t)

	_, err := st.CreateRoom("general", owner, "")
	if !errors.Is(err, ErrRoomExists) {
		t.Errorf("expected ErrRoomExists, got %v", err)
	}
}

// Only a UNIQUE violation means "exists". Here the lowercase CHECK refuses the
// row, and a missing owner breaks the foreign key.
func TestCreateRoomOtherFailuresAreNotErrRoomExists(t *testing.T) {
	st, owner := newRoomTestStore(t)

	cases := []struct {
		why     string
		name    string
		ownerID int64
	}{
		{"uppercase name", "Lounge", owner},
		{"owner that doesn't exist", "lounge", 9999},
	}
	for _, tc := range cases {
		_, err := st.CreateRoom(tc.name, tc.ownerID, "")
		if err == nil {
			t.Errorf("%s: expected an error", tc.why)
			continue
		}
		if errors.Is(err, ErrRoomExists) {
			t.Errorf("%s: expected a constraint failure, not ErrRoomExists: %v", tc.why, err)
		}
	}
}

func TestGeneralHasNoOwner(t *testing.T) {
	st, _ := newRoomTestStore(t)

	general, err := st.RoomByName("general")
	if err != nil {
		t.Fatalf("RoomByName(general): %v", err)
	}
	if general.OwnerID != 0 {
		t.Errorf("expected OwnerID 0 for #general, got %d", general.OwnerID)
	}
}

func TestRoomByIDReturnsTheSavedRoom(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)

	room := roomByID(t, st, id)
	if room.Name != "lounge" || room.OwnerID != owner {
		t.Errorf("expected lounge owned by %d, got %q owned by %d", owner, room.Name, room.OwnerID)
	}
}

func TestMissingRoomIsErrRoomNotFound(t *testing.T) {
	st, _ := newRoomTestStore(t)

	if _, err := st.RoomByName("nowhere"); !errors.Is(err, ErrRoomNotFound) {
		t.Errorf("RoomByName: expected ErrRoomNotFound, got %v", err)
	}
	if _, err := st.RoomByID(9999); !errors.Is(err, ErrRoomNotFound) {
		t.Errorf("RoomByID: expected ErrRoomNotFound, got %v", err)
	}
}

// A closed or broken database is not "no such room".
func TestRoomLookupDatabaseErrorIsNotErrRoomNotFound(t *testing.T) {
	st, err := openStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	if _, err := st.RoomByName("general"); err == nil || errors.Is(err, ErrRoomNotFound) {
		t.Errorf("RoomByName: expected a database error, got %v", err)
	}
	if _, err := st.RoomByID(1); err == nil || errors.Is(err, ErrRoomNotFound) {
		t.Errorf("RoomByID: expected a database error, got %v", err)
	}
}

func TestRoomsListsEveryRoomByName(t *testing.T) {
	st, owner := newRoomTestStore(t)
	createTestRoom(t, st, "lounge", owner)
	createTestRoom(t, st, "art", owner)

	rooms, err := st.Rooms()
	if err != nil {
		t.Fatalf("Rooms: %v", err)
	}

	var names []string
	for _, room := range rooms {
		names = append(names, room.Name)
	}
	want := []string{"art", "general", "lounge"}
	if !slices.Equal(names, want) {
		t.Errorf("expected %v, got %v", want, names)
	}
}

// Two people /create the same name at the same moment. The UNIQUE decides:
// exactly one gets the room, the rest are told it exists.
func TestConcurrentCreatesOfOneNameHaveOneWinner(t *testing.T) {
	st, owner := newRoomTestStore(t)

	const tries = 10
	var wg sync.WaitGroup
	errs := make(chan error, tries)
	for range tries {
		wg.Go(func() {
			_, err := st.CreateRoom("lounge", owner, "")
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
		case errors.Is(err, ErrRoomExists):
		default:
			t.Errorf("expected nil or ErrRoomExists, got %v", err)
		}
	}
	if wins != 1 {
		t.Errorf("expected exactly one create to win, got %d", wins)
	}
}

// --- Changing rooms ---

// A rename is one UPDATE: the id stays, so admins (and, from d4, messages)
// follow the room without any moving.
func TestRenameRoomKeepsTheIDAndAdmins(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)
	bob := createTestUser(t, st, "bob")
	if err := st.AddRoomAdmin(id, bob); err != nil {
		t.Fatal(err)
	}

	if err := st.RenameRoom(id, "parlor"); err != nil {
		t.Fatalf("RenameRoom: %v", err)
	}

	room, err := st.RoomByName("parlor")
	if err != nil {
		t.Fatalf("expected the new name to be found: %v", err)
	}
	if room.ID != id {
		t.Errorf("expected id %d after the rename, got %d", id, room.ID)
	}
	if _, err := st.RoomByName("lounge"); !errors.Is(err, ErrRoomNotFound) {
		t.Errorf("expected the old name to be gone, got %v", err)
	}
	if isAdmin, err := st.IsRoomAdmin(id, bob); err != nil || !isAdmin {
		t.Errorf("expected bob to stay admin after the rename (err %v)", err)
	}
}

func TestRenameRoomToATakenNameIsErrRoomExists(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)
	createTestRoom(t, st, "games", owner)

	if err := st.RenameRoom(id, "games"); !errors.Is(err, ErrRoomExists) {
		t.Errorf("expected ErrRoomExists, got %v", err)
	}
	if roomByID(t, st, id).Name != "lounge" {
		t.Error("expected the failed rename to leave the name alone")
	}
}

// The room can be deleted between a command looking it up and changing it.
// Changing a row that's gone is ErrRoomNotFound, not a silent success.
func TestChangingAMissingRoomIsErrRoomNotFound(t *testing.T) {
	st, _ := newRoomTestStore(t)
	const missing = 9999

	changes := map[string]func() error{
		"RenameRoom":      func() error { return st.RenameRoom(missing, "parlor") },
		"DeleteRoom":      func() error { return st.DeleteRoom(missing) },
		"SetRoomTopic":    func() error { return st.SetRoomTopic(missing, "hi") },
		"SetRoomPassword": func() error { return st.SetRoomPassword(missing, "hash") },
	}
	for name, change := range changes {
		if err := change(); !errors.Is(err, ErrRoomNotFound) {
			t.Errorf("%s: expected ErrRoomNotFound, got %v", name, err)
		}
	}
}

func TestSetRoomTopic(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)

	if err := st.SetRoomTopic(id, "board games tonight"); err != nil {
		t.Fatalf("SetRoomTopic: %v", err)
	}
	if topic := roomByID(t, st, id).Topic; topic != "board games tonight" {
		t.Errorf("expected the new topic, got %q", topic)
	}

	if err := st.SetRoomTopic(id, ""); err != nil {
		t.Fatalf("SetRoomTopic(\"\"): %v", err)
	}
	if topic := roomByID(t, st, id).Topic; topic != "" {
		t.Errorf("expected the topic cleared, got %q", topic)
	}
}

func TestSetRoomPasswordAndClearIt(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}

	if err := st.SetRoomPassword(id, string(hash)); err != nil {
		t.Fatalf("SetRoomPassword: %v", err)
	}
	room := roomByID(t, st, id)
	if !room.HasPassword() || !room.CheckPassword("secret") {
		t.Error("expected the room to need the new password")
	}

	if err := st.SetRoomPassword(id, ""); err != nil {
		t.Fatalf("SetRoomPassword(\"\"): %v", err)
	}
	if roomByID(t, st, id).HasPassword() {
		t.Error("expected the password cleared")
	}
	nulls := count(t, st.db, `SELECT COUNT(*) FROM rooms WHERE id = ? AND password_hash IS NULL`, id)
	if nulls != 1 {
		t.Error("expected a cleared password to be stored as NULL")
	}
}

// --- Deleting rooms ---

func TestDeleteRoomRemovesItAndItsAdmins(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)
	bob := createTestUser(t, st, "bob")
	if err := st.AddRoomAdmin(id, bob); err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteRoom(id); err != nil {
		t.Fatalf("DeleteRoom: %v", err)
	}

	if _, err := st.RoomByID(id); !errors.Is(err, ErrRoomNotFound) {
		t.Errorf("expected the room to be gone, got %v", err)
	}
	if n := count(t, st.db, `SELECT COUNT(*) FROM room_admins WHERE room_id = ?`, id); n != 0 {
		t.Errorf("expected the admin rows to go with the room, found %d", n)
	}
}

// Bug 2, impossible by design: a new room with a deleted room's name is a new
// row with a new id, and inherits nothing.
func TestNewRoomWithADeletedRoomsNameStartsEmpty(t *testing.T) {
	st, owner := newRoomTestStore(t)
	old := createTestRoom(t, st, "lounge", owner)
	bob := createTestUser(t, st, "bob")
	if err := st.AddRoomAdmin(old, bob); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRoomTopic(old, "old topic"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRoom(old); err != nil {
		t.Fatal(err)
	}

	carol := createTestUser(t, st, "carol")
	fresh := createTestRoom(t, st, "lounge", carol)

	if fresh == old {
		t.Fatalf("expected a new id, got the deleted room's id %d", old)
	}
	room := roomByID(t, st, fresh)
	if room.OwnerID != carol || room.Topic != "" {
		t.Errorf("expected carol's room with no topic, got owner %d, topic %q", room.OwnerID, room.Topic)
	}
	if isAdmin, err := st.IsRoomAdmin(fresh, bob); err != nil || isAdmin {
		t.Errorf("expected bob not to be admin of the new room (err %v)", err)
	}
}

// --- Admins ---

func TestAddRoomAdmin(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)
	bob := createTestUser(t, st, "bob")

	if isAdmin, err := st.IsRoomAdmin(id, bob); err != nil || isAdmin {
		t.Fatalf("expected bob not to start as admin (err %v)", err)
	}

	if err := st.AddRoomAdmin(id, bob); err != nil {
		t.Fatalf("AddRoomAdmin: %v", err)
	}
	if isAdmin, err := st.IsRoomAdmin(id, bob); err != nil || !isAdmin {
		t.Errorf("expected bob to be admin (err %v)", err)
	}
}

func TestAddRoomAdminTwiceIsErrAlreadyAdmin(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)
	bob := createTestUser(t, st, "bob")
	if err := st.AddRoomAdmin(id, bob); err != nil {
		t.Fatal(err)
	}

	if err := st.AddRoomAdmin(id, bob); !errors.Is(err, ErrAlreadyAdmin) {
		t.Errorf("expected ErrAlreadyAdmin, got %v", err)
	}
}

// Only the primary key violation means "already admin". A room or user that
// doesn't exist breaks a foreign key instead.
func TestAddRoomAdminForMissingRowsIsNotErrAlreadyAdmin(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)

	cases := []struct {
		why            string
		roomID, userID int64
	}{
		{"missing user", id, 9999},
		{"missing room", 9999, owner},
	}
	for _, tc := range cases {
		err := st.AddRoomAdmin(tc.roomID, tc.userID)
		if err == nil {
			t.Errorf("%s: expected an error", tc.why)
			continue
		}
		if errors.Is(err, ErrAlreadyAdmin) {
			t.Errorf("%s: expected a foreign key failure, not ErrAlreadyAdmin: %v", tc.why, err)
		}
	}
}

func TestRemoveRoomAdmin(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)
	bob := createTestUser(t, st, "bob")
	if err := st.AddRoomAdmin(id, bob); err != nil {
		t.Fatal(err)
	}

	if err := st.RemoveRoomAdmin(id, bob); err != nil {
		t.Fatalf("RemoveRoomAdmin: %v", err)
	}
	if isAdmin, err := st.IsRoomAdmin(id, bob); err != nil || isAdmin {
		t.Errorf("expected bob not to be admin any more (err %v)", err)
	}
}

func TestRemoveRoomAdminWhoIsNotAdminIsErrNotAdmin(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)
	bob := createTestUser(t, st, "bob")

	if err := st.RemoveRoomAdmin(id, bob); !errors.Is(err, ErrNotAdmin) {
		t.Errorf("expected ErrNotAdmin, got %v", err)
	}
}

// The owner is rooms.owner_id, not a row in room_admins, but still counts as
// an admin.
func TestOwnerIsAdminWithoutARow(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)

	isAdmin, err := st.IsRoomAdmin(id, owner)
	if err != nil {
		t.Fatal(err)
	}
	if !isAdmin {
		t.Error("expected the owner to be admin")
	}
	if n := count(t, st.db, `SELECT COUNT(*) FROM room_admins WHERE room_id = ?`, id); n != 0 {
		t.Errorf("expected no room_admins row for the owner, found %d", n)
	}
}

// Owning one room gives nothing in another, and #general has no owner, so no
// one is its admin.
func TestAdminOfOneRoomIsNotAdminOfAnother(t *testing.T) {
	st, owner := newRoomTestStore(t)
	createTestRoom(t, st, "lounge", owner)
	bob := createTestUser(t, st, "bob")
	games := createTestRoom(t, st, "games", bob)
	general, err := st.RoomByName("general")
	if err != nil {
		t.Fatal(err)
	}

	if isAdmin, err := st.IsRoomAdmin(games, owner); err != nil || isAdmin {
		t.Errorf("expected lounge's owner not to be admin of games (err %v)", err)
	}
	if isAdmin, err := st.IsRoomAdmin(general.ID, owner); err != nil || isAdmin {
		t.Errorf("expected no one to be admin of #general (err %v)", err)
	}
}

func TestRoomAdminsListsUsernamesInOrder(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)
	for _, name := range []string{"carol", "bob"} {
		if err := st.AddRoomAdmin(id, createTestUser(t, st, name)); err != nil {
			t.Fatal(err)
		}
	}
	other := createTestRoom(t, st, "games", owner)
	if err := st.AddRoomAdmin(other, createTestUser(t, st, "dave")); err != nil {
		t.Fatal(err)
	}

	admins, err := st.RoomAdmins(id)
	if err != nil {
		t.Fatalf("RoomAdmins: %v", err)
	}
	want := []string{"bob", "carol"}
	if !slices.Equal(admins, want) {
		t.Errorf("expected %v (no owner, no admins of other rooms), got %v", want, admins)
	}
}

func TestRoomAdminsOfARoomWithNoneIsEmpty(t *testing.T) {
	st, owner := newRoomTestStore(t)
	id := createTestRoom(t, st, "lounge", owner)

	admins, err := st.RoomAdmins(id)
	if err != nil {
		t.Fatalf("RoomAdmins: %v", err)
	}
	if len(admins) != 0 {
		t.Errorf("expected no admins, got %v", admins)
	}
}

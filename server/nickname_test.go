package main

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
)

// Bug 3: nicknameTaken only checked users who were online, and registering set
// the nickname to the username without checking at all. Two users could end up
// with the same nickname, and /pm then picked one of them at random.

// onlineClient registers a user and connects them the way registerClient does:
// the client's user is the same *User that's stored in s.users.
func onlineClient(t *testing.T, s *Server, room *Room, username string) *Client {
	t.Helper()

	user, err := s.RegisterUser(username, "password")
	if err != nil {
		t.Fatal(err)
	}

	client := newTestClient(t, username)
	client.SetUser(user)

	if err := s.addClient(client); err != nil {
		t.Fatal(err)
	}
	room.Add(client)

	return client
}

// lastMessageType drains the client's outbox and returns the type of the last
// message, or "" if nothing was sent.
func lastMessageType(client *Client) string {
	last := ""
	for len(client.outbox) > 0 {
		last = (<-client.outbox).Type
	}
	return last
}

// Fails before the fix.
func TestNickRejectsNicknameOfOfflineUser(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newTestServer()
	room := NewRoom("general")

	if _, err := s.RegisterUser("bob", "password"); err != nil {
		t.Fatal(err)
	}

	alice := onlineClient(t, s, room, "alice")
	lastMessageType(alice)

	s.commandNick(alice, []string{"BOB"})

	if got := lastMessageType(alice); got != "error" {
		t.Errorf("expected an error, got %q", got)
	}
	if got := alice.User().Nickname(); got != "alice" {
		t.Errorf("expected alice to keep her nickname, got %q", got)
	}
}

// Fails before the fix.
func TestRegisterRejectsNameInUseAsNickname(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newTestServer()
	room := NewRoom("general")

	alice := onlineClient(t, s, room, "alice")
	s.commandNick(alice, []string{"Carol"})
	if got := alice.User().Nickname(); got != "Carol" {
		t.Fatalf("setup: expected alice to become Carol, got %q", got)
	}

	// Alice goes offline. Her nickname is still hers.
	s.removeClient(alice)

	_, err := s.RegisterUser("carol", "password")
	if !errors.Is(err, ErrUsernameTaken) {
		t.Errorf("expected ErrUsernameTaken, got %v", err)
	}

	if _, err := s.FindUser("carol"); err == nil {
		t.Error("expected carol not to be registered")
	}
}

// Passes before the fix: changing the case of your own nickname is allowed.
func TestNickAllowsChangingCaseOfOwnNickname(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newTestServer()
	room := NewRoom("general")

	alice := onlineClient(t, s, room, "alice")
	lastMessageType(alice)

	s.commandNick(alice, []string{"ALICE"})

	if got := alice.User().Nickname(); got != "ALICE" {
		t.Errorf("expected nickname ALICE, got %q", got)
	}
}

// Passes before the fix: a free nickname still works.
func TestNickAllowsFreeNickname(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newTestServer()
	room := NewRoom("general")

	if _, err := s.RegisterUser("bob", "password"); err != nil {
		t.Fatal(err)
	}
	alice := onlineClient(t, s, room, "alice")

	s.commandNick(alice, []string{"Zed"})

	if got := alice.User().Nickname(); got != "Zed" {
		t.Errorf("expected nickname Zed, got %q", got)
	}
}

// Passes before the fix, and must keep passing: a config.json written by the
// buggy version may already contain duplicate nicknames. The server must still
// start, so don't put the new nickname check inside AddUser (loadConfig uses it).
func TestLoadConfigToleratesExistingDuplicateNicknames(t *testing.T) {
	t.Chdir(t.TempDir())

	config := Config{
		ServerName: "TuChat",
		Rooms:      []RoomConfig{{Name: "general"}},
		Users: []UserConfig{
			{Username: "alice", Nickname: "Sam", PasswordHash: "x"},
			{Username: "bob", Nickname: "sam", PasswordHash: "x"},
		},
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("config.json", data, 0o600); err != nil {
		t.Fatal(err)
	}

	s := newTestServer()
	if err := s.loadConfig(); err != nil {
		t.Fatalf("expected the server to load an existing config with duplicates, got %v", err)
	}
	if len(s.users) != 2 {
		t.Errorf("expected 2 users, got %d", len(s.users))
	}
}

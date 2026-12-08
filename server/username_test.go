package main

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"tuchat/protocol"
)

// Usernames could contain spaces and tabs. Commands split their arguments on
// whitespace, so nobody could /kick, /pm or /addadmin a user named "bob smith".
// ValidateUsername now rejects any whitespace, and addClient uses it instead of
// repeating its checks. Decided 2026-12-07: accounts already saved with
// whitespace still load, but can no longer log in.

// Fails before the fix.
func TestValidateUsernameRejectsWhitespace(t *testing.T) {
	names := []string{
		"bob smith",
		"bob\tsmith",
		" bob",
		"bob ",
		"bob\nsmith",
		"bob smith", // no-break space
		"bob　smith", // ideographic space
	}

	for _, name := range names {
		if err := ValidateUsername(name); !errors.Is(err, ErrUsernameFormat) {
			t.Errorf("ValidateUsername(%q): expected ErrUsernameFormat, got %v", name, err)
		}
	}
}

// Passes before the fix: names without whitespace are still fine.
func TestValidateUsernameAcceptsNamesWithoutWhitespace(t *testing.T) {
	for _, name := range []string{"bob", "bob_smith", "Bob-1", "bob.smith", "émile"} {
		if err := ValidateUsername(name); err != nil {
			t.Errorf("ValidateUsername(%q): expected no error, got %v", name, err)
		}
	}
}

// Fails before the fix.
func TestRegisterRejectsWhitespace(t *testing.T) {
	s := newTestServer()

	if _, err := s.RegisterUser("bob smith", "password"); !errors.Is(err, ErrUsernameFormat) {
		t.Errorf("expected ErrUsernameFormat, got %v", err)
	}
	if _, err := s.FindUser("bob smith"); err == nil {
		t.Error("expected bob smith not to be registered")
	}
}

// Fails before the fix. A user restored from an old config.json skips
// RegisterUser, so addClient is where they get stopped.
func TestAddClientRejectsWhitespace(t *testing.T) {
	s := newTestServer()

	client := newTestClient(t, "bob smith")

	if err := s.addClient(client); !errors.Is(err, ErrUsernameFormat) {
		t.Errorf("expected ErrUsernameFormat, got %v", err)
	}
	if len(s.clientsSnapshot()) != 0 {
		t.Error("expected bob smith not to be connected")
	}
}

// Fails before the fix. What an existing user with a space in their name sees:
// the right password, but an error instead of auth_success.
func TestOldWhitespaceAccountCannotLogIn(t *testing.T) {
	s, _ := startTestServer(t)

	user, err := NewUser("bob smith", "password")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddUser(user); err != nil {
		t.Fatal(err)
	}

	c := dialTestServer(t, s)
	c.waitFor(protocol.TypeAuthPrompt)
	c.send(protocol.Message{Type: protocol.TypeLogin, Username: "bob smith", Password: "password"})

	reply := c.waitForAny(protocol.TypeError, protocol.TypeAuthSuccess)
	if reply.Type != protocol.TypeError {
		t.Fatalf("expected an error, got %q", reply.Type)
	}
	if reply.Message != ErrUsernameFormat.Error() {
		t.Errorf("expected %q, got %q", ErrUsernameFormat.Error(), reply.Message)
	}
}

// Passes before the fix, and must keep passing: the server must still start
// with an old config.json that has a whitespace username in it, so don't put
// the new check in AddUser or loadConfig.
func TestLoadConfigToleratesWhitespaceUsernames(t *testing.T) {
	user, err := NewUser("bob smith", "password")
	if err != nil {
		t.Fatal(err)
	}

	config := map[string]any{
		"server_name": "TuChat",
		"rooms":       []map[string]any{{"name": "general"}},
		"users": []map[string]any{
			{"username": "bob smith", "password_hash": user.PasswordHash()},
		},
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(t.TempDir())
	if err := os.WriteFile("config.json", data, 0o600); err != nil {
		t.Fatal(err)
	}

	s := newTestServer()
	if err := s.loadConfig(); err != nil {
		t.Fatalf("expected an old config.json to load, got %v", err)
	}
	if _, err := s.FindUser("bob smith"); err != nil {
		t.Errorf("expected bob smith to be loaded: %v", err)
	}
}

// waitForAny reads until a message of one of the given types arrives.
func (c *testConn) waitForAny(types ...string) protocol.Message {
	c.t.Helper()
	for {
		c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if !c.in.Scan() {
			c.t.Fatalf("connection ended while waiting for %v", types)
		}
		var msg protocol.Message
		if err := json.Unmarshal(c.in.Bytes(), &msg); err != nil {
			c.t.Fatal(err)
		}
		if slices.Contains(types, msg.Type) {
			return msg
		}
	}
}

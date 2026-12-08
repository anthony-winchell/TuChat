package main

import (
	"errors"
	"testing"
)

// Usernames could contain spaces and tabs. Commands split their arguments on
// whitespace, so nobody could /kick, /pm or /addadmin a user named "bob smith".
// ValidateUsername now rejects any whitespace, and addClient uses it instead of
// repeating its checks.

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

// Fails before the fix: addClient checks names with ValidateUsername too.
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

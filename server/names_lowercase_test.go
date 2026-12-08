package main

import (
	"errors"
	"testing"

	"tuchat/protocol"
)

// One name per user: names are lowercase, everywhere (decided 2026-12-08).
// Registering as "Alice" makes you "alice" in logins, commands, chat and
// config.json, so every map and comparison uses the same form and no separate
// lookup key is needed.
//
// All of these pass now. They guard the rule while the nickname code is removed:
// once nothing shows a nickname, any spot that compares or stores a name in a
// different form shows up here.

// Registration lowercases the name.
func TestNamesAreLowercase(t *testing.T) {
	t.Chdir(t.TempDir())
	s := newTestServer()

	user, err := s.RegisterUser("Alice", "password")
	if err != nil {
		t.Fatal(err)
	}
	if user.Username() != "alice" {
		t.Errorf("expected alice, got %q", user.Username())
	}

	restarted := newTestServer()
	if err := restarted.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.AuthenticateUser("ALICE", "password"); err != nil {
		t.Errorf("expected to log in as ALICE after a restart, got %v", err)
	}
}

func TestRegisterRejectsNameThatDiffersOnlyInCase(t *testing.T) {
	s := newTestServer()

	if _, err := s.RegisterUser("Alice", "password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterUser("ALICE", "password"); !errors.Is(err, ErrUsernameTaken) {
		t.Errorf("expected ErrUsernameTaken, got %v", err)
	}
}

func TestLoginIgnoresCase(t *testing.T) {
	s := newTestServer()

	if _, err := s.RegisterUser("Alice", "password"); err != nil {
		t.Fatal(err)
	}
	for _, name := range nameVariants {
		if _, err := s.AuthenticateUser(name, "password"); err != nil {
			t.Errorf("AuthenticateUser(%q): %v", name, err)
		}
	}
}

// The room creator ("Owner") owns the room, and owner-only commands work for them.
func TestRoomCreatorKeepsOwnerPowers(t *testing.T) {
	s, owner, _, lounge := setupNameTest(t)

	s.executeCommand(owner, "/settopic hello")

	if lounge.Topic() != "hello" {
		t.Errorf("expected the owner to set the topic, got error %q", lastMessageType(owner))
	}
}

// /users marks the owner and the admins, which compares names with the room's
// owner and admin lists.
func TestUsersListMarksOwnerAndAdmins(t *testing.T) {
	s, owner, alice, _ := setupNameTest(t)
	s.executeCommand(owner, "/addadmin alice")
	drainOutbox(alice)

	s.executeCommand(alice, "/users")

	var summaries []protocol.UserSummary
	for len(alice.outbox) > 0 {
		if msg := <-alice.outbox; msg.Type == protocol.TypeUsers {
			summaries = msg.Users
		}
	}
	if len(summaries) != 2 {
		t.Fatalf("expected 2 users, got %d", len(summaries))
	}

	admins, owners := 0, 0
	for _, summary := range summaries {
		if summary.Admin {
			admins++
		}
		if summary.Owner {
			owners++
		}
	}
	if admins != 2 || owners != 1 {
		t.Errorf("expected 2 admins and 1 owner, got %d admins and %d owners", admins, owners)
	}
}

// /kick refuses to kick the owner, which compares the target with the room's owner.
func TestAdminCannotKickRoomOwner(t *testing.T) {
	s, owner, alice, lounge := setupNameTest(t)
	s.executeCommand(owner, "/addadmin alice")
	drainOutbox(alice)

	s.executeCommand(alice, "/kick owner")

	if owner.Room() != lounge {
		t.Error("expected the owner to stay in #lounge")
	}
	if got := lastMessageType(alice); got != protocol.TypeError {
		t.Errorf("expected an error for alice, got %q", got)
	}
}

// The server owner is set by name (TUCHAT_OWNER or -owner) in any case, before
// or after they register.
func TestServerOwnerMatchesWhateverTheCase(t *testing.T) {
	for _, configured := range []string{"anthony", "Anthony", "ANTHONY"} {
		t.Run(configured, func(t *testing.T) {
			t.Chdir(t.TempDir())

			s := newLogTestServer(t)
			s.InitializeCommands()
			s.SetOwner(configured)
			anthony := onlineClient(t, s, s.rooms["general"], "Anthony")

			s.executeCommand(anthony, "/serverrename Renamed")

			if s.Name() != "Renamed" {
				t.Errorf("owner set as %q: expected Anthony to rename the server", configured)
			}
		})
	}
}

// Room owners and admins are saved by name and still match their users after a
// restart.
func TestRoomOwnerAndAdminsSurviveRestart(t *testing.T) {
	s, owner, _, _ := setupNameTest(t)
	s.executeCommand(owner, "/addadmin alice")
	if err := s.SaveConfig(); err != nil {
		t.Fatal(err)
	}

	restarted := newTestServer()
	if err := restarted.loadConfig(); err != nil {
		t.Fatal(err)
	}
	lounge := restarted.rooms["lounge"]
	if lounge == nil {
		t.Fatal("expected #lounge after a restart")
	}

	for _, name := range []string{"owner", "alice"} {
		user, err := restarted.FindUser(name)
		if err != nil {
			t.Fatal(err)
		}
		client := reconnect(user)
		lounge.Add(client)

		if err := lounge.RequireAdmin(client); err != nil {
			t.Errorf("expected %s to still be an admin of #lounge: %v", name, err)
		}
		if name == "owner" {
			if err := lounge.RequireOwner(client); err != nil {
				t.Errorf("expected owner to still own #lounge: %v", err)
			}
		}
	}
}

package main

import (
	"slices"
	"testing"

	"tuchat/protocol"
)

// One name per user, part (a): every command that takes a user finds them by
// the name they registered with, ignoring case. Before this, /kick looked up the
// nickname and cared about case, /pm looked up the nickname, and /addadmin and
// /removeadmin looked up the username.
//
// These tests only use commands (executeCommand), not nickname functions, so
// they keep working after part (b) removes nicknames.

// The tests register "Alice" with a capital letter so case differences show.
var nameVariants = []string{"Alice", "alice", "ALICE", "aLiCe"}

// setupNameTest returns a server where Owner owns #lounge and Alice is in it.
func setupNameTest(t *testing.T) (s *Server, owner, alice *Client, lounge *Room) {
	t.Helper()
	t.Chdir(t.TempDir())

	s = newLogTestServer(t)
	useStoreFile(t, s, "tuchat.db")
	s.InitializeCommands()
	general := s.rooms["general"]

	owner = onlineClient(t, s, general, "Owner")
	alice = onlineClient(t, s, general, "Alice")
	lounge = joinRoom(t, s, owner, "lounge")
	joinRoom(t, s, alice, "lounge")
	drainOutbox(owner)

	return s, owner, alice, lounge
}

// receivedPM drains the client's outbox and reports whether a PM with the
// given text was in it.
func receivedPM(client *Client, text string) bool {
	found := false
	for len(client.outbox) > 0 {
		msg := <-client.outbox
		if msg.Type == protocol.TypePM && msg.Message == text {
			found = true
		}
	}
	return found
}

// Fails before the fix for every spelling except "Alice": /kick compared the
// nickname exactly.
func TestKickFindsUserByNameIgnoringCase(t *testing.T) {
	for _, name := range nameVariants {
		t.Run(name, func(t *testing.T) {
			s, owner, alice, _ := setupNameTest(t)

			s.executeCommand(owner, "/kick "+name)

			if alice.Room() != s.rooms["general"] {
				t.Errorf("/kick %s: expected Alice to be kicked to #general", name)
			}
		})
	}
}

// Passes before the fix: /pm already ignored case. Keeps the fix honest.
func TestPMFindsUserByNameIgnoringCase(t *testing.T) {
	for _, name := range nameVariants {
		t.Run(name, func(t *testing.T) {
			s, owner, alice, _ := setupNameTest(t)
			drainOutbox(alice)

			s.executeCommand(owner, "/pm "+name+" hello")

			if !receivedPM(alice, "hello") {
				t.Errorf("/pm %s: expected Alice to get the message", name)
			}
		})
	}
}

// Passes before the fix: these already looked up the username, ignoring case.
func TestAddAdminAndRemoveAdminIgnoreCase(t *testing.T) {
	for _, name := range nameVariants {
		t.Run(name, func(t *testing.T) {
			s, owner, alice, lounge := setupNameTest(t)

			s.executeCommand(owner, "/addadmin "+name)
			if !slices.Contains(lounge.Admins(), alice) {
				t.Fatalf("/addadmin %s: expected Alice to be an admin", name)
			}

			s.executeCommand(owner, "/removeadmin "+name)
			if slices.Contains(lounge.Admins(), alice) {
				t.Errorf("/removeadmin %s: expected Alice to no longer be an admin", name)
			}
		})
	}
}

// Fails before the fix, except /addadmin. Alice tries to rename herself to Zed.
// That used to change her nickname; now /nick is an unknown command. Either way,
// every command must keep finding her as Alice, and Zed must not be anyone.
func TestCommandsTakeTheRegisteredNameNotANickname(t *testing.T) {
	setup := func(t *testing.T) (*Server, *Client, *Client, *Room) {
		s, owner, alice, lounge := setupNameTest(t)
		s.executeCommand(alice, "/nick Zed")
		drainOutbox(alice)
		drainOutbox(owner)
		return s, owner, alice, lounge
	}

	t.Run("/pm alice", func(t *testing.T) {
		s, owner, alice, _ := setup(t)

		s.executeCommand(owner, "/pm alice hello")

		if !receivedPM(alice, "hello") {
			t.Error("expected Alice to get the message")
		}
	})

	t.Run("/pm Zed", func(t *testing.T) {
		s, owner, alice, _ := setup(t)

		s.executeCommand(owner, "/pm Zed hello")

		if receivedPM(alice, "hello") {
			t.Error("expected no one to be found as Zed")
		}
		if got := lastMessageType(owner); got != protocol.TypeError {
			t.Errorf("expected an error for the sender, got %q", got)
		}
	})

	t.Run("/kick alice", func(t *testing.T) {
		s, owner, alice, _ := setup(t)

		s.executeCommand(owner, "/kick alice")

		if alice.Room() != s.rooms["general"] {
			t.Error("expected Alice to be kicked to #general")
		}
	})

	t.Run("/kick Zed", func(t *testing.T) {
		s, owner, alice, lounge := setup(t)

		s.executeCommand(owner, "/kick Zed")

		if alice.Room() != lounge {
			t.Error("expected no one to be found as Zed, but Alice was kicked")
		}
		if got := lastMessageType(owner); got != protocol.TypeError {
			t.Errorf("expected an error for the kicker, got %q", got)
		}
	})

	t.Run("/addadmin alice", func(t *testing.T) {
		s, owner, alice, lounge := setup(t)

		s.executeCommand(owner, "/addadmin alice")

		if !slices.Contains(lounge.Admins(), alice) {
			t.Error("expected Alice to be an admin")
		}
	})
}

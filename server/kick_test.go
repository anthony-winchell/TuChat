package main

import (
	"testing"
)

// Bug 5: moving a client between rooms left a gap where client.Room() was nil.
// KickUser set the target's room to nil before JoinRoom moved them to #general,
// and JoinRoom and DeleteRoom removed a client from the old room before adding
// them to the new one. A command the target ran in that gap (/topic, /room,
// /users, ...) dereferenced the nil room and panicked. The panic was recovered,
// but it skipped the leave cleanup in handleConnection, and the kicker's
// JoinRoom could then add the dead client to #general for good.

// watchForNilRoom checks client.Room() in a tight loop on another goroutine
// until the returned function is called. That function returns how many times
// the room was nil. It doesn't return until the watcher is running.
func watchForNilRoom(client *Client) (stop func() int) {
	started := make(chan struct{})
	done := make(chan struct{})
	result := make(chan int)

	go func() {
		nils := 0
		if client.Room() == nil {
			nils++
		}
		close(started)

		for {
			select {
			case <-done:
				result <- nils
				return
			default:
				if client.Room() == nil {
					nils++
				}
			}
		}
	}()

	<-started
	return func() int {
		close(done)
		return <-result
	}
}

func joinRoom(t *testing.T, s *Server, client *Client, roomName string) *Room {
	t.Helper()

	if err := s.JoinRoom(client, roomName, ""); err != nil {
		t.Fatal(err)
	}
	drainOutbox(client)

	return client.Room()
}

const roomMoves = 200

// Fails before the fix.
func TestKickNeverLeavesTargetWithoutRoom(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newLogTestServer(t)
	general := s.rooms["general"]
	owner := onlineClient(t, s, general, "owner")
	target := onlineClient(t, s, general, "target")
	joinRoom(t, s, owner, "lounge")

	gaps := 0
	for range roomMoves {
		joinRoom(t, s, target, "lounge")

		stop := watchForNilRoom(target)
		s.commandKickUser(owner, "target")
		if stop() > 0 {
			gaps++
		}

		if target.Room() != general {
			t.Fatalf("expected the kicked user to be in #general, got %v", target.Room())
		}
		drainOutbox(owner)
		drainOutbox(target)
	}

	if gaps > 0 {
		t.Errorf("the kicked user had no room for a moment in %d of %d kicks", gaps, roomMoves)
	}
}

// Fails before the fix.
func TestJoinNeverLeavesClientWithoutRoom(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newLogTestServer(t)
	general := s.rooms["general"]
	alice := onlineClient(t, s, general, "alice")
	joinRoom(t, s, alice, "lounge")
	joinRoom(t, s, alice, "general")

	gaps := 0
	for i := range roomMoves {
		next := "lounge"
		if i%2 == 1 {
			next = "general"
		}

		stop := watchForNilRoom(alice)
		joinRoom(t, s, alice, next)
		if stop() > 0 {
			gaps++
		}
	}

	if gaps > 0 {
		t.Errorf("the user had no room for a moment in %d of %d joins", gaps, roomMoves)
	}
}

// Fails before the fix.
func TestDeleteRoomNeverLeavesMembersWithoutRoom(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newLogTestServer(t)
	general := s.rooms["general"]
	owner := onlineClient(t, s, general, "owner")
	member := onlineClient(t, s, general, "member")

	gaps := 0
	for range roomMoves {
		joinRoom(t, s, owner, "lounge")
		joinRoom(t, s, member, "lounge")

		stop := watchForNilRoom(member)
		s.commandDeleteRoom(owner)
		if stop() > 0 {
			gaps++
		}

		if member.Room() != general {
			t.Fatalf("expected the member to be moved to #general, got %v", member.Room())
		}
		drainOutbox(owner)
		drainOutbox(member)
	}

	if gaps > 0 {
		t.Errorf("a member had no room for a moment in %d of %d deletes", gaps, roomMoves)
	}
}

// Fails before the fix. Even with no gap left, a client can still be without a
// room (for example while disconnecting), so room commands must check for it.
func TestRoomCommandsWithoutRoomDontPanic(t *testing.T) {
	tests := []struct {
		input     string
		wantError bool
	}{
		{"/users", true},
		{"/room", true},
		{"/topic", true},
		{"/leave", true},
		{"/kick bob", true},
		{"/settopic hello", true},
		{"/rename lounge", true},
		{"/delete", true},
		{"/history", true},
		{"/setpassword secret", true},
		{"/addadmin bob", true},
		{"/removeadmin bob", true},
		// Changing your nickname doesn't need a room, so it may succeed.
		{"/nick Alicia", false},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			t.Chdir(t.TempDir())

			s := newLogTestServer(t)
			s.InitializeCommands()
			general := s.rooms["general"]
			onlineClient(t, s, general, "bob")
			alice := onlineClient(t, s, general, "alice")

			general.Remove(alice)
			drainOutbox(alice)

			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("%s panicked with no room: %v", tt.input, r)
					}
				}()
				s.executeCommand(alice, tt.input)
			}()

			if got := lastMessageType(alice); tt.wantError && got != "error" {
				t.Errorf("expected an error reply, got %q", got)
			}
		})
	}
}

// Passes before the fix: what a kick should do. Keeps the fix honest.
func TestKickMovesTargetToGeneral(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newLogTestServer(t)
	general := s.rooms["general"]
	owner := onlineClient(t, s, general, "owner")
	target := onlineClient(t, s, general, "target")
	lounge := joinRoom(t, s, owner, "lounge")
	joinRoom(t, s, target, "lounge")

	s.commandKickUser(owner, "target")

	if target.Room() != general {
		t.Errorf("expected the target's room to be #general, got %v", target.Room())
	}
	if !general.Has(target) {
		t.Error("expected #general to list the target")
	}
	if lounge.Has(target) {
		t.Error("expected #lounge to no longer list the target")
	}
	if owner.Room() != lounge {
		t.Error("expected the owner to stay in #lounge")
	}
}

// Passes before the fix: deleting a room moves everyone to #general.
func TestDeleteRoomMovesMembersToGeneral(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newLogTestServer(t)
	general := s.rooms["general"]
	owner := onlineClient(t, s, general, "owner")
	member := onlineClient(t, s, general, "member")
	lounge := joinRoom(t, s, owner, "lounge")
	joinRoom(t, s, member, "lounge")

	s.commandDeleteRoom(owner)

	for _, client := range []*Client{owner, member} {
		name := client.User().Username()
		if client.Room() != general {
			t.Errorf("expected %s's room to be #general, got %v", name, client.Room())
		}
		if !general.Has(client) {
			t.Errorf("expected #general to list %s", name)
		}
		if lounge.Has(client) {
			t.Errorf("expected #lounge to no longer list %s", name)
		}
	}
}

// Fails before the fix: Remove cleared the client's room even when the client
// had already moved on. Moving "add to the new room, then remove from the old
// one" depends on it not doing that.
func TestRemoveClearsRoomOnlyForThatRoom(t *testing.T) {
	general := NewRoom("general")
	lounge := NewRoom("lounge")
	client := newTestClient(t, "alice")

	general.Add(client)
	general.Remove(client)
	if client.Room() != nil {
		t.Errorf("expected no room after leaving, got %v", client.Room())
	}

	lounge.Add(client)
	general.Remove(client)
	if client.Room() != lounge {
		t.Errorf("removing alice from a room she isn't in changed her room to %v", client.Room())
	}
}

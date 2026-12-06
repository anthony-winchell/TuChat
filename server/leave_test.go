package main

import (
	"net"
	"slices"
	"sync"
	"testing"
)

// A user who disconnects while being kicked could stay in #general's user list
// for good. A kick is two steps: room.KickUser takes the target out of the old
// room, then JoinRoom adds them to #general. The disconnect cleanup in
// handleConnection takes the client out of whatever room it is in. If the
// cleanup runs between the kicker's two steps, or reads the client's room
// just before the kicker moves it, nothing ever removes the dead client from
// #general.
//
// The fix: the cleanup lives in leaveOnDisconnect (deferred in
// handleConnection), which marks the client as leaving, and Room.Add refuses
// a client that is leaving.

// reconnect returns a new client for an existing user, without the bcrypt
// cost of registering a new user each time.
func reconnect(user *User) *Client {
	serverConn, clientConn := net.Pipe()
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := clientConn.Read(buf); err != nil {
				return
			}
		}
	}()

	c := newClient(serverConn)
	c.SetUser(user)
	return c
}

// Fails before the fix. Forces the wide interleaving: the target's cleanup runs
// completely between the kicker's KickUser and JoinRoom.
func TestKickedUserWhoLeftIsNotAddedToGeneral(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newLogTestServer(t)
	general := s.rooms["general"]
	onlineClient(t, s, general, "owner")
	target := onlineClient(t, s, general, "target")
	lounge := joinRoom(t, s, target, "lounge")

	// The kicker's first step.
	if err := lounge.KickUser(target); err != nil {
		t.Fatal(err)
	}

	// The target disconnects.
	s.leaveOnDisconnect(target)

	// The kicker's second step.
	if err := s.JoinRoom(target, "general", ""); err != nil {
		t.Logf("JoinRoom returned %v", err)
	}

	if slices.Contains(general.Users(), target) {
		t.Error("the disconnected user was added to #general's user list")
	}
	if target.Room() != nil {
		t.Errorf("expected the disconnected user to have no room, got #%s", target.Room().Name())
	}
}

const kickRaces = 1000

// Fails before the fix in most runs, not all: the race window is tiny.
// TestKickedUserWhoLeftIsNotAddedToGeneral is the reliable one. This runs /kick and the
// disconnect cleanup at the same time, so every interleaving gets a chance.
func TestKickRacingDisconnectLeavesNoGhost(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newLogTestServer(t)
	s.InitializeCommands()
	general := s.rooms["general"]
	owner := onlineClient(t, s, general, "owner")
	user := onlineClient(t, s, general, "target").User()
	joinRoom(t, s, owner, "lounge")

	ghosts := 0
	for range kickRaces {
		target := reconnect(user)
		general.Add(target)
		joinRoom(t, s, target, "lounge")

		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Go(func() {
			<-start
			s.commandKickUser(owner, "target")
		})
		wg.Go(func() {
			<-start
			s.leaveOnDisconnect(target)
		})
		close(start)
		wg.Wait()

		if slices.Contains(general.Users(), target) {
			ghosts++
			general.Remove(target) // reset for the next round
		}
		drainOutbox(owner)
		drainOutbox(target)
	}

	if ghosts > 0 {
		t.Errorf("a disconnected user stayed in #general after %d of %d kicks", ghosts, kickRaces)
	}
}

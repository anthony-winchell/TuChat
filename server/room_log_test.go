package main

import (
	"errors"
	"os"
	"testing"
	"time"
)

// Bug 2: DeleteRoom and RenameRoom only handled a room's log file if it was
// already open in s.chatLogs, which only happens after someone chats in the
// room after the server starts. A log from an earlier run was left behind, and
// a new room with the same name inherited it through /history.

// writeOldLog simulates a log file left by an earlier server run: it is on
// disk, but this server has never opened it.
func writeOldLog(t *testing.T, roomName string, messages ...string) {
	t.Helper()

	chatLog, err := NewChatLog(roomName)
	if err != nil {
		t.Fatal(err)
	}
	defer chatLog.Close()

	for _, message := range messages {
		err := chatLog.Write(LogEntry{
			Nickname:  "bob",
			Message:   message,
			Timestamp: time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// newLogTestServer returns a server with #general, and closes every chat log
// it opened when the test ends (Windows can't delete a temp dir with open files).
func newLogTestServer(t *testing.T) *Server {
	t.Helper()

	s := newTestServer()
	if err := s.AddRoom(NewRoom("general")); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		for _, chatLog := range s.chatLogs {
			chatLog.Close()
		}
	})

	return s
}

func drainOutbox(client *Client) {
	for len(client.outbox) > 0 {
		<-client.outbox
	}
}

// historyFor runs /history for the client and returns the message text of each entry.
func historyFor(t *testing.T, s *Server, client *Client) []string {
	t.Helper()

	drainOutbox(client)
	s.commandHistory(client, nil)

	if len(client.outbox) == 0 {
		t.Fatal("expected a history message, got nothing")
	}

	msg := <-client.outbox
	if msg.Type != "history" {
		t.Fatalf("expected a history message, got %q: %s", msg.Type, msg.Message)
	}

	messages := make([]string, 0, len(msg.History))
	for _, entry := range msg.History {
		messages = append(messages, entry.Message)
	}
	return messages
}

func assertNoFile(t *testing.T, path string) {
	t.Helper()

	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected %s to be gone, but it still exists", path)
	}
}

func assertFile(t *testing.T, path string) {
	t.Helper()

	if _, err := os.Stat(path); err != nil {
		t.Errorf("expected %s to exist: %v", path, err)
	}
}

// Fails before the fix.
func TestDeleteRoomRemovesLogNotOpenedThisSession(t *testing.T) {
	t.Chdir(t.TempDir())
	writeOldLog(t, "secret", "the password is hunter2")

	s := newLogTestServer(t)
	room := NewRoom("secret")
	if err := s.AddRoom(room); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteRoom(room); err != nil {
		t.Fatal(err)
	}

	assertNoFile(t, "logs/secret.log")
}

// Fails before the fix.
func TestRenameRoomMovesLogNotOpenedThisSession(t *testing.T) {
	t.Chdir(t.TempDir())
	writeOldLog(t, "old", "first", "second")

	s := newLogTestServer(t)
	room := NewRoom("old")
	if err := s.AddRoom(room); err != nil {
		t.Fatal(err)
	}

	if err := s.RenameRoom(room, "new"); err != nil {
		t.Fatal(err)
	}

	assertNoFile(t, "logs/old.log")
	assertFile(t, "logs/new.log")

	client := newTestClient(t, "anthony")
	room.Add(client)

	got := historyFor(t, s, client)
	if len(got) != 2 || got[0] != "first" || got[1] != "second" {
		t.Errorf("expected the renamed room to keep its history [first second], got %v", got)
	}
}

// Fails before the fix. Covers log files already orphaned by older versions of
// the server, such as ones left on the Docker volume by earlier deletes.
func TestNewRoomDoesNotInheritOldLog(t *testing.T) {
	t.Chdir(t.TempDir())
	writeOldLog(t, "secret", "the password is hunter2")

	s := newLogTestServer(t)
	client := newTestClient(t, "anthony")

	if err := s.JoinRoom(client, "secret", ""); err != nil {
		t.Fatal(err)
	}

	if got := historyFor(t, s, client); len(got) != 0 {
		t.Errorf("expected a brand new room to have no history, got %v", got)
	}
}

// Passes before the fix: the case the old code already handled. Keeps the fix honest.
func TestDeleteRoomRemovesOpenLog(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newLogTestServer(t)
	room := NewRoom("secret")
	if err := s.AddRoom(room); err != nil {
		t.Fatal(err)
	}

	chatLog, err := s.getChatLog("secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := chatLog.Write(LogEntry{Nickname: "bob", Message: "hi", Timestamp: time.Now()}); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteRoom(room); err != nil {
		t.Fatal(err)
	}

	assertNoFile(t, "logs/secret.log")
}

// Passes before the fix: the case the old code already handled. Keeps the fix honest.
func TestRenameRoomMovesOpenLog(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newLogTestServer(t)
	room := NewRoom("old")
	if err := s.AddRoom(room); err != nil {
		t.Fatal(err)
	}

	chatLog, err := s.getChatLog("old")
	if err != nil {
		t.Fatal(err)
	}
	if err := chatLog.Write(LogEntry{Nickname: "bob", Message: "hi", Timestamp: time.Now()}); err != nil {
		t.Fatal(err)
	}

	if err := s.RenameRoom(room, "new"); err != nil {
		t.Fatal(err)
	}

	assertNoFile(t, "logs/old.log")

	client := newTestClient(t, "anthony")
	room.Add(client)

	if got := historyFor(t, s, client); len(got) != 1 || got[0] != "hi" {
		t.Errorf("expected the renamed room to keep its history [hi], got %v", got)
	}
}

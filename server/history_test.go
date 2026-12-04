package main

import (
	"fmt"
	"testing"
	"time"
)

// /history used to send one message per log entry. With more entries than the
// outbox holds (64), Send found the outbox full and evicted the client.
func TestHistorySendsOneMessage(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newTestServer()
	client := newTestClient(t, "anthony")

	room := NewRoom("test")
	room.Add(client)

	chatLog, err := s.getChatLog(room.Name())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { chatLog.Close() })

	for i := range 100 {
		err := chatLog.Write(LogEntry{
			Nickname:  "bob",
			Message:   fmt.Sprintf("line %d", i),
			Timestamp: time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	s.commandHistory(client, []string{"100"})

	if got := len(client.outbox); got != 1 {
		t.Fatalf("expected 1 message in the outbox, got %d", got)
	}

	msg := <-client.outbox

	if msg.Type != "history" {
		t.Fatalf("expected type %q, got %q", "history", msg.Type)
	}

	if len(msg.History) != 100 {
		t.Fatalf("expected 100 history entries, got %d", len(msg.History))
	}

	if msg.History[0].Message != "line 0" || msg.History[99].Message != "line 99" {
		t.Fatalf("entries out of order: first=%q last=%q",
			msg.History[0].Message, msg.History[99].Message)
	}
}

// /history with no argument returns the last 20 entries.
func TestHistoryDefaultsToTwenty(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newTestServer()
	client := newTestClient(t, "anthony")

	room := NewRoom("test")
	room.Add(client)

	chatLog, err := s.getChatLog(room.Name())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { chatLog.Close() })

	for i := range 30 {
		err := chatLog.Write(LogEntry{
			Nickname:  "bob",
			Message:   fmt.Sprintf("line %d", i),
			Timestamp: time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	s.commandHistory(client, nil)

	msg := <-client.outbox

	if len(msg.History) != 20 {
		t.Fatalf("expected 20 history entries, got %d", len(msg.History))
	}

	if msg.History[0].Message != "line 10" || msg.History[19].Message != "line 29" {
		t.Fatalf("expected the most recent 20: first=%q last=%q",
			msg.History[0].Message, msg.History[19].Message)
	}
}

// Bad arguments get an error instead of a history message.
func TestHistoryRejectsBadArguments(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newTestServer()

	for _, arg := range []string{"0", "-5", "abc", "301"} {
		client := newTestClient(t, "anthony")
		room := NewRoom("test")
		room.Add(client)

		s.commandHistory(client, []string{arg})

		msg := <-client.outbox
		if msg.Type != "error" {
			t.Errorf("/history %s: expected an error, got %q", arg, msg.Type)
		}
	}
}

package main

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"tuchat/protocol"
)

// One name per user: there are no nicknames. Everything that shows a user
// shows their name, which is lowercase. Old config.json and log files with
// nicknames in them aren't supported; no one has any (decided 2026-12-08).

func shownName(msg protocol.Message) string           { return msg.Username }
func summaryName(summary protocol.UserSummary) string { return summary.Username }
func historyName(entry protocol.HistoryEntry) string  { return entry.Username }

// collect drains each client's outbox into one list.
func collect(clients ...*Client) []protocol.Message {
	var messages []protocol.Message
	for _, client := range clients {
		for len(client.outbox) > 0 {
			messages = append(messages, <-client.outbox)
		}
	}
	return messages
}

// Owner and Alice registered with capitals; nothing the server sends may show
// those capitals, only the names owner and alice.
func TestMessagesShowTheName(t *testing.T) {
	s, owner, alice, _ := setupNameTest(t)
	drainOutbox(alice)

	var messages []protocol.Message
	run := func(client *Client, input string) {
		s.executeCommand(client, input)
		messages = append(messages, collect(owner, alice)...)
	}

	s.broadcastMessage("hi", alice)
	messages = append(messages, collect(owner, alice)...)
	run(owner, "/settopic hello")
	run(owner, "/addadmin alice")
	run(owner, "/removeadmin alice")
	run(owner, "/pm alice hey")
	run(alice, "/users")
	run(owner, "/setpassword secret")
	run(owner, "/setpassword")
	run(owner, "/rename lounge2")
	run(owner, "/kick alice")

	if len(messages) == 0 {
		t.Fatal("expected some messages")
	}

	// Report each problem once; the same message goes to several clients.
	problems := map[string]bool{}
	report := func(format string, args ...any) {
		problem := fmt.Sprintf(format, args...)
		if !problems[problem] {
			problems[problem] = true
			t.Error(problem)
		}
	}

	for _, msg := range messages {
		for _, name := range []string{shownName(msg), msg.Target} {
			if name == "Owner" || name == "Alice" {
				report("%s message shows %q", msg.Type, name)
			}
		}
		if strings.Contains(msg.Message, "Owner") || strings.Contains(msg.Message, "Alice") {
			report("%s message shows a capitalized name: %q", msg.Type, msg.Message)
		}
		for _, summary := range msg.Users {
			if name := summaryName(summary); name != "owner" && name != "alice" {
				report("/users shows %q", name)
			}
		}
	}
}

// The TUI learns its own name from auth_success.
func TestAuthSuccessCarriesTheName(t *testing.T) {
	s, _ := startTestServer(t)

	c := dialTestServer(t, s)
	c.waitFor(protocol.TypeAuthPrompt)
	c.send(protocol.Message{Type: protocol.TypeRegister, Username: "Alice", Password: "password"})

	if got := shownName(c.waitFor(protocol.TypeAuthSuccess)); got != "alice" {
		t.Errorf("expected auth_success to name alice, got %q", got)
	}
}

func TestSavedConfigHasNoNicknames(t *testing.T) {
	t.Chdir(t.TempDir())

	s := newTestServer()
	if _, err := s.RegisterUser("Alice", "password"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveConfig(); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile("config.json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "nickname") {
		t.Errorf("expected no nicknames in config.json, got:\n%s", data)
	}
}

func TestHistoryShowsTheName(t *testing.T) {
	s, owner, alice, _ := setupNameTest(t)

	s.broadcastMessage("one", alice)
	s.broadcastMessage("two", owner)
	drainOutbox(owner)

	s.executeCommand(owner, "/history")

	var history []protocol.HistoryEntry
	for _, msg := range collect(owner) {
		if msg.Type == protocol.TypeHistory {
			history = msg.History
		}
	}

	want := []string{"alice", "owner"}
	if len(history) != len(want) {
		t.Fatalf("expected %d history entries, got %d", len(want), len(history))
	}
	for i, entry := range history {
		if got := historyName(entry); got != want[i] {
			t.Errorf("entry %d (%q): expected %q, got %q", i, entry.Message, want[i], got)
		}
	}
}

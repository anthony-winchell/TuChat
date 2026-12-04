package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"tuchat/protocol"
)

// Bug 4: the last messages before a disconnect were lost. stop() closed the
// connection right away, so anything still in the outbox was dropped, and
// Shutdown closed every connection right after queueing its notice.
// Measured before the fix: "Server shutting down" and "Too many failed attempts"
// were lost 50 of 50 times, and /quit's "Goodbye!" 21 of 50 times.

// startTestServer runs a real server on a random local port. stop shuts it
// down; it is safe to call more than once and also runs when the test ends.
func startTestServer(t *testing.T) (s *Server, stop func()) {
	t.Helper()
	t.Chdir(t.TempDir())

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	s = newTestServer()
	s.listener = ln
	s.name = "Test"
	if err := s.AddRoom(NewRoom("general")); err != nil {
		t.Fatal(err)
	}
	s.InitializeCommands()
	go s.Start()

	var once sync.Once
	stop = func() {
		once.Do(func() {
			s.Shutdown()
			for _, chatLog := range s.chatLogs {
				chatLog.Close()
			}
		})
	}
	t.Cleanup(stop)

	return s, stop
}

// testConn is the client side of a real connection.
type testConn struct {
	t    *testing.T
	conn net.Conn
	in   *bufio.Scanner
	enc  *json.Encoder
}

func dialTestServer(t *testing.T, s *Server) *testConn {
	t.Helper()

	conn, err := net.Dial("tcp", s.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })

	in := bufio.NewScanner(conn)
	in.Buffer(make([]byte, 64*1024), maxMessageSize)

	return &testConn{t: t, conn: conn, in: in, enc: json.NewEncoder(conn)}
}

func (c *testConn) send(msg protocol.Message) {
	c.t.Helper()
	if err := c.enc.Encode(msg); err != nil {
		c.t.Fatal(err)
	}
}

// waitFor reads until a message of the given type arrives.
func (c *testConn) waitFor(msgType string) protocol.Message {
	c.t.Helper()
	for {
		c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if !c.in.Scan() {
			c.t.Fatalf("connection ended while waiting for %q", msgType)
		}
		var msg protocol.Message
		if err := json.Unmarshal(c.in.Bytes(), &msg); err != nil {
			c.t.Fatal(err)
		}
		if msg.Type == msgType {
			return msg
		}
	}
}

// readUntilClosed returns every message that arrives until the server closes
// the connection. It fails the test if the connection stays open.
func (c *testConn) readUntilClosed() []protocol.Message {
	c.t.Helper()

	var messages []protocol.Message
	for {
		c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if !c.in.Scan() {
			if err := c.in.Err(); err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					c.t.Fatal("the server never closed the connection")
				}
			}
			return messages
		}
		var msg protocol.Message
		if err := json.Unmarshal(c.in.Bytes(), &msg); err != nil {
			c.t.Fatal(err)
		}
		messages = append(messages, msg)
	}
}

func registerTestUser(t *testing.T, s *Server, username string) *testConn {
	t.Helper()

	c := dialTestServer(t, s)
	c.waitFor("auth_prompt")
	c.send(protocol.Message{Type: "register", Username: username, Password: "password"})
	c.waitFor("welcome")

	return c
}

func containsMessage(messages []protocol.Message, msgType, text string) bool {
	for _, msg := range messages {
		if msg.Type == msgType && msg.Message == text {
			return true
		}
	}
	return false
}

// Fails before the fix, every time. This freezes the race in its worst case:
// the messages are queued and the client is stopped before the writer even
// starts. Everything queued must still be written before the connection closes.
func TestStopFlushesQueuedMessages(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	received := make(chan int)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			received <- -1
			return
		}
		defer conn.Close()

		count := 0
		in := bufio.NewScanner(conn)
		for {
			conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			if !in.Scan() {
				break
			}
			count++
		}
		if ne, ok := in.Err().(net.Error); ok && ne.Timeout() {
			received <- -1 // the writer never closed the connection
			return
		}
		received <- count
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	client := newClient(conn)
	for i := range 10 {
		if err := client.Send(protocol.Message{Type: "system", Message: fmt.Sprintf("message %d", i)}); err != nil {
			t.Fatal(err)
		}
	}

	client.stop()

	var wg sync.WaitGroup
	client.startWriter(&wg)
	wg.Wait()

	switch got := <-received; got {
	case -1:
		t.Error("the connection was never closed after the messages were written")
	case 10:
	default:
		t.Errorf("expected all 10 queued messages to arrive, got %d", got)
	}
}

// Fails before the fix, every time.
func TestShutdownNoticeIsDelivered(t *testing.T) {
	s, stop := startTestServer(t)
	alice := registerTestUser(t, s, "alice")

	stop()

	if !containsMessage(alice.readUntilClosed(), "system", "Server shutting down") {
		t.Error(`expected "Server shutting down" before the connection closed`)
	}
}

// Fails before the fix almost every attempt (29 of 30), so it tries 10 times.
func TestTooManyFailedLoginsIsDelivered(t *testing.T) {
	s, _ := startTestServer(t)

	lost := 0
	for range 10 {
		c := dialTestServer(t, s)
		c.waitFor("auth_prompt")
		for range maxAuthAttempts {
			c.send(protocol.Message{Type: "login", Username: "nobody", Password: "wrong"})
		}

		if !containsMessage(c.readUntilClosed(), "error", "Too many failed attempts") {
			lost++
		}
	}

	if lost > 0 {
		t.Errorf(`"Too many failed attempts" was lost %d of 10 times`, lost)
	}
}

// Fails before the fix about 4 times in 10 per attempt, so it tries 20 times.
func TestQuitDeliversGoodbye(t *testing.T) {
	s, _ := startTestServer(t)

	lost := 0
	for i := range 20 {
		c := registerTestUser(t, s, fmt.Sprintf("quit%02d", i))
		c.send(protocol.Message{Type: "command", Message: "/quit"})

		if !containsMessage(c.readUntilClosed(), "system", "Goodbye!") {
			lost++
		}
	}

	if lost > 0 {
		t.Errorf(`"Goodbye!" was lost %d of 20 times`, lost)
	}
}

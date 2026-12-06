package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"tuchat/protocol"
)

const (
	outboxSize   = 64
	writeTimeout = 10 * time.Second
	flushTimeout = 2 * time.Second
)

func newClient(conn net.Conn) *Client {
	c := &Client{
		conn:       conn,
		input:      bufio.NewScanner(conn),
		encoder:    json.NewEncoder(conn),
		outbox:     make(chan protocol.Message, outboxSize),
		done:       make(chan struct{}),
		writerDone: make(chan struct{}),
	}

	c.input.Buffer(make([]byte, 64*1024), maxMessageSize)
	return c
}

func (c *Client) startWriter(wg *sync.WaitGroup) {
	wg.Go(func() {
		defer close(c.writerDone)
		defer c.conn.Close()

		for {
			select {
			case <-c.done:
				c.flush()
				return
			case msg := <-c.outbox:
				c.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
				if err := c.encoder.Encode(msg); err != nil {
					c.stop()
					return
				}
			}
		}
	})
}

// flush writes whatever is still in the outbox, giving up after flushTimeout
func (c *Client) flush() {
	c.conn.SetWriteDeadline(time.Now().Add(flushTimeout))

	for {
		select {
		case msg := <-c.outbox:
			if err := c.encoder.Encode(msg); err != nil {
				return
			}
		default:
			return
		}
	}
}

// stop tells the writer to flush the outbox and close the connection.
// It doesn't wait; use close for that
func (c *Client) stop() {
	c.stopOnce.Do(func() {
		close(c.done)
	})
}

// close stops the client and waits until the writer has flushed the outbox
// and closed the connection
func (c *Client) close() {
	c.stop()
	<-c.writerDone
}

func (c *Client) Send(msg protocol.Message) error {
	select {
	case <-c.done:
		return errors.New("connection closed")

	default:
	}
	select {
	case c.outbox <- msg:
		return nil

	default:
		go c.stop()
		return errors.New("outbox full; client evicted")
	}
}

func (c *Client) readMessage() (protocol.Message, error) {
	var msg protocol.Message

	if !c.input.Scan() {
		if err := c.input.Err(); err != nil {
			return msg, err
		}
		return msg, io.EOF
	}

	if err := json.Unmarshal(c.input.Bytes(), &msg); err != nil {
		return msg, err
	}

	return msg, nil
}

// markLeaving flags the client as disconnecting and returns its room.
// Both happen under c.mu, so Room.Add can't move the client in between.
func (c *Client) markLeaving() *Room {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.leaving = true
	return c.room
}

func (c *Client) Room() *Room {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.room
}

func (c *Client) User() *User {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.user
}

func (c *Client) SetUser(user *User) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.user = user
}

func (c *Client) SetRoom(room *Room) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.room = room
}

func (s *Server) addClient(client *Client) error {
	if strings.ContainsRune(client.User().Username(), ':') {
		return ErrUsernameFormat
	}

	if len(client.User().Username()) < 3 || len(client.User().Username()) > 13 {
		return ErrUsernameFormat
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.clients[client.User().Username()]; exists {
		return ErrAlreadyLoggedIn
	}

	s.clients[client.User().Username()] = client

	return nil
}

func (s *Server) removeClient(client *Client) {
	user := client.User()
	if user == nil {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.clients[user.Username()] == client {
		delete(s.clients, user.Username())
	}
}

func (s *Server) findClient(username string) *Client {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.clients[strings.ToLower(username)]
}

func (s *Server) findClientByNickname(nickname string) *Client {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, client := range s.clients {
		if strings.EqualFold(client.User().Nickname(), nickname) {
			return client
		}
	}

	return nil
}

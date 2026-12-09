package main

import "testing"

// Helpers shared by several test files.

// onlineClient registers a user and connects them the way registerClient does:
// the client's user is the one RegisterUser saved, with its database id.
func onlineClient(t *testing.T, s *Server, room *Room, username string) *Client {
	t.Helper()

	user, err := s.RegisterUser(username, "password")
	if err != nil {
		t.Fatal(err)
	}

	client := newTestClient(t, username)
	client.SetUser(user)

	if err := s.addClient(client); err != nil {
		t.Fatal(err)
	}
	room.Add(client)

	return client
}

// lastMessageType drains the client's outbox and returns the type of the last
// message, or "" if nothing was sent.
func lastMessageType(client *Client) string {
	last := ""
	for len(client.outbox) > 0 {
		last = (<-client.outbox).Type
	}
	return last
}

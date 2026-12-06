package main

import (
	"errors"
	"log"
	"net"
	"runtime/debug"
	"time"

	"tuchat/protocol"
)

const defaultWelcomeMessage = "Welcome to {server}, {nickname}!\n\nType /help for commands.\n\n" +
	"Server Address: {address}"

const (
	maxAuthAttempts = 3
	authTimeout     = 2 * time.Minute
	maxMessageSize  = 1 << 20
)

func (s *Server) Start() {
	log.Println("Server started")
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Println(err)
			continue
		}

		s.addConnection(conn)

		s.wg.Go(func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("recovered panic in connection handler: %v\n%s", r, debug.Stack())
				}
			}()
			s.handleConnection(conn)
		})
	}
}

func (s *Server) Shutdown() {
	if err := s.listener.Close(); err != nil {
		log.Println(err)
	}

	s.sendToAll(protocol.Message{
		Type:    protocol.TypeSystem,
		Message: "Server shutting down",
	}, nil)

	clients := s.clientsSnapshot()

	for _, client := range clients {
		client.stop()
	}

	for _, client := range clients {
		<-client.writerDone
	}

	s.closeClients()

	s.wg.Wait()
}

func (s *Server) addConnection(conn net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conns[conn] = struct{}{}
}

func (s *Server) registerClient(client *Client) error {
	client.conn.SetReadDeadline(time.Now().Add(authTimeout))

	if s.HasPassword() {
		if err := s.requireServerPassword(client); err != nil {
			return err
		}
	}

	if err := client.Send(protocol.Message{
		Type:    protocol.TypeAuthPrompt,
		Message: "Login or register",
	}); err != nil {
		return err
	}

	attempts := 0
	for {
		message, err := client.readMessage()
		if err != nil {
			return err
		}

		switch message.Type {
		case protocol.TypeRegister:
			user, err := s.RegisterUser(
				message.Username,
				message.Password,
			)
			if err != nil {
				attempts++
				if attempts >= maxAuthAttempts {
					client.Send(protocol.Message{
						Type:    protocol.TypeError,
						Message: "Too many failed attempts",
					})
					return errors.New("too many auth attempts")
				}
				client.Send(protocol.Message{
					Type:    protocol.TypeError,
					Message: err.Error(),
				})
				continue
			}

			client.SetUser(user)

		case protocol.TypeLogin:
			user, err := s.AuthenticateUser(message.Username, message.Password)
			if err != nil {
				attempts++
				if attempts >= maxAuthAttempts {
					client.Send(protocol.Message{
						Type:    protocol.TypeError,
						Message: "Too many failed attempts",
					})
					return errors.New("too many auth attempts")
				}
				client.Send(protocol.Message{
					Type:    protocol.TypeError,
					Message: err.Error(),
				})
				continue
			}

			client.SetUser(user)
		}

		if client.User() != nil {
			if err := s.addClient(client); err != nil {
				client.Send(protocol.Message{
					Type:    protocol.TypeError,
					Message: err.Error(),
				})
				client.SetUser(nil)
				continue
			}
			if err := client.Send(protocol.Message{
				Type:     protocol.TypeAuthSuccess,
				Nickname: client.User().Nickname(),
			}); err != nil {
				return err
			}
			break
		}
	}

	if err := client.Send(protocol.Message{
		Type:    protocol.TypeServerName,
		Message: s.Name(),
	}); err != nil {
		return err
	}

	if err := s.JoinRoom(client, "general", ""); err != nil {
		return err
	}

	return nil
}

func (s *Server) handleConnection(conn net.Conn) {
	defer func() {
		s.removeConnection(conn)
		conn.Close()
	}()

	client := newClient(conn)
	client.startWriter(&s.wg)
	defer client.close()
	defer s.removeClient(client)

	if err := s.registerClient(client); err != nil {
		log.Println(err)
		return
	}

	s.sendWelcome(client)

	log.Printf("%s Connected", client.User().Username())

	defer s.leaveOnDisconnect(client)

	s.handleMessages(client)

	log.Printf("%s Disconnected", client.User().Username())
}

// leaveOnDisconnect takes a disconnecting client out of its room.
func (s *Server) leaveOnDisconnect(client *Client) {
	room := client.markLeaving()

	if room != nil {
		room.Remove(client)
		room.broadcastUserList()

		room.Broadcast(protocol.Message{
			Type:      protocol.TypeLeave,
			Username:  client.User().Username(),
			Nickname:  client.User().Nickname(),
			Timestamp: time.Now(),
		}, nil)
	}
}

func (s *Server) removeConnection(conn net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.conns, conn)
}

func (s *Server) closeClients() {
	for _, conn := range s.connSnapshot() {
		conn.Close()
	}
}

func (s *Server) handleMessages(client *Client) {
	for {
		client.conn.SetReadDeadline(time.Now().Add(60 * time.Minute))

		msg, err := client.readMessage()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				log.Println(err)
			}
			return
		}

		switch msg.Type {
		case protocol.TypeChat:
			s.broadcastMessage(msg.Message, client)
		case protocol.TypeCommand:
			if s.executeCommand(client, msg.Message) {
				return
			}
		default:
			if err := client.Send(protocol.Message{
				Type:    protocol.TypeError,
				Message: "Unknown message type: " + msg.Type,
			}); err != nil {
				log.Println(err)
			}
		}
	}
}

func (s *Server) requireServerPassword(client *Client) error {
	if err := client.Send(protocol.Message{
		Type:    protocol.TypeServerPasswordPrompt,
		Message: "Server password required",
	}); err != nil {
		return err
	}

	attempts := 0
	for {
		msg, err := client.readMessage()
		if err != nil {
			return err
		}

		if msg.Type != protocol.TypeServerPassword {
			if err := client.Send(protocol.Message{
				Type:    protocol.TypeError,
				Message: "Expected server password",
			}); err != nil {
				return err
			}
			continue
		}

		if s.CheckPassword(msg.Password) {
			return nil
		}

		attempts++
		if attempts >= maxAuthAttempts {
			return errors.New("too many auth attempts")
		}

		if err := client.Send(protocol.Message{
			Type:    protocol.TypeError,
			Message: "Incorrect server password",
		}); err != nil {
			return err
		}
	}
}

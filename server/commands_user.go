package main

import (
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"tuchat/protocol"
)

func (s *Server) commandNick(client *Client, args []string) bool {
	if len(args) < 1 {
		sendError(client, "Usage: /nick <new nickname>")
		return false
	}
	oldNickname := client.User().Nickname()

	nickname := args[0]
	nickname = strings.TrimSpace(nickname)

	if err := ValidateNickname(nickname); err != nil {
		sendError(client, err.Error())
		return false
	}

	if err := s.nicknameTaken(nickname, client); err != nil {
		sendError(client, err.Error())
		return false
	}

	client.User().SetNickname(nickname)

	if err := s.SaveConfig(); err != nil {
		log.Println("Failed to save config: " + err.Error())
	}

	if err := client.Send(protocol.Message{
		Type:     protocol.TypeNickSuccess,
		Nickname: nickname,
	}); err != nil {
		log.Println("Failed to send nick success:", err)
	}

	if room := client.Room(); room != nil {
		room.Broadcast(protocol.Message{
			Type:     protocol.TypeSystem,
			Username: nickname,
			Message:  oldNickname + " changed their nickname to " + nickname,
		}, nil)
		room.broadcastUserList()
	}

	return false
}

func (s *Server) commandPM(client *Client, args []string) bool {
	if len(args) < 2 {
		sendError(client, "Usage: /pm <nickname> <message>")
		return false
	}

	now := time.Now()

	targetNickname := args[0]

	receiver := s.findClientByNickname(targetNickname)

	if receiver == nil {
		sendError(client, "User not found: "+targetNickname)
		return false
	}

	if receiver == client {
		sendError(client, "You cannot PM yourself")
		return false
	}

	message := strings.Join(args[1:], " ")

	msg := protocol.Message{
		Type:      protocol.TypePM,
		Username:  client.User().Username(),
		Nickname:  client.User().Nickname(),
		Target:    receiver.User().Nickname(),
		Message:   message,
		Timestamp: now,
	}

	if err := receiver.Send(msg); err != nil {
		log.Println("Failed to send PM:", err)
		return false
	}

	if err := client.Send(msg); err != nil {
		log.Println("Failed to send PM confirmation:", err)
	}

	return false
}

func (s *Server) commandUsers(client *Client) bool {
	room, ok := requireRoom(client)
	if !ok {
		return false
	}
	clients := room.Users()

	summaries := make([]protocol.UserSummary, 0, len(clients))
	for _, c := range clients {
		username := c.User().Username()
		summaries = append(summaries, protocol.UserSummary{
			Nickname: c.User().Nickname(),
			Admin:    room.IsAdmin(username),
			Owner:    room.IsOwner(username),
		})
	}

	if err := client.Send(protocol.Message{
		Type:  protocol.TypeUsers,
		Users: summaries,
	}); err != nil {
		log.Println(err)
	}

	return false
}

func (s *Server) commandHelp(client *Client) bool {
	message := "Commands:\n\n"

	names := make([]string, 0, len(s.commands))
	for name := range s.commands {
		names = append(names, name)
	}

	sort.Strings(names)

	for _, name := range names {
		command := s.commands[name]

		message += fmt.Sprintf(
			"%s - %s\n  Usage: %s\n\n",
			name,
			command.Description,
			command.Usage,
		)
	}

	sendSystem(client, message)

	return false
}

func (s *Server) commandHistory(client *Client, args []string) bool {
	count := 20

	if len(args) > 0 {
		parsed, err := strconv.Atoi(args[0])
		if err != nil || parsed <= 0 {
			sendError(client, "Usage: /history [positive number] (default: 20)")
			return false
		}
		if parsed > 300 {
			sendError(client, "History limit is 300 messages")
			return false
		}
		count = parsed
	}
	room, ok := requireRoom(client)
	if !ok {
		return false
	}

	chatLog, err := s.getChatLog(room.Name())
	if err != nil {
		sendError(client, "Unable to access chat history")
		log.Println(err)
		return false
	}

	entries, err := chatLog.Recent(count)
	if err != nil {
		sendError(client, "Unable to access chat history")
		log.Println(err)
		return false
	}

	history := make([]protocol.HistoryEntry, 0, len(entries))
	for _, entry := range entries {
		history = append(history, protocol.HistoryEntry{
			Nickname:  entry.Nickname,
			Message:   entry.Message,
			Timestamp: entry.Timestamp,
		})
	}

	if err := client.Send(protocol.Message{
		Type:      protocol.TypeHistory,
		RoomName:  room.Name(),
		History:   history,
		Timestamp: time.Now(),
	}); err != nil {
		log.Println(err)
	}

	return false
}

func (s *Server) commandQuit(client *Client) bool {
	sendSystem(client, "Goodbye!")
	return true
}

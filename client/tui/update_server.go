package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"tuchat/protocol"
)

// handleServerMessage is the only place that re-arms listenCmd after a
// server message. Handlers must not return listenCmd themselves: a missing
// one stops the client reading, and a duplicate means two concurrent reads
// on the same decoder.
func (m Model) handleServerMessage(msg serverMsg) (tea.Model, tea.Cmd) {
	next, cmd := m.dispatchServerMessage(msg)
	return next, tea.Batch(cmd, listenCmd(m.connection.dec))
}

func (m Model) dispatchServerMessage(msg serverMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {

	case protocol.TypeServerPasswordPrompt:
		return m.handleServerPasswordPrompt(msg)

	case protocol.TypeAuthPrompt:
		return m.handleAuthPrompt(msg)

	case protocol.TypeAuthSuccess:
		return m.handleAuthSuccess(msg)

	case protocol.TypeNickSuccess:
		return m.handleNickSuccess(msg)

	case protocol.TypeRoomJoined:
		return m.handleJoinedRoom()

	case protocol.TypeJoinPasswordRequired:
		return m.handleJoinPasswordRequired(msg)

	case protocol.TypeChat, protocol.TypePM, protocol.TypeSystem, protocol.TypeAnnouncement,
		protocol.TypeWelcome, protocol.TypeJoin, protocol.TypeLeave:
		m.handleChatMessage(msg)

	case protocol.TypeUsers:
		m.chat.users = msg.Users

	case protocol.TypeHistory:
		m.handleHistory(msg)

	case protocol.TypeRooms:
		m.handleRoomSelection(msg)

	case protocol.TypeRoomInfo:
		m.chat.roomName = msg.RoomName
		m.chat.roomTopic = msg.RoomTopic

	case protocol.TypeServerName:
		m.handleServerName(msg)

	case protocol.TypeError:
		return m.handleServerError(msg)
	}
	return m, nil
}

func (m Model) handleJoinPasswordRequired(msg serverMsg) (tea.Model, tea.Cmd) {
	return m, m.beginRoomPassword(msg.Message)
}

func (m Model) handleServerError(msg serverMsg) (tea.Model, tea.Cmd) {
	if m.screen == screenAuth {
		return m.handleAuthError(msg)
	}

	m.addChatEntry(chatEntry{
		kind: "error",
		text: msg.Message,
	})

	return m, nil
}

func (m *Model) handleRoomSelection(msg serverMsg) {
	selectedRoom := ""

	if m.chat.selectedRoom >= 0 &&
		m.chat.selectedRoom < len(m.chat.rooms) {
		selectedRoom = m.chat.rooms[m.chat.selectedRoom].Name
	}

	m.chat.rooms = msg.Rooms

	m.chat.selectedRoom = 0

	for i, room := range m.chat.rooms {
		if room.Name == selectedRoom {
			m.chat.selectedRoom = i
			break
		}
	}
}

func (m Model) handleJoinedRoom() (tea.Model, tea.Cmd) {
	m.chat.entries = nil
	m.chat.newMessages = 0

	return m, nil
}

func (m *Model) handleServerName(msg serverMsg) {
	m.serverName = msg.Message

	m.refreshViewport()
}

func (m *Model) handleHistory(msg serverMsg) {
	wasAtBottom := m.chat.viewport.AtBottom()

	for _, h := range msg.History {
		m.chat.entries = append(m.chat.entries, chatEntry{
			kind:      "chat",
			timestamp: h.Timestamp,
			nickname:  h.Nickname,
			text:      h.Message,
			self:      h.Nickname == m.chat.selfNickname,
		})
	}

	m.refreshViewport()

	if wasAtBottom {
		m.chat.viewport.GotoBottom()
	}
}

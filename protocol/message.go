// Package protocol defines the protocol that the server and client use to communicate
package protocol

import "time"

// Message types. The comments say who sends each one.
const (
	// Client to server
	TypeLogin          = "login"
	TypeRegister       = "register"
	TypeServerPassword = "server_password"
	TypeCommand        = "command"

	// Bi-directional
	TypeChat = "chat"

	// Server to client
	TypeServerPasswordPrompt = "server_password_prompt"
	TypeAuthPrompt           = "auth_prompt"
	TypeAuthSuccess          = "auth_success"
	TypeWelcome              = "welcome"
	TypeServerName           = "server_name"
	TypeSystem               = "system"
	TypeError                = "error"
	TypeAnnouncement         = "announcement"
	TypePM                   = "pm"
	TypeJoin                 = "join"
	TypeLeave                = "leave"
	TypeUsers                = "users"
	TypeRooms                = "rooms"
	TypeRoomInfo             = "room_info"
	TypeRoomJoined           = "room_joined"
	TypeJoinPasswordRequired = "join_password_required"
	TypeNickSuccess          = "nick_success"
	TypeHistory              = "history"
)

type Message struct {
	Type string `json:"type"`

	ServerName    string `json:"server_name,omitempty"`
	ServerAddress string `json:"server_address,omitempty"`

	Username string `json:"username,omitempty"`
	Nickname string `json:"nickname,omitempty"`
	Password string `json:"password,omitempty"`
	Target   string `json:"target,omitempty"`

	Message string `json:"message,omitempty"`

	Users []UserSummary `json:"users,omitempty"`

	Rooms         []RoomSummary `json:"rooms,omitempty"`
	RoomName      string        `json:"room_name,omitempty"`
	RoomOwner     string        `json:"room_owner,omitempty"`
	RoomAdmins    []string      `json:"room_admins,omitempty"`
	RoomTopic     string        `json:"room_topic,omitempty"`
	RoomUserCount int           `json:"room_user_count,omitempty"`

	History []HistoryEntry `json:"history,omitempty"`

	Timestamp time.Time `json:"timestamp"`
}

const AuthInvalidCredentials = "invalid username or password"

type RoomSummary struct {
	Name        string `json:"name"`
	Users       int    `json:"users"`
	HasPassword bool   `json:"has_password"`
}

type UserSummary struct {
	Nickname string `json:"nickname"`
	Admin    bool   `json:"admin"`
	Owner    bool   `json:"owner"`
}

type HistoryEntry struct {
	Nickname  string    `json:"nickname"`
	Message   string    `json:"message"`
	Timestamp time.Time `json:"timestamp"`
}

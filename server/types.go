package main

import (
	"bufio"
	"encoding/json"
	"net"
	"sync"
	"time"

	"tuchat/protocol"
)

type Client struct {
	conn net.Conn

	user *User

	encoder *json.Encoder
	input   *bufio.Scanner
	mu      sync.RWMutex

	outbox     chan protocol.Message
	done       chan struct{}
	writerDone chan struct{}
	stopOnce   sync.Once

	room    *Room
	leaving bool // set when the client disconnects; Room.Add refuses it from then on
}

type User struct {
	id           int64
	username     string
	passwordHash string
}

// RoomInfo is a room's saved row. Like User, its plain data read from the
// store when needed; Room is the live part (who's in it right now).
type RoomInfo struct {
	ID           int64
	Name         string
	Topic        string
	PasswordHash string // "" when the room has no password
	OwnerID      int64  // 0 for general
}

type Room struct {
	mu sync.RWMutex

	name     string
	password string

	owner  string
	admins map[string]struct{}

	topic   string
	clients map[string]*Client
}

type Server struct {
	mu       sync.RWMutex
	saveMu   sync.Mutex
	listener net.Listener
	store    *Store

	name      string
	advertise string

	welcomeMessage string

	owner string

	password string

	clients map[string]*Client
	conns   map[net.Conn]struct{}

	rooms map[string]*Room

	chatLogs map[string]*ChatLog

	commands map[string]Command

	startTime time.Time

	wg sync.WaitGroup
}

type Config struct {
	ServerName         string       `json:"server_name"`
	Owner              string       `json:"owner"`
	ServerPasswordHash string       `json:"server_password_hash"`
	WelcomeMessage     string       `json:"welcome_message"`
	Rooms              []RoomConfig `json:"rooms"`
}

type RoomConfig struct {
	Name         string   `json:"name"`
	Topic        string   `json:"topic"`
	PasswordHash string   `json:"password_hash"`
	Owner        string   `json:"owner"`
	Admins       []string `json:"admins"`
}

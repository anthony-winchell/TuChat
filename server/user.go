package main

import (
	"errors"
	"strings"
	"unicode"

	"tuchat/protocol"

	"golang.org/x/crypto/bcrypt"
)

func (u *User) Username() string {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.username
}

func (u *User) SetPassword(password string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	u.passwordHash = string(hash)
	return nil
}

func (u *User) PasswordHash() string {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.passwordHash
}

func (u *User) CheckPassword(password string) error {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return bcrypt.CompareHashAndPassword([]byte(u.passwordHash), []byte(password))
}

func (s *Server) AddUser(user *User) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.users[user.Username()]; exists {
		return ErrUsernameTaken
	}

	s.users[user.Username()] = user

	return nil
}

func (s *Server) FindUser(username string) (*User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	username = strings.ToLower(username)

	if _, exists := s.users[username]; !exists {
		return nil, ErrUserNotFound
	}
	return s.users[username], nil
}

func (s *Server) RegisterUser(username string, password string) (*User, error) {
	if err := ValidateUsername(username); err != nil {
		return nil, err
	}

	user, err := NewUser(username, password)
	if err != nil {
		return nil, err
	}

	if err := s.AddUser(user); err != nil {
		return nil, err
	}

	if err := s.store.AddUser(user.Username(), user.PasswordHash()); err != nil {
		s.removeUser(user.Username())
		return nil, err
	}

	return user, nil
}

func (s *Server) removeUser(username string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.users, username)
}

func (s *Server) loadUsers() error {
	users, err := s.store.Users()
	if err != nil {
		return err
	}

	for _, user := range users {
		if err := s.AddUser(user); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) AuthenticateUser(username string, password string) (*User, error) {
	user, err := s.FindUser(username)
	if err != nil {
		return nil, errors.New(protocol.AuthInvalidCredentials)
	}

	if err := user.CheckPassword(password); err != nil {
		return nil, errors.New(protocol.AuthInvalidCredentials)
	}

	return user, nil
}

func ValidateUsername(username string) error {
	if username == "" {
		return errors.New("username cannot be empty")
	}

	if len(username) < 3 || len(username) > 13 {
		return ErrUsernameFormat
	}

	if strings.Contains(username, ":") {
		return ErrUsernameFormat
	}

	if strings.ContainsFunc(username, unicode.IsSpace) {
		return ErrUsernameFormat
	}

	return nil
}

func NewUser(username string, password string) (*User, error) {
	u := &User{
		username: strings.ToLower(username),
	}

	if err := u.SetPassword(password); err != nil {
		return nil, err
	}

	return u, nil
}

func RestoreUser(username string, passwordHash string) *User {
	return &User{
		username:     strings.ToLower(username),
		passwordHash: passwordHash,
	}
}

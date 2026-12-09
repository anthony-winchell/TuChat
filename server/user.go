package main

import (
	"errors"
	"strings"
	"unicode"

	"tuchat/protocol"

	"golang.org/x/crypto/bcrypt"
)

func (u *User) ID() int64 {
	return u.id
}

func (u *User) Username() string {
	return u.username
}

func (u *User) PasswordHash() string {
	return u.passwordHash
}

func (u *User) CheckPassword(password string) error {
	return bcrypt.CompareHashAndPassword([]byte(u.passwordHash), []byte(password))
}

func (s *Server) FindUser(username string) (*User, error) {
	return s.store.UserByName(strings.ToLower(username))
}

func (s *Server) RegisterUser(username string, password string) (*User, error) {
	if err := ValidateUsername(username); err != nil {
		return nil, err
	}

	user, err := NewUser(username, password)
	if err != nil {
		return nil, err
	}

	id, err := s.store.CreateUser(user.username, user.passwordHash)
	if err != nil {
		return nil, err
	}

	user.id = id
	return user, nil
}

func (s *Server) AuthenticateUser(username string, password string) (*User, error) {
	user, err := s.FindUser(username)
	if errors.Is(err, ErrUserNotFound) {
		return nil, errors.New(protocol.AuthInvalidCredentials)
	}
	if err != nil {
		return nil, err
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
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	return &User{
		username:     strings.ToLower(username),
		passwordHash: string(hash),
	}, nil
}

func RestoreUser(id int64, username string, passwordHash string) *User {
	return &User{
		id:           id,
		username:     username,
		passwordHash: passwordHash,
	}
}

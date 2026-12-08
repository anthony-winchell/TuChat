package main

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

// Store owns the SQLite database that holds users, rooms, settings, and history
type Store struct {
	db *sql.DB
}

const schema = `
	CREATE TABLE IF NOT EXISTS users (
		username TEXT PRIMARY KEY,
		password_hash TEXT NOT NULL
	);
	`

// openStore opens the database at path, creating the file and tables if needed.
func openStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}

	// SQLite allows one writer at a time. With a single connection, writes from
	// different goroutines wait their turn instead of failing with "database is locked"
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}

	return &Store{db: db}, nil
}

// AddUser saves a new user.
func (st *Store) AddUser(username, passwordHash string) error {
	_, err := st.db.Exec(
		`INSERT INTO users (username, password_hash) VALUES(?, ?)`, username, passwordHash,
	)
	return err
}

// Users returns every saved user.
func (st *Store) Users() ([]*User, error) {
	rows, err := st.db.Query(`SELECT username, password_hash FROM users`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []*User
	for rows.Next() {
		var username, password_hash string
		if err := rows.Scan(&username, &password_hash); err != nil {
			return nil, err
		}
		users = append(users, RestoreUser(username, password_hash))
	}
	return users, rows.Err()
}

func (st *Store) Close() error {
	return st.db.Close()
}

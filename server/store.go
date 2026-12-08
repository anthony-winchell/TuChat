package main

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

// The .sql files in migrations/ are built into the server binary
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// Store owns the SQLite database that holds users, rooms, settings, and history
type Store struct {
	db *sql.DB
}

// openStore opens the database at path, creating the file and tables if needed.
func openStore(path string) (*Store, error) {
	// _pragma runs on every connection the pool opens. Foreign keys are off
	// in SQLite unless each connection switches them on.
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}

	// SQLite allows one writer at a time. With a single connection, writes from
	// different goroutines wait their turn instead of failing with "database is locked"
	db.SetMaxOpenConns(1)

	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}

	return &Store{db: db}, nil
}

// migrationProvider runs the migrations in migrations/ on db.
func migrationProvider(db *sql.DB) (*goose.Provider, error) {
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	return goose.NewProvider(goose.DialectSQLite3, db, files)
}

// migrate runs the migrations the database hasn't had yet.
func migrate(db *sql.DB) error {
	provider, err := migrationProvider(db)
	if err != nil {
		return err
	}

	ctx := context.Background()
	current, latest, err := provider.GetVersions(ctx)
	if err != nil {
		return err
	}
	if current > latest {
		return fmt.Errorf("database is at version %d, newer than this server (%d)", current, latest)
	}

	_, err = provider.Up(ctx)
	return err
}

// AddUser saves a new user.
func (st *Store) AddUser(username, passwordHash string) error {
	_, err := st.db.Exec(
		`INSERT INTO users (username, password_hash, created_at) VALUES(?, ?, unixepoch())`, username, passwordHash,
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

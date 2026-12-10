package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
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

// CreateUser saves a new user and returns its id. The username must already be
// lowercase. A name that's already taken returns ErrUsernameTaken.
func (st *Store) CreateUser(username, passwordHash string) (int64, error) {
	result, err := st.db.Exec(
		`INSERT INTO users (username, password_hash, created_at) VALUES (?, ?, unixepoch())`,
		username, passwordHash,
	)
	if err != nil {
		if isConstraint(err, sqlite3.SQLITE_CONSTRAINT_UNIQUE) {
			return 0, ErrUsernameTaken
		}
		return 0, err
	}

	return result.LastInsertId()
}

// UserByName returns the saved user, or ErrUserNotFound
func (st *Store) UserByName(username string) (*User, error) {
	var (
		id         int64
		name, hash string
	)

	err := st.db.QueryRow(
		`SELECT id, username, password_hash FROM users WHERE username = ?`,
		username,
	).Scan(&id, &name, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}

	return RestoreUser(id, name, hash), nil
}

// CreateRoom saves a new room and returns its id.
func (st *Store) CreateRoom(name string, ownerID int64, passwordHash string) (int64, error) {
	result, err := st.db.Exec(`INSERT INTO rooms (name, owner_id, password_hash, created_at) VALUES (?, ?, nullif(?, ''), unixepoch())`, name, ownerID, passwordHash)
	if err != nil {
		if isConstraint(err, sqlite3.SQLITE_CONSTRAINT_UNIQUE) {
			return 0, ErrRoomExists
		}
		return 0, err
	}
	return result.LastInsertId()
}

// roomColumns turns NULLs into Go zero values, so RoomInfo needs no sql.Null types
const roomColumns = `id, name, topic, COALESCE(password_hash, ''), COALESCE(owner_id, 0)`

func (st *Store) RoomByName(name string) (*RoomInfo, error) {
	return scanRoom(st.db.QueryRow(`SELECT `+roomColumns+` FROM rooms WHERE name = ?`, name))
}

func (st *Store) RoomByID(id int64) (*RoomInfo, error) {
	return scanRoom(st.db.QueryRow(`SELECT `+roomColumns+` FROM rooms WHERE id = ?`, id))
}

// Rooms returns all rooms
func (st *Store) Rooms() ([]RoomInfo, error) {
	rows, err := st.db.Query(`SELECT ` + roomColumns + ` FROM rooms ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rooms []RoomInfo
	for rows.Next() {
		room, err := scanRoom(rows)
		if err != nil {
			return nil, err
		}
		rooms = append(rooms, *room)
	}

	return rooms, rows.Err()
}

func (st *Store) RenameRoom(id int64, name string) error {
	result, err := st.db.Exec(`UPDATE rooms SET name = ? WHERE id = ?`, name, id)
	if isConstraint(err, sqlite3.SQLITE_CONSTRAINT_UNIQUE) {
		return ErrRoomExists
	}

	return roomChanged(result, err)
}

func (st *Store) DeleteRoom(id int64) error {
	return roomChanged(st.db.Exec(`DELETE FROM rooms WHERE id = ?`, id))
}

func (st *Store) SetRoomTopic(id int64, topic string) error {
	return roomChanged(st.db.Exec(`UPDATE rooms SET topic = ? WHERE id = ?`, topic, id))
}

func (st *Store) SetRoomPassword(id int64, passwordHash string) error {
	return roomChanged(st.db.Exec(`UPDATE rooms SET password_hash = nullif(?, '') WHERE id = ?`, passwordHash, id))
}

func (st *Store) AddRoomAdmin(roomID, userID int64) error {
	_, err := st.db.Exec(`INSERT INTO room_admins (room_id, user_id) VALUES (?, ?)`, roomID, userID)
	if isConstraint(err, sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY) {
		return ErrAlreadyAdmin
	}

	return err
}

func (st *Store) RemoveRoomAdmin(roomID, userID int64) error {
	result, err := st.db.Exec(`DELETE FROM room_admins WHERE room_id = ? AND user_id = ?`, roomID, userID)
	if err != nil {
		return err
	}

	n, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if n == 0 {
		return ErrNotAdmin
	}

	return nil
}

func (st *Store) RoomAdmins(roomID int64) ([]string, error) {
	rows, err := st.db.Query(
		`SELECT users.username 
						FROM room_admins JOIN users ON users.id = room_admins.user_id
						WHERE room_admins.room_id = ? 
						ORDER BY users.username`, roomID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (st *Store) IsRoomAdmin(roomID, userID int64) (bool, error) {
	var isAdmin bool
	err := st.db.QueryRow(
		`SELECT EXISTS (SELECT 1 FROM rooms WHERE id = ?1 AND owner_id = ?2)
						OR EXISTS (SELECT 1 FROM room_admins WHERE room_id = ?1 AND user_id = ?2)`, roomID, userID,
	).Scan(&isAdmin)
	return isAdmin, err
}

// scanner is anything with a Scan method: *sql.Row and *sql.Rows both qualify
type scanner interface {
	Scan(des ...any) error
}

func scanRoom(row scanner) (*RoomInfo, error) {
	var r RoomInfo
	err := row.Scan(&r.ID, &r.Name, &r.Topic, &r.PasswordHash, &r.OwnerID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRoomNotFound
	}
	if err != nil {
		return nil, err
	}

	return &r, nil
}

// roomChanged checks the result of an UPDATE or DELETE on one room:
// no row changed means the room isn't there
func roomChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}

	n, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if n == 0 {
		return ErrRoomNotFound
	}

	return nil
}

// isConstraint reports whether err is the SQLite constraint failure code.
func isConstraint(err error, code int) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == code
}

func (st *Store) Close() error {
	return st.db.Close()
}

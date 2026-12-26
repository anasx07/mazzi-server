package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const sqliteSchema = `
CREATE TABLE IF NOT EXISTS tracks (
	id             TEXT PRIMARY KEY,
	isrc           TEXT NOT NULL DEFAULT '',
	canonical_key  TEXT NOT NULL DEFAULT '',
	title          TEXT NOT NULL,
	artist         TEXT NOT NULL,
	album          TEXT NOT NULL DEFAULT '',
	duration_ms    INTEGER NOT NULL DEFAULT 0,
	cover_url      TEXT NOT NULL DEFAULT '',
	file_name      TEXT NOT NULL,
	ext            TEXT NOT NULL,
	size_bytes     INTEGER NOT NULL DEFAULT 0,
	uploaded_at    INTEGER NOT NULL DEFAULT 0,
	last_played_at INTEGER NOT NULL DEFAULT 0,
	play_count     INTEGER NOT NULL DEFAULT 0,
	stream_url     TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_tracks_isrc ON tracks(isrc);
CREATE INDEX IF NOT EXISTS idx_tracks_canonical_key ON tracks(canonical_key);
CREATE INDEX IF NOT EXISTS idx_tracks_last_played ON tracks(last_played_at);

CREATE TABLE IF NOT EXISTS track_aliases (
	alias_id TEXT PRIMARY KEY,
	track_id TEXT NOT NULL,
	FOREIGN KEY(track_id) REFERENCES tracks(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_track_aliases_track_id ON track_aliases(track_id);

CREATE TABLE IF NOT EXISTS admin_auth (
	id            INTEGER PRIMARY KEY CHECK (id = 1),
	username      TEXT NOT NULL,
	password_salt TEXT NOT NULL,
	password_hash TEXT NOT NULL,
	api_key       TEXT NOT NULL,
	updated_at    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS clients (
	id           TEXT PRIMARY KEY,
	name         TEXT NOT NULL,
	token        TEXT NOT NULL UNIQUE,
	enabled      INTEGER NOT NULL DEFAULT 1,
	bytes_used   INTEGER NOT NULL DEFAULT 0,
	last_used_at INTEGER NOT NULL DEFAULT 0,
	created_at   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS library_kv (
	key        TEXT PRIMARY KEY,
	value_json TEXT NOT NULL,
	updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS settings_kv (
	key        TEXT PRIMARY KEY,
	value      TEXT NOT NULL,
	updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS taste_events (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	client_id   TEXT NOT NULL DEFAULT 'admin',
	track_id    TEXT NOT NULL,
	title       TEXT NOT NULL,
	artist      TEXT NOT NULL,
	artist_id   TEXT NOT NULL DEFAULT '',
	album       TEXT NOT NULL DEFAULT '',
	cover_url   TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	event_type  TEXT NOT NULL,
	created_at  INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_taste_events_client_time ON taste_events(client_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_taste_events_track ON taste_events(client_id, track_id);
`

func OpenDatabase(dataDir string) (*sql.DB, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	dbPath := filepath.Join(dataDir, "mazzi.db")
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", filepath.ToSlash(dbPath))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite db: %w", err)
	}
	// Single connection guarantees zero SQLITE_BUSY contention inside Go.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if _, err := db.Exec(sqliteSchema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init sqlite schema: %w", err)
	}

	// Safe incremental migrations for existing mazzi.db files.
	_, _ = db.Exec(`ALTER TABLE tracks ADD COLUMN audio_quality TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE tracks ADD COLUMN bitrate_kbps INTEGER NOT NULL DEFAULT 0`)

	return db, nil
}

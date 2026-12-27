package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	_ "modernc.org/sqlite"
)

const dbWriteTimeout = 15 * time.Second

// MazziDB implements the PocketBase/SQLite dual-pool pattern:
//   - write: single serialized connection (MaxOpenConns=1, _txlock=immediate) -> zero SQLITE_BUSY contention
//   - read:  concurrent read-only pool (PRAGMA query_only=1) -> readers never block or deadlock each other
type MazziDB struct {
	read  *sql.DB
	write *sql.DB
}

func (d *MazziDB) Query(query string, args ...any) (*sql.Rows, error) {
	return d.read.Query(query, args...)
}

func (d *MazziDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return d.read.QueryContext(ctx, query, args...)
}

func (d *MazziDB) QueryRow(query string, args ...any) *sql.Row {
	return d.read.QueryRow(query, args...)
}

func (d *MazziDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return d.read.QueryRowContext(ctx, query, args...)
}

func (d *MazziDB) Exec(query string, args ...any) (sql.Result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dbWriteTimeout)
	defer cancel()
	return d.write.ExecContext(ctx, query, args...)
}

func (d *MazziDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return d.write.ExecContext(ctx, query, args...)
}

func (d *MazziDB) Begin() (*sql.Tx, error) {
	return d.write.Begin()
}

func (d *MazziDB) Close() error {
	rErr := d.read.Close()
	wErr := d.write.Close()
	if wErr != nil {
		return wErr
	}
	return rErr
}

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

CREATE TABLE IF NOT EXISTS client_devices (
	client_id     TEXT NOT NULL,
	device_id     TEXT NOT NULL,
	device_name   TEXT NOT NULL DEFAULT '',
	device_os     TEXT NOT NULL DEFAULT '',
	app_version   TEXT NOT NULL DEFAULT '',
	first_seen_at INTEGER NOT NULL DEFAULT 0,
	last_seen_at  INTEGER NOT NULL DEFAULT 0,
	last_ip       TEXT NOT NULL DEFAULT '',
	bytes_used    INTEGER NOT NULL DEFAULT 0,
	blocked       INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (client_id, device_id),
	FOREIGN KEY(client_id) REFERENCES clients(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_client_devices_client ON client_devices(client_id, last_seen_at DESC);

CREATE TABLE IF NOT EXISTS client_daily_stats (
	client_id  TEXT NOT NULL,
	day_ymd    TEXT NOT NULL,
	bytes_down INTEGER NOT NULL DEFAULT 0,
	bytes_up   INTEGER NOT NULL DEFAULT 0,
	plays      INTEGER NOT NULL DEFAULT 0,
	uploads    INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (client_id, day_ymd),
	FOREIGN KEY(client_id) REFERENCES clients(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_client_daily_stats_day ON client_daily_stats(day_ymd DESC);

CREATE TABLE IF NOT EXISTS client_profiles (
	client_id    TEXT PRIMARY KEY,
	display_name TEXT NOT NULL DEFAULT '',
	bio          TEXT NOT NULL DEFAULT '',
	avatar_ext   TEXT NOT NULL DEFAULT '',
	share_status INTEGER NOT NULL DEFAULT 1,
	updated_at   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS client_follows (
	follower_id  TEXT NOT NULL,
	following_id TEXT NOT NULL,
	created_at   INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (follower_id, following_id)
);

CREATE INDEX IF NOT EXISTS idx_client_follows_following ON client_follows(following_id);

CREATE TABLE IF NOT EXISTS collab_playlists (
	id          TEXT PRIMARY KEY,
	name        TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	owner_id    TEXT NOT NULL,
	is_public   INTEGER NOT NULL DEFAULT 0,
	created_at  INTEGER NOT NULL DEFAULT 0,
	updated_at  INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS collab_members (
	playlist_id TEXT NOT NULL,
	client_id   TEXT NOT NULL,
	added_at    INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (playlist_id, client_id),
	FOREIGN KEY(playlist_id) REFERENCES collab_playlists(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS collab_tracks (
	row_id      INTEGER PRIMARY KEY AUTOINCREMENT,
	playlist_id TEXT NOT NULL,
	track_id    TEXT NOT NULL,
	track_json  TEXT NOT NULL,
	added_by    TEXT NOT NULL,
	added_at    INTEGER NOT NULL DEFAULT 0,
	FOREIGN KEY(playlist_id) REFERENCES collab_playlists(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_collab_tracks_pl ON collab_tracks(playlist_id, added_at ASC);

CREATE TABLE IF NOT EXISTS notifications (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	recipient_id TEXT NOT NULL,
	actor_id     TEXT NOT NULL,
	notif_type   TEXT NOT NULL,
	ref_id       TEXT NOT NULL DEFAULT '',
	message      TEXT NOT NULL,
	is_read      INTEGER NOT NULL DEFAULT 0,
	created_at   INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_notifications_recipient ON notifications(recipient_id, is_read, created_at DESC);

CREATE TABLE IF NOT EXISTS client_artist_follows (
	client_id   TEXT NOT NULL,
	artist_id   TEXT NOT NULL,
	artist_name TEXT NOT NULL,
	picture_url TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (client_id, artist_id)
);

CREATE INDEX IF NOT EXISTS idx_artist_follows_artist ON client_artist_follows(artist_id);

CREATE TABLE IF NOT EXISTS artist_release_state (
	artist_id          TEXT PRIMARY KEY,
	last_release_id    TEXT NOT NULL DEFAULT '',
	last_release_title TEXT NOT NULL DEFAULT '',
	last_release_date  TEXT NOT NULL DEFAULT '',
	checked_at         INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS playlist_likes (
	client_id   TEXT NOT NULL,
	owner_id    TEXT NOT NULL,
	playlist_id TEXT NOT NULL,
	created_at  INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (client_id, owner_id, playlist_id)
);

CREATE INDEX IF NOT EXISTS idx_playlist_likes_target ON playlist_likes(owner_id, playlist_id);
`

func OpenDatabase(dataDir string) (*MazziDB, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	dbPath := filepath.ToSlash(filepath.Join(dataDir, "mazzi.db"))

	writeDSN := fmt.Sprintf(
		"file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_pragma=wal_autocheckpoint(1000)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)&_txlock=immediate",
		dbPath,
	)
	writeDB, err := sql.Open("sqlite", writeDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite write db: %w", err)
	}
	// Single serialized write connection guarantees zero SQLITE_BUSY write contention.
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)

	if _, err := writeDB.Exec(sqliteSchema); err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("init sqlite schema: %w", err)
	}

	// Safe incremental migrations for existing mazzi.db files.
	migrations := []string{
		`ALTER TABLE tracks ADD COLUMN audio_quality TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tracks ADD COLUMN bitrate_kbps INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE tracks ADD COLUMN uploaded_by TEXT NOT NULL DEFAULT 'admin'`,
		`ALTER TABLE clients ADD COLUMN role TEXT NOT NULL DEFAULT 'friend'`,
		`ALTER TABLE clients ADD COLUMN note TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE clients ADD COLUMN max_devices INTEGER NOT NULL DEFAULT 3`,
		`ALTER TABLE clients ADD COLUMN monthly_limit_bytes INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE clients ADD COLUMN expires_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE clients ADD COLUMN allow_upload INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE clients ADD COLUMN bytes_uploaded INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE clients ADD COLUMN tracks_uploaded INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE client_profiles ADD COLUMN followers_vis TEXT NOT NULL DEFAULT 'public'`,
		`ALTER TABLE client_profiles ADD COLUMN following_vis TEXT NOT NULL DEFAULT 'public'`,
		`ALTER TABLE client_profiles ADD COLUMN artists_vis TEXT NOT NULL DEFAULT 'public'`,
	}
	for _, stmt := range migrations {
		_, _ = writeDB.Exec(stmt)
	}

	readDSN := fmt.Sprintf(
		"file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=query_only(1)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)",
		dbPath,
	)
	readDB, err := sql.Open("sqlite", readDSN)
	if err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("open sqlite read db: %w", err)
	}
	readConns := runtime.NumCPU() * 4
	if readConns < 4 {
		readConns = 4
	}
	if readConns > 16 {
		readConns = 16
	}
	readDB.SetMaxOpenConns(readConns)
	readDB.SetMaxIdleConns(4)
	readDB.SetConnMaxIdleTime(5 * time.Minute)

	return &MazziDB{read: readDB, write: writeDB}, nil
}

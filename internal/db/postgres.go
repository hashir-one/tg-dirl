package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// RecentFileRecord represents a persisted recent direct-link item in PostgreSQL.
type RecentFileRecord struct {
	MsgID       int
	Token       string
	FileName    string
	Size        int64
	MimeType    string
	Engine      string
	RequestedBy int64
	Downloads   int64
	BytesServed int64
	CreatedAt   time.Time
}

// UserTarget pairs a Telegram user ID with its MTProto access_hash for bot broadcast delivery.
type UserTarget struct {
	UserID     int64
	AccessHash int64
}

// FileStatsSummary summarizes daily and all-time file/transfer metrics for /filestats and Admin Panel.
type FileStatsSummary struct {
	TodayFiles     int64 `json:"today_files"`
	TodayBytes     int64 `json:"today_bytes"`
	TodayStreamed  int64 `json:"today_streamed"`
	YesterdayFiles int64 `json:"yesterday_files"`
	YesterdayBytes int64 `json:"yesterday_bytes"`
	WeekFiles      int64 `json:"week_files"`
	WeekBytes      int64 `json:"week_bytes"`
	TotalFiles     int64 `json:"total_files"`
	TotalBytes     int64 `json:"total_bytes"`
	TotalStreamed  int64 `json:"total_streamed"`
}

// Store provides lightweight PostgreSQL persistence shared between VPS and remote Koyeb workers.
type Store struct {
	pool *pgxpool.Pool
	log  *zap.Logger
}

// Open connects to PostgreSQL using dsn, verifies connectivity, and runs idempotent schema migrations.
func Open(ctx context.Context, dsn string, log *zap.Logger) (*Store, error) {
	if log == nil {
		log = zap.NewNop()
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	// Keep pool compact so 512 MB Koyeb workers and 1 GB VPS remain memory-efficient.
	cfg.MaxConns = 4
	cfg.MinConns = 1
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.HealthCheckPeriod = time.Minute
	if cfg.ConnConfig.ConnectTimeout == 0 {
		cfg.ConnConfig.ConnectTimeout = 4 * time.Second
	}

	cCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	pool, err := pgxpool.NewWithConfig(cCtx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect postgresql: %w", err)
	}
	if err := pool.Ping(cCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgresql: %w", err)
	}

	s := &Store{pool: pool, log: log.Named("postgres")}
	if err := s.migrate(cCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate postgresql schema: %w", err)
	}
	return s, nil
}

// Close closes the underlying connection pool cleanly.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Ping verifies live database reachability.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("postgres store closed")
	}
	pCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return s.pool.Ping(pCtx)
}

func (s *Store) migrate(ctx context.Context) error {
	const ddl = `
CREATE TABLE IF NOT EXISTS tg_node_settings (
	node_key TEXT PRIMARY KEY,
	payload BYTEA NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS tg_users (
	user_id BIGINT PRIMARY KEY,
	access_hash BIGINT NOT NULL DEFAULT 0,
	username TEXT NOT NULL DEFAULT '',
	first_name TEXT NOT NULL DEFAULT '',
	banned BOOLEAN NOT NULL DEFAULT FALSE,
	blocked BOOLEAN NOT NULL DEFAULT FALSE,
	first_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE tg_users ADD COLUMN IF NOT EXISTS access_hash BIGINT NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS tg_recent_files (
	msg_id INT PRIMARY KEY,
	token TEXT NOT NULL,
	file_name TEXT NOT NULL,
	size BIGINT NOT NULL,
	mime_type TEXT NOT NULL,
	engine TEXT NOT NULL,
	requested_by BIGINT NOT NULL,
	downloads BIGINT NOT NULL DEFAULT 0,
	bytes_served BIGINT NOT NULL DEFAULT 0,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tg_recent_files_created_at ON tg_recent_files (created_at DESC);

CREATE TABLE IF NOT EXISTS tg_daily_stats (
	stat_date DATE PRIMARY KEY,
	files_created BIGINT NOT NULL DEFAULT 0,
	bytes_created BIGINT NOT NULL DEFAULT 0,
	bytes_streamed BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS tg_catalog_titles (
	id BIGSERIAL PRIMARY KEY,
	canonical_key TEXT UNIQUE NOT NULL,
	media_type TEXT NOT NULL DEFAULT 'movie',
	title TEXT NOT NULL,
	normalized_name TEXT NOT NULL DEFAULT '',
	original_title TEXT NOT NULL DEFAULT '',
	year INT NOT NULL DEFAULT 0,
	overview TEXT NOT NULL DEFAULT '',
	rating DOUBLE PRECISION NOT NULL DEFAULT 0,
	genres TEXT NOT NULL DEFAULT '',
	tmdb_id BIGINT NOT NULL DEFAULT 0,
	poster_url TEXT NOT NULL DEFAULT '',
	backdrop_url TEXT NOT NULL DEFAULT '',
	thumb_msg_id INT NOT NULL DEFAULT 0,
	runtime_sec INT NOT NULL DEFAULT 0,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tg_catalog_titles_updated ON tg_catalog_titles (updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_tg_catalog_titles_tmdb ON tg_catalog_titles (tmdb_id) WHERE tmdb_id > 0;
CREATE INDEX IF NOT EXISTS idx_tg_catalog_titles_type ON tg_catalog_titles (media_type, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_tg_catalog_titles_norm ON tg_catalog_titles (media_type, normalized_name, year);

CREATE TABLE IF NOT EXISTS tg_catalog_files (
	msg_id INT PRIMARY KEY,
	tg_doc_id BIGINT UNIQUE NOT NULL,
	title_id BIGINT NOT NULL REFERENCES tg_catalog_titles(id) ON DELETE CASCADE,
	file_name TEXT NOT NULL,
	size BIGINT NOT NULL,
	mime_type TEXT NOT NULL DEFAULT '',
	duration_sec INT NOT NULL DEFAULT 0,
	width INT NOT NULL DEFAULT 0,
	height INT NOT NULL DEFAULT 0,
	resolution TEXT NOT NULL DEFAULT 'other',
	quality_label TEXT NOT NULL DEFAULT '',
	quality_score INT NOT NULL DEFAULT 0,
	is_sample BOOLEAN NOT NULL DEFAULT FALSE,
	is_hidden BOOLEAN NOT NULL DEFAULT FALSE,
	season INT NOT NULL DEFAULT 0,
	episode INT NOT NULL DEFAULT 0,
	grouped_id BIGINT NOT NULL DEFAULT 0,
	has_tg_thumb BOOLEAN NOT NULL DEFAULT FALSE,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tg_catalog_files_title ON tg_catalog_files (title_id, season, episode, quality_score DESC);
CREATE INDEX IF NOT EXISTS idx_tg_catalog_files_edition ON tg_catalog_files (title_id, season, episode, resolution) WHERE NOT is_hidden AND NOT is_sample;

CREATE TABLE IF NOT EXISTS tg_watch_progress (
	user_key TEXT NOT NULL,
	title_id BIGINT NOT NULL REFERENCES tg_catalog_titles(id) ON DELETE CASCADE,
	msg_id INT NOT NULL,
	position_ms BIGINT NOT NULL DEFAULT 0,
	duration_ms BIGINT NOT NULL DEFAULT 0,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (user_key, title_id)
);

CREATE INDEX IF NOT EXISTS idx_tg_watch_progress_updated ON tg_watch_progress (user_key, updated_at DESC);

CREATE TABLE IF NOT EXISTS tg_app_users (
	id BIGSERIAL PRIMARY KEY,
	username TEXT UNIQUE NOT NULL,
	display_name TEXT NOT NULL DEFAULT '',
	password_hash TEXT NOT NULL,
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	last_login_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS tg_user_profiles (
	id BIGSERIAL PRIMARY KEY,
	owner_user_key TEXT NOT NULL,
	name TEXT NOT NULL,
	avatar_id TEXT NOT NULL DEFAULT 'gold_crown',
	pin_hash TEXT NOT NULL DEFAULT '',
	is_kids BOOLEAN NOT NULL DEFAULT FALSE,
	is_default BOOLEAN NOT NULL DEFAULT FALSE,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tg_user_profiles_owner ON tg_user_profiles (owner_user_key, id ASC);

CREATE TABLE IF NOT EXISTS tg_user_watchlist (
	user_key TEXT NOT NULL,
	title_id BIGINT NOT NULL REFERENCES tg_catalog_titles(id) ON DELETE CASCADE,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (user_key, title_id)
);

CREATE INDEX IF NOT EXISTS idx_tg_user_watchlist_user ON tg_user_watchlist (user_key, created_at DESC);

CREATE TABLE IF NOT EXISTS tg_catalog_episodes (
	title_id BIGINT NOT NULL REFERENCES tg_catalog_titles(id) ON DELETE CASCADE,
	season INT NOT NULL,
	episode INT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	overview TEXT NOT NULL DEFAULT '',
	air_date TEXT NOT NULL DEFAULT '',
	still_url TEXT NOT NULL DEFAULT '',
	runtime_sec INT NOT NULL DEFAULT 0,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (title_id, season, episode)
);

CREATE TABLE IF NOT EXISTS tg_episode_progress (
	user_key TEXT NOT NULL,
	title_id BIGINT NOT NULL REFERENCES tg_catalog_titles(id) ON DELETE CASCADE,
	season INT NOT NULL,
	episode INT NOT NULL,
	msg_id INT NOT NULL,
	position_ms BIGINT NOT NULL DEFAULT 0,
	duration_ms BIGINT NOT NULL DEFAULT 0,
	completed BOOLEAN NOT NULL DEFAULT FALSE,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (user_key, title_id, season, episode)
);

CREATE INDEX IF NOT EXISTS idx_tg_episode_progress_lookup ON tg_episode_progress (user_key, title_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS tg_catalog_subtitles (
	channel_id BIGINT NOT NULL DEFAULT 0,
	msg_id INT NOT NULL,
	tg_doc_id BIGINT UNIQUE NOT NULL,
	title_id BIGINT REFERENCES tg_catalog_titles(id) ON DELETE CASCADE,
	normalized_name TEXT NOT NULL DEFAULT '',
	language TEXT NOT NULL DEFAULT 'en',
	file_name TEXT NOT NULL,
	season INT NOT NULL DEFAULT 0,
	episode INT NOT NULL DEFAULT 0,
	grouped_id BIGINT NOT NULL DEFAULT 0,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (channel_id, msg_id)
);

CREATE INDEX IF NOT EXISTS idx_tg_catalog_subtitles_title ON tg_catalog_subtitles (title_id, season, episode);

CREATE TABLE IF NOT EXISTS tg_catalog_sources (
	source_id BIGSERIAL PRIMARY KEY,
	channel_ref TEXT NOT NULL,
	channel_id BIGINT UNIQUE NOT NULL,
	title TEXT NOT NULL DEFAULT '',
	enabled BOOLEAN NOT NULL DEFAULT TRUE,
	max_msg_id INT NOT NULL DEFAULT 0,
	scan_cursor INT NOT NULL DEFAULT 0,
	indexed_files BIGINT NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'idle',
	last_error TEXT NOT NULL DEFAULT '',
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE tg_catalog_files ADD COLUMN IF NOT EXISTS channel_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE tg_catalog_subtitles ADD COLUMN IF NOT EXISTS channel_id BIGINT NOT NULL DEFAULT 0;

DO $$
DECLARE
	pk_cols INT;
BEGIN
	SELECT array_length(conkey, 1) INTO pk_cols
	FROM pg_constraint
	WHERE conrelid = 'tg_catalog_files'::regclass AND contype = 'p';
	IF pk_cols = 1 THEN
		ALTER TABLE tg_catalog_files DROP CONSTRAINT tg_catalog_files_pkey;
		ALTER TABLE tg_catalog_files ADD PRIMARY KEY (channel_id, msg_id);
	END IF;

	SELECT array_length(conkey, 1) INTO pk_cols
	FROM pg_constraint
	WHERE conrelid = 'tg_catalog_subtitles'::regclass AND contype = 'p';
	IF pk_cols = 1 THEN
		ALTER TABLE tg_catalog_subtitles DROP CONSTRAINT tg_catalog_subtitles_pkey;
		ALTER TABLE tg_catalog_subtitles ADD PRIMARY KEY (channel_id, msg_id);
	END IF;
END $$;

ALTER TABLE tg_catalog_titles ADD COLUMN IF NOT EXISTS thumb_channel_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE tg_catalog_titles ADD COLUMN IF NOT EXISTS active_file_count INT NOT NULL DEFAULT 0;
ALTER TABLE tg_catalog_titles ADD COLUMN IF NOT EXISTS active_ep_count INT NOT NULL DEFAULT 0;
ALTER TABLE tg_catalog_titles ADD COLUMN IF NOT EXISTS best_channel_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE tg_catalog_titles ADD COLUMN IF NOT EXISTS best_msg_id INT NOT NULL DEFAULT 0;
ALTER TABLE tg_catalog_titles ADD COLUMN IF NOT EXISTS best_file_name TEXT NOT NULL DEFAULT '';
ALTER TABLE tg_catalog_titles ADD COLUMN IF NOT EXISTS best_quality_label TEXT NOT NULL DEFAULT '';
ALTER TABLE tg_catalog_titles ADD COLUMN IF NOT EXISTS best_size BIGINT NOT NULL DEFAULT 0;
ALTER TABLE tg_catalog_titles ADD COLUMN IF NOT EXISTS needs_tmdb_sync BOOLEAN NOT NULL DEFAULT TRUE;

UPDATE tg_catalog_titles SET needs_tmdb_sync = FALSE WHERE tmdb_id > 0 AND needs_tmdb_sync;

UPDATE tg_catalog_files SET is_sample = TRUE WHERE size > 0 AND size < 2097152 AND NOT is_sample;

UPDATE tg_catalog_titles t
SET active_file_count = sub.fc,
    active_ep_count = sub.ec,
    best_channel_id = sub.bch,
    best_msg_id = sub.bmsg,
    best_file_name = sub.bname,
    best_quality_label = sub.bq,
    best_size = sub.bsz
FROM (
	SELECT f.title_id,
	       COUNT(*)::int AS fc,
	       COUNT(DISTINCT CASE WHEN f.season > 0 THEN (f.season::bigint << 20) | f.episode::bigint END)::int AS ec,
	       (ARRAY_AGG(f.channel_id ORDER BY f.quality_score DESC, f.size DESC, f.msg_id ASC))[1] AS bch,
	       (ARRAY_AGG(f.msg_id ORDER BY f.quality_score DESC, f.size DESC, f.msg_id ASC))[1] AS bmsg,
	       (ARRAY_AGG(f.file_name ORDER BY f.quality_score DESC, f.size DESC, f.msg_id ASC))[1] AS bname,
	       (ARRAY_AGG(f.quality_label ORDER BY f.quality_score DESC, f.size DESC, f.msg_id ASC))[1] AS bq,
	       (ARRAY_AGG(f.size ORDER BY f.quality_score DESC, f.size DESC, f.msg_id ASC))[1] AS bsz
	FROM tg_catalog_files f
	WHERE NOT f.is_hidden AND NOT f.is_sample
	GROUP BY f.title_id
) sub
WHERE t.id = sub.title_id AND (t.active_file_count <> sub.fc OR t.best_msg_id = 0 OR (t.best_size > 0 AND t.best_size < 2097152));

UPDATE tg_catalog_titles t
SET active_file_count = 0, active_ep_count = 0, best_msg_id = 0, best_size = 0
WHERE t.active_file_count > 0
  AND NOT EXISTS (SELECT 1 FROM tg_catalog_files f WHERE f.title_id = t.id AND NOT f.is_hidden AND NOT f.is_sample);

CREATE INDEX IF NOT EXISTS idx_tg_catalog_titles_active_updated ON tg_catalog_titles (updated_at DESC, id DESC) WHERE active_file_count > 0;
CREATE INDEX IF NOT EXISTS idx_tg_catalog_titles_active_type ON tg_catalog_titles (media_type, updated_at DESC) WHERE active_file_count > 0;
CREATE INDEX IF NOT EXISTS idx_tg_catalog_titles_tmdb_queue ON tg_catalog_titles (updated_at DESC, id DESC) WHERE needs_tmdb_sync AND active_file_count > 0;

DO $$
BEGIN
	CREATE EXTENSION IF NOT EXISTS pg_trgm;
	CREATE INDEX IF NOT EXISTS idx_tg_catalog_titles_trgm_title ON tg_catalog_titles USING GIN (title gin_trgm_ops);
	CREATE INDEX IF NOT EXISTS idx_tg_catalog_titles_trgm_norm ON tg_catalog_titles USING GIN (normalized_name gin_trgm_ops);
	CREATE INDEX IF NOT EXISTS idx_tg_catalog_titles_trgm_genres ON tg_catalog_titles USING GIN (genres gin_trgm_ops);
EXCEPTION WHEN OTHERS THEN
	NULL;
END $$;`
	_, err := s.pool.Exec(ctx, ddl)
	return err
}

// LoadSettingsPayload fetches persisted JSON settings bytes for nodeKey, returning (nil, nil) if absent.
func (s *Store) LoadSettingsPayload(ctx context.Context, nodeKey string) ([]byte, error) {
	if s == nil || s.pool == nil || nodeKey == "" {
		return nil, nil
	}
	var payload []byte
	err := s.pool.QueryRow(ctx, `SELECT payload FROM tg_node_settings WHERE node_key = $1`, nodeKey).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return payload, err
}

// SaveSettingsPayload upserts persisted JSON settings bytes for nodeKey.
func (s *Store) SaveSettingsPayload(ctx context.Context, nodeKey string, payload []byte) error {
	if s == nil || s.pool == nil || nodeKey == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO tg_node_settings (node_key, payload, updated_at)
VALUES ($1, $2, NOW())
ON CONFLICT (node_key) DO UPDATE
SET payload = EXCLUDED.payload, updated_at = NOW()`, nodeKey, payload)
	return err
}

// UpsertUser records or refreshes a Telegram user interacting with the bot.
func (s *Store) UpsertUser(ctx context.Context, userID, accessHash int64, username, firstName string) error {
	if s == nil || s.pool == nil || userID <= 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO tg_users (user_id, access_hash, username, first_name, blocked, first_seen_at, last_seen_at)
VALUES ($1, $2, $3, $4, FALSE, NOW(), NOW())
ON CONFLICT (user_id) DO UPDATE
SET access_hash = CASE WHEN EXCLUDED.access_hash <> 0 THEN EXCLUDED.access_hash ELSE tg_users.access_hash END,
    username = EXCLUDED.username,
    first_name = EXCLUDED.first_name,
    blocked = FALSE,
    last_seen_at = NOW()`, userID, accessHash, username, firstName)
	return err
}

// SetUserBanned updates the persisted ban flag for userID.
func (s *Store) SetUserBanned(ctx context.Context, userID int64, banned bool) error {
	if s == nil || s.pool == nil || userID <= 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO tg_users (user_id, banned, first_seen_at, last_seen_at)
VALUES ($1, $2, NOW(), NOW())
ON CONFLICT (user_id) DO UPDATE
SET banned = EXCLUDED.banned, last_seen_at = NOW()`, userID, banned)
	return err
}

// LoadBannedUserIDs returns all currently banned Telegram user IDs.
func (s *Store) LoadBannedUserIDs(ctx context.Context) ([]int64, error) {
	if s == nil || s.pool == nil {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT user_id FROM tg_users WHERE banned = TRUE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// MarkUserBlocked marks a user as having blocked/deactivated the bot during broadcast cleanup.
func (s *Store) MarkUserBlocked(ctx context.Context, userID int64, blocked bool) error {
	if s == nil || s.pool == nil || userID <= 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE tg_users SET blocked = $2 WHERE user_id = $1`, userID, blocked)
	return err
}

// ListBroadcastTargets returns non-banned, non-blocked users ordered by most recent interaction.
func (s *Store) ListBroadcastTargets(ctx context.Context) ([]UserTarget, error) {
	if s == nil || s.pool == nil {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT user_id, access_hash FROM tg_users WHERE banned = FALSE AND blocked = FALSE ORDER BY last_seen_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var targets []UserTarget
	for rows.Next() {
		var t UserTarget
		if err := rows.Scan(&t.UserID, &t.AccessHash); err == nil && t.UserID > 0 {
			targets = append(targets, t)
		}
	}
	return targets, rows.Err()
}

// UserStats returns counts of active, blocked, and banned bot users.
func (s *Store) UserStats(ctx context.Context) (active, blocked, banned int64, err error) {
	if s == nil || s.pool == nil {
		return 0, 0, 0, nil
	}
	err = s.pool.QueryRow(ctx, `
SELECT
	COALESCE(SUM(CASE WHEN NOT banned AND NOT blocked THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN blocked THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN banned THEN 1 ELSE 0 END), 0)
FROM tg_users`).Scan(&active, &blocked, &banned)
	return active, blocked, banned, err
}

// RecordRecentFile persists a generated link record and increments daily creation counters once per new msg_id.
func (s *Store) RecordRecentFile(ctx context.Context, rec RecentFileRecord) error {
	if s == nil || s.pool == nil || rec.MsgID <= 0 {
		return nil
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var inserted bool
	err = tx.QueryRow(ctx, `
INSERT INTO tg_recent_files (msg_id, token, file_name, size, mime_type, engine, requested_by, downloads, bytes_served, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (msg_id) DO UPDATE
SET token = EXCLUDED.token,
    file_name = EXCLUDED.file_name,
    size = EXCLUDED.size,
    mime_type = EXCLUDED.mime_type,
    engine = EXCLUDED.engine,
    requested_by = EXCLUDED.requested_by
RETURNING (xmax = 0)`,
		rec.MsgID, rec.Token, rec.FileName, rec.Size, rec.MimeType, rec.Engine, rec.RequestedBy, rec.Downloads, rec.BytesServed, rec.CreatedAt,
	).Scan(&inserted)
	if err != nil {
		return err
	}

	if inserted {
		today := time.Now().UTC().Format("2006-01-02")
		if _, err := tx.Exec(ctx, `
INSERT INTO tg_daily_stats (stat_date, files_created, bytes_created, bytes_streamed)
VALUES ($1::date, 1, $2, 0)
ON CONFLICT (stat_date) DO UPDATE
SET files_created = tg_daily_stats.files_created + 1,
    bytes_created = tg_daily_stats.bytes_created + EXCLUDED.bytes_created`, today, rec.Size); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// ListRecentFiles returns the newest limit records from tg_recent_files.
func (s *Store) ListRecentFiles(ctx context.Context, limit int) ([]RecentFileRecord, error) {
	if s == nil || s.pool == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 150
	}
	rows, err := s.pool.Query(ctx, `
SELECT msg_id, token, file_name, size, mime_type, engine, requested_by, downloads, bytes_served, created_at
FROM tg_recent_files
ORDER BY created_at DESC
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RecentFileRecord, 0, limit)
	for rows.Next() {
		var r RecentFileRecord
		if err := rows.Scan(&r.MsgID, &r.Token, &r.FileName, &r.Size, &r.MimeType, &r.Engine, &r.RequestedBy, &r.Downloads, &r.BytesServed, &r.CreatedAt); err != nil {
			return out, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteRecentFile deletes msgID from tg_recent_files.
func (s *Store) DeleteRecentFile(ctx context.Context, msgID int) (bool, error) {
	if s == nil || s.pool == nil || msgID <= 0 {
		return false, nil
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM tg_recent_files WHERE msg_id = $1`, msgID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// FlushUsageDeltas persists batched per-message download counts and daily streamed byte counters asynchronously.
func (s *Store) FlushUsageDeltas(ctx context.Context, dlByMsg map[int]int64, bytesByMsg map[int]int64, dailyStreamed map[string]int64) error {
	if s == nil || s.pool == nil {
		return nil
	}
	if len(dlByMsg) == 0 && len(bytesByMsg) == 0 && len(dailyStreamed) == 0 {
		return nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Merge per-message download and byte deltas so each msg_id executes at most one UPDATE.
	seenMsgs := make(map[int]struct{}, len(dlByMsg)+len(bytesByMsg))
	for id := range dlByMsg {
		seenMsgs[id] = struct{}{}
	}
	for id := range bytesByMsg {
		seenMsgs[id] = struct{}{}
	}
	for msgID := range seenMsgs {
		dl := dlByMsg[msgID]
		b := bytesByMsg[msgID]
		if dl <= 0 && b <= 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `
UPDATE tg_recent_files
SET downloads = downloads + $2,
    bytes_served = bytes_served + $3
WHERE msg_id = $1`, msgID, dl, b); err != nil {
			return err
		}
	}

	for day, streamed := range dailyStreamed {
		if streamed <= 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO tg_daily_stats (stat_date, files_created, bytes_created, bytes_streamed)
VALUES ($1::date, 0, 0, $2)
ON CONFLICT (stat_date) DO UPDATE
SET bytes_streamed = tg_daily_stats.bytes_streamed + EXCLUDED.bytes_streamed`, day, streamed); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// GetStatsSummary aggregates UTC transfer and file-count metrics across today, yesterday, 7 days, and all time.
func (s *Store) GetStatsSummary(ctx context.Context) (FileStatsSummary, error) {
	var out FileStatsSummary
	if s == nil || s.pool == nil {
		return out, nil
	}
	nowUTC := time.Now().UTC()
	today := nowUTC.Format("2006-01-02")
	yesterday := nowUTC.AddDate(0, 0, -1).Format("2006-01-02")
	weekAgo := nowUTC.AddDate(0, 0, -7).Format("2006-01-02")

	err := s.pool.QueryRow(ctx, `
SELECT
	COALESCE(SUM(CASE WHEN stat_date = $1::date THEN files_created ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN stat_date = $1::date THEN bytes_created ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN stat_date = $1::date THEN bytes_streamed ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN stat_date = $2::date THEN files_created ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN stat_date = $2::date THEN bytes_created ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN stat_date >= $3::date THEN files_created ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN stat_date >= $3::date THEN bytes_created ELSE 0 END), 0),
	COALESCE(SUM(files_created), 0),
	COALESCE(SUM(bytes_created), 0),
	COALESCE(SUM(bytes_streamed), 0)
FROM tg_daily_stats`, today, yesterday, weekAgo).Scan(
		&out.TodayFiles, &out.TodayBytes, &out.TodayStreamed,
		&out.YesterdayFiles, &out.YesterdayBytes,
		&out.WeekFiles, &out.WeekBytes,
		&out.TotalFiles, &out.TotalBytes, &out.TotalStreamed,
	)
	return out, err
}

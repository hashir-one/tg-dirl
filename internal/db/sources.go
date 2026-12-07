package db

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// CatalogSource represents an additional private Telegram archive channel indexed alongside LOG_CHANNEL.
type CatalogSource struct {
	SourceID     int64     `json:"source_id"`
	ChannelRef   string    `json:"channel_ref"`
	ChannelID    int64     `json:"channel_id"`
	Title        string    `json:"title"`
	Enabled      bool      `json:"enabled"`
	MaxMsgID     int       `json:"max_msg_id"`
	ScanCursor   int       `json:"scan_cursor"`
	IndexedFiles int64     `json:"indexed_files"`
	Status       string    `json:"status"`
	LastError    string    `json:"last_error,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// UpsertCatalogSource registers or updates an archive channel source.
func (s *Store) UpsertCatalogSource(ctx context.Context, channelRef string, channelID int64, title string) (CatalogSource, error) {
	var out CatalogSource
	if s == nil || s.pool == nil || channelID <= 0 {
		return out, errors.New("invalid channel or database unavailable")
	}
	err := s.pool.QueryRow(ctx, `
INSERT INTO tg_catalog_sources (channel_ref, channel_id, title, enabled, status, updated_at)
VALUES ($1, $2, $3, TRUE, 'idle', NOW())
ON CONFLICT (channel_id) DO UPDATE
SET channel_ref = EXCLUDED.channel_ref,
    title = CASE WHEN EXCLUDED.title <> '' THEN EXCLUDED.title ELSE tg_catalog_sources.title END,
    enabled = TRUE,
    updated_at = NOW()
RETURNING source_id, channel_ref, channel_id, title, enabled, max_msg_id, scan_cursor, indexed_files, status, last_error, updated_at`,
		strings.TrimSpace(channelRef), channelID, strings.TrimSpace(title),
	).Scan(
		&out.SourceID, &out.ChannelRef, &out.ChannelID, &out.Title, &out.Enabled,
		&out.MaxMsgID, &out.ScanCursor, &out.IndexedFiles, &out.Status, &out.LastError, &out.UpdatedAt,
	)
	return out, err
}

// ListCatalogSources lists registered extra Telegram archive channels.
func (s *Store) ListCatalogSources(ctx context.Context) ([]CatalogSource, error) {
	if s == nil || s.pool == nil {
		return []CatalogSource{}, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT source_id, channel_ref, channel_id, title, enabled, max_msg_id, scan_cursor, indexed_files, status, last_error, updated_at
FROM tg_catalog_sources
ORDER BY source_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CatalogSource, 0, 8)
	for rows.Next() {
		var cs CatalogSource
		if sErr := rows.Scan(
			&cs.SourceID, &cs.ChannelRef, &cs.ChannelID, &cs.Title, &cs.Enabled,
			&cs.MaxMsgID, &cs.ScanCursor, &cs.IndexedFiles, &cs.Status, &cs.LastError, &cs.UpdatedAt,
		); sErr == nil {
			out = append(out, cs)
		}
	}
	return out, rows.Err()
}

// GetCatalogSource fetches a single source channel by source_id.
func (s *Store) GetCatalogSource(ctx context.Context, sourceID int64) (*CatalogSource, error) {
	if s == nil || s.pool == nil || sourceID <= 0 {
		return nil, nil
	}
	var cs CatalogSource
	err := s.pool.QueryRow(ctx, `
SELECT source_id, channel_ref, channel_id, title, enabled, max_msg_id, scan_cursor, indexed_files, status, last_error, updated_at
FROM tg_catalog_sources
WHERE source_id = $1`, sourceID).Scan(
		&cs.SourceID, &cs.ChannelRef, &cs.ChannelID, &cs.Title, &cs.Enabled,
		&cs.MaxMsgID, &cs.ScanCursor, &cs.IndexedFiles, &cs.Status, &cs.LastError, &cs.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &cs, nil
}

// UpdateCatalogSourceProgress persists incremental scan progress for a 550k+ channel backfill.
func (s *Store) UpdateCatalogSourceProgress(ctx context.Context, sourceID int64, maxMsgID, scanCursor int, indexedDelta int64, status, lastError string) error {
	if s == nil || s.pool == nil || sourceID <= 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
UPDATE tg_catalog_sources
SET max_msg_id = CASE WHEN $2 > 0 THEN GREATEST(max_msg_id, $2) ELSE max_msg_id END,
    scan_cursor = $3,
    indexed_files = indexed_files + $4,
    status = $5,
    last_error = $6,
    updated_at = NOW()
WHERE source_id = $1`, sourceID, maxMsgID, scanCursor, indexedDelta, status, lastError)
	return err
}

// DeleteCatalogSource removes a catalog source and its indexed file rows cleanly.
func (s *Store) DeleteCatalogSource(ctx context.Context, sourceID int64) error {
	if s == nil || s.pool == nil || sourceID <= 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var chID int64
	err = tx.QueryRow(ctx, `DELETE FROM tg_catalog_sources WHERE source_id = $1 RETURNING channel_id`, sourceID).Scan(&chID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if chID > 0 {
		affectedRows, _ := tx.Query(ctx, `SELECT DISTINCT title_id FROM tg_catalog_files WHERE channel_id = $1`, chID)
		var affectedIDs []int64
		if affectedRows != nil {
			for affectedRows.Next() {
				var tid int64
				if affectedRows.Scan(&tid) == nil && tid > 0 {
					affectedIDs = append(affectedIDs, tid)
				}
			}
			affectedRows.Close()
		}
		_, _ = tx.Exec(ctx, `DELETE FROM tg_catalog_files WHERE channel_id = $1`, chID)
		_, _ = tx.Exec(ctx, `DELETE FROM tg_catalog_subtitles WHERE channel_id = $1`, chID)
		for _, tid := range affectedIDs {
			_ = refreshTitleRollupTx(ctx, tx, tid)
		}
		_, _ = tx.Exec(ctx, `DELETE FROM tg_catalog_titles t WHERE NOT EXISTS (SELECT 1 FROM tg_catalog_files f WHERE f.title_id = t.id)`)
	}
	return tx.Commit(ctx)
}

// ListTitlesNeedingTMDB returns up to limit unique titles awaiting Stage-2 TMDB enrichment.
func (s *Store) ListTitlesNeedingTMDB(ctx context.Context, limit int) ([]CatalogTitle, error) {
	if s == nil || s.pool == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, canonical_key, media_type, title, normalized_name, year
FROM tg_catalog_titles
WHERE needs_tmdb_sync AND active_file_count > 0
ORDER BY updated_at DESC, id DESC
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CatalogTitle, 0, limit)
	for rows.Next() {
		var t CatalogTitle
		if sErr := rows.Scan(&t.ID, &t.CanonicalKey, &t.MediaType, &t.Title, &t.NormalizedName, &t.Year); sErr == nil {
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

// ApplyTitleTMDBEnrichment applies fetched TMDB metadata to titleID, merging files cleanly if
// another title row already owns the resolved TMDB ID.
func (s *Store) ApplyTitleTMDBEnrichment(ctx context.Context, titleID int64, meta *CatalogTitle) (int64, error) {
	if s == nil || s.pool == nil || titleID <= 0 {
		return titleID, nil
	}
	if meta == nil || meta.TMDBID <= 0 {
		_, err := s.pool.Exec(ctx, `UPDATE tg_catalog_titles SET needs_tmdb_sync = FALSE WHERE id = $1`, titleID)
		return titleID, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return titleID, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock canonical_key space to avoid race when merging duplicate regex titles into one TMDB title.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, meta.CanonicalKey); err != nil {
		return titleID, err
	}

	var existingID int64
	err = tx.QueryRow(ctx, `
SELECT id FROM tg_catalog_titles
WHERE id <> $1 AND (canonical_key = $2 OR (tmdb_id = $3 AND media_type = $4))
ORDER BY id ASC
LIMIT 1`, titleID, meta.CanonicalKey, meta.TMDBID, meta.MediaType).Scan(&existingID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return titleID, err
	}

	targetID := titleID
	if existingID > 0 {
		targetID = existingID
		// Re-point files and subtitles from temporary regex titleID to canonical TMDB titleID, hiding duplicate resolutions cleanly.
		if _, err := tx.Exec(ctx, `UPDATE tg_catalog_files SET title_id = $1 WHERE title_id = $2`, targetID, titleID); err != nil {
			return targetID, err
		}
		if _, err := tx.Exec(ctx, `UPDATE tg_catalog_subtitles SET title_id = $1 WHERE title_id = $2`, targetID, titleID); err != nil {
			return targetID, err
		}
		// Migrate user watchlist & watch progress cleanly without violating unique constraints.
		if _, err := tx.Exec(ctx, `DELETE FROM tg_user_watchlist w WHERE w.title_id = $2 AND EXISTS (SELECT 1 FROM tg_user_watchlist e WHERE e.user_key = w.user_key AND e.title_id = $1)`, targetID, titleID); err != nil {
			return targetID, err
		}
		if _, err := tx.Exec(ctx, `UPDATE tg_user_watchlist SET title_id = $1 WHERE title_id = $2`, targetID, titleID); err != nil {
			return targetID, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM tg_watch_progress w WHERE w.title_id = $2 AND EXISTS (SELECT 1 FROM tg_watch_progress e WHERE e.user_key = w.user_key AND e.title_id = $1)`, targetID, titleID); err != nil {
			return targetID, err
		}
		if _, err := tx.Exec(ctx, `UPDATE tg_watch_progress SET title_id = $1 WHERE title_id = $2`, targetID, titleID); err != nil {
			return targetID, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM tg_episode_progress w WHERE w.title_id = $2 AND EXISTS (SELECT 1 FROM tg_episode_progress e WHERE e.user_key = w.user_key AND e.title_id = $1 AND e.season = w.season AND e.episode = w.episode)`, targetID, titleID); err != nil {
			return targetID, err
		}
		if _, err := tx.Exec(ctx, `UPDATE tg_episode_progress SET title_id = $1 WHERE title_id = $2`, targetID, titleID); err != nil {
			return targetID, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM tg_catalog_episodes w WHERE w.title_id = $2 AND EXISTS (SELECT 1 FROM tg_catalog_episodes e WHERE e.title_id = $1 AND e.season = w.season AND e.episode = w.episode)`, targetID, titleID); err != nil {
			return targetID, err
		}
		if _, err := tx.Exec(ctx, `UPDATE tg_catalog_episodes SET title_id = $1 WHERE title_id = $2`, targetID, titleID); err != nil {
			return targetID, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM tg_catalog_titles WHERE id = $1`, titleID); err != nil {
			return targetID, err
		}
	}

	_, err = tx.Exec(ctx, `
UPDATE tg_catalog_titles
SET canonical_key = CASE WHEN NOT EXISTS (SELECT 1 FROM tg_catalog_titles WHERE canonical_key = $2 AND id <> $1) THEN $2 ELSE canonical_key END,
    title = CASE WHEN $3 <> '' THEN $3 ELSE title END,
    normalized_name = CASE WHEN $4 <> '' THEN $4 ELSE normalized_name END,
    original_title = CASE WHEN $5 <> '' THEN $5 ELSE original_title END,
    year = CASE WHEN $6 > 0 THEN $6 ELSE year END,
    overview = CASE WHEN $7 <> '' THEN $7 ELSE overview END,
    rating = CASE WHEN $8 > 0 THEN $8 ELSE rating END,
    genres = CASE WHEN $9 <> '' THEN $9 ELSE genres END,
    tmdb_id = $10,
    poster_url = CASE WHEN $11 <> '' THEN $11 ELSE poster_url END,
    backdrop_url = CASE WHEN $12 <> '' THEN $12 ELSE backdrop_url END,
    needs_tmdb_sync = FALSE,
    updated_at = NOW()
WHERE id = $1`,
		targetID, meta.CanonicalKey, meta.Title, meta.NormalizedName, meta.OriginalTitle, meta.Year,
		meta.Overview, meta.Rating, meta.Genres, meta.TMDBID, meta.PosterURL, meta.BackdropURL,
	)
	if err != nil {
		return targetID, err
	}
	if err := refreshTitleRollupTx(ctx, tx, targetID); err != nil {
		return targetID, err
	}
	return targetID, tx.Commit(ctx)
}

// CountPendingTMDBSync returns how many active titles still await background TMDB enrichment.
func (s *Store) CountPendingTMDBSync(ctx context.Context) (int64, error) {
	if s == nil || s.pool == nil {
		return 0, nil
	}
	var cnt int64
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM tg_catalog_titles WHERE needs_tmdb_sync AND active_file_count > 0`).Scan(&cnt)
	return cnt, err
}

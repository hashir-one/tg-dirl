package db

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// CatalogTitle represents a unique logical movie or TV series displayed as a single card.
type CatalogTitle struct {
	ID               int64     `json:"id"`
	CanonicalKey     string    `json:"canonical_key"`
	MediaType        string    `json:"media_type"`
	Title            string    `json:"title"`
	NormalizedName   string    `json:"normalized_name,omitempty"`
	OriginalTitle    string    `json:"original_title,omitempty"`
	Year             int       `json:"year"`
	Overview         string    `json:"overview"`
	Rating           float64   `json:"rating"`
	Genres           string    `json:"genres"`
	TMDBID           int64     `json:"tmdb_id"`
	PosterURL        string    `json:"poster_url,omitempty"`
	BackdropURL      string    `json:"backdrop_url,omitempty"`
	ThumbChannelID   int64     `json:"thumb_channel_id,omitempty"`
	ThumbMsgID       int       `json:"thumb_msg_id"`
	RuntimeSec       int       `json:"runtime_sec"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	FileCount        int       `json:"file_count,omitempty"`
	EpisodeCount     int       `json:"episode_count,omitempty"`
	BestChannelID    int64     `json:"best_channel_id,omitempty"`
	BestMsgID        int       `json:"best_msg_id,omitempty"`
	BestFileName     string    `json:"best_file_name,omitempty"`
	BestQualityLabel string    `json:"best_quality_label,omitempty"`
	BestSize         int64     `json:"best_size,omitempty"`
	NeedsTMDBSync    bool      `json:"needs_tmdb_sync,omitempty"`
	ResumeMsgID      int       `json:"resume_msg_id,omitempty"`
	ResumePositionMs int64     `json:"resume_position_ms,omitempty"`
	ResumeDurationMs int64     `json:"resume_duration_ms,omitempty"`
	InMyList         bool      `json:"in_my_list,omitempty"`
}

// CatalogEpisode represents cached TMDB / parsed metadata for one TV series episode.
type CatalogEpisode struct {
	TitleID    int64  `json:"title_id"`
	Season     int    `json:"season"`
	Episode    int    `json:"episode"`
	Name       string `json:"name"`
	Overview   string `json:"overview"`
	AirDate    string `json:"air_date"`
	StillURL   string `json:"still_url"`
	RuntimeSec int    `json:"runtime_sec"`
}

// EpisodeProgress tracks watched/resume state for a specific season & episode.
type EpisodeProgress struct {
	Season     int   `json:"season"`
	Episode    int   `json:"episode"`
	MsgID      int   `json:"msg_id"`
	PositionMs int64 `json:"position_ms"`
	DurationMs int64 `json:"duration_ms"`
	Completed  bool  `json:"completed"`
}

// CatalogSubtitle represents a sidecar .srt/.vtt/.ass subtitle archived in LOG_CHANNEL.
type CatalogSubtitle struct {
	ChannelID      int64  `json:"channel_id,omitempty"`
	MsgID          int    `json:"msg_id"`
	TGDocID        int64  `json:"tg_doc_id"`
	TitleID        int64  `json:"title_id"`
	NormalizedName string `json:"normalized_name,omitempty"`
	Language       string `json:"language"`
	FileName       string `json:"file_name"`
	Season         int    `json:"season"`
	Episode        int    `json:"episode"`
	GroupedID      int64  `json:"grouped_id"`
}

// CatalogFile represents a Telegram-archived video file attached to a CatalogTitle.
type CatalogFile struct {
	ChannelID    int64     `json:"channel_id,omitempty"`
	MsgID        int       `json:"msg_id"`
	TGDocID      int64     `json:"tg_doc_id"`
	TitleID      int64     `json:"title_id"`
	FileName     string    `json:"file_name"`
	Size         int64     `json:"size"`
	MimeType     string    `json:"mime_type"`
	DurationSec  int       `json:"duration_sec"`
	Width        int       `json:"width"`
	Height       int       `json:"height"`
	Resolution   string    `json:"resolution"`
	QualityLabel string    `json:"quality_label"`
	QualityScore int       `json:"quality_score"`
	IsSample     bool      `json:"is_sample"`
	IsHidden     bool      `json:"is_hidden"`
	Season       int       `json:"season"`
	Episode      int       `json:"episode"`
	GroupedID    int64     `json:"grouped_id"`
	HasTGThumb   bool      `json:"has_tg_thumb"`
	CreatedAt    time.Time `json:"created_at"`
}

// WatchProgress records user playback position for Continue Watching sync.
type WatchProgress struct {
	UserKey    string    `json:"user_key"`
	TitleID    int64     `json:"title_id"`
	MsgID      int       `json:"msg_id"`
	PositionMs int64     `json:"position_ms"`
	DurationMs int64     `json:"duration_ms"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// CatalogHomeData groups categorized Netflix-style shelves returned to the Android app.
type CatalogHomeData struct {
	Featured         *CatalogTitle  `json:"featured,omitempty"`
	ContinueWatching []CatalogTitle `json:"continue_watching"`
	MyList           []CatalogTitle `json:"my_list"`
	RecentlyAdded    []CatalogTitle `json:"recently_added"`
	Movies           []CatalogTitle `json:"movies"`
	Series           []CatalogTitle `json:"series"`
	Genres           []string       `json:"genres"`
}

// CatalogTitleDetail holds full title info, active playable editions/episodes, and watch progress.
type CatalogTitleDetail struct {
	Title           CatalogTitle      `json:"title"`
	Files           []CatalogFile     `json:"files"`
	Episodes        []CatalogEpisode  `json:"episodes,omitempty"`
	EpisodeProgress []EpisodeProgress `json:"episode_progress,omitempty"`
	Subtitles       []CatalogSubtitle `json:"subtitles,omitempty"`
	Progress        *WatchProgress    `json:"progress,omitempty"`
}

// UpsertCatalogResult describes the deduplication outcome when indexing a Telegram message.
type UpsertCatalogResult struct {
	TitleID          int64
	CanonicalMsgID   int
	Inserted         bool
	ReplacedExisting bool
	HiddenNew        bool
	HiddenMsgIDs     []int
}

// ThumbLookup captures artwork sources available for msgID.
type ThumbLookup struct {
	ChannelID      int64
	MsgID          int
	TitleID        int64
	PosterURL      string
	ThumbChannelID int64
	ThumbMsgID     int
	GroupedID      int64
	HasTGThumb     bool
}

// FindCatalogDuplicateForUpload checks before forwarding whether either an exact tg_doc_id
// or an equal/better quality edition in the same (movie/episode, resolution) already exists in LOG_CHANNEL.
func (s *Store) FindCatalogDuplicateForUpload(
	ctx context.Context,
	tgDocID int64,
	keys []string,
	mediaType, normalizedName string,
	year, season, episode int,
	resolution string,
	incomingScore int,
	incomingSample bool,
	policy string,
) (*CatalogFile, error) {
	if s == nil || s.pool == nil {
		return nil, nil
	}

	// Tier 1: Exact Telegram Document.ID match (even if renamed).
	if tgDocID > 0 {
		var f CatalogFile
		err := s.pool.QueryRow(ctx, `
SELECT channel_id, msg_id, tg_doc_id, title_id, file_name, size, mime_type, duration_sec, width, height,
       resolution, quality_label, quality_score, is_sample, is_hidden, season, episode, grouped_id, has_tg_thumb, created_at
FROM tg_catalog_files
WHERE tg_doc_id = $1
LIMIT 1`, tgDocID).Scan(
			&f.ChannelID, &f.MsgID, &f.TGDocID, &f.TitleID, &f.FileName, &f.Size, &f.MimeType,
			&f.DurationSec, &f.Width, &f.Height, &f.Resolution, &f.QualityLabel, &f.QualityScore,
			&f.IsSample, &f.IsHidden, &f.Season, &f.Episode, &f.GroupedID, &f.HasTGThumb, &f.CreatedAt,
		)
		if err == nil {
			if !f.IsHidden {
				return &f, nil
			}
			// If exact doc was previously hidden by a better copy of the same resolution, return the winning edition!
			winner, wErr := s.findActiveEditionByTitle(ctx, f.TitleID, f.Season, f.Episode, f.Resolution)
			if wErr == nil && winner != nil {
				return winner, nil
			}
			return &f, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}

	// Tier 2 & 3: Different file of the same movie/episode + resolution under keep_best.
	if incomingSample || strings.EqualFold(strings.TrimSpace(policy), "keep_all_versions") {
		return nil, nil
	}
	if len(keys) == 0 && normalizedName == "" {
		return nil, nil
	}

	var f CatalogFile
	err := s.pool.QueryRow(ctx, `
SELECT f.channel_id, f.msg_id, f.tg_doc_id, f.title_id, f.file_name, f.size, f.mime_type, f.duration_sec, f.width, f.height,
       f.resolution, f.quality_label, f.quality_score, f.is_sample, f.is_hidden, f.season, f.episode, f.grouped_id, f.has_tg_thumb, f.created_at
FROM tg_catalog_files f
JOIN tg_catalog_titles t ON t.id = f.title_id
WHERE NOT f.is_hidden
  AND NOT f.is_sample
  AND f.season = $1
  AND f.episode = $2
  AND f.resolution = $3
  AND f.quality_score >= $4
  AND (
      t.canonical_key = ANY($5)
      OR (t.media_type = $6 AND t.normalized_name <> '' AND t.normalized_name = $7 AND (t.year = $8 OR $8 = 0 OR t.year = 0))
  )
ORDER BY f.quality_score DESC, f.size DESC, f.msg_id ASC
LIMIT 1`,
		season, episode, resolution, incomingScore, keys, mediaType, normalizedName, year,
	).Scan(
		&f.ChannelID, &f.MsgID, &f.TGDocID, &f.TitleID, &f.FileName, &f.Size, &f.MimeType,
		&f.DurationSec, &f.Width, &f.Height, &f.Resolution, &f.QualityLabel, &f.QualityScore,
		&f.IsSample, &f.IsHidden, &f.Season, &f.Episode, &f.GroupedID, &f.HasTGThumb, &f.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func (s *Store) findActiveEditionByTitle(ctx context.Context, titleID int64, season, episode int, resolution string) (*CatalogFile, error) {
	var f CatalogFile
	err := s.pool.QueryRow(ctx, `
SELECT channel_id, msg_id, tg_doc_id, title_id, file_name, size, mime_type, duration_sec, width, height,
       resolution, quality_label, quality_score, is_sample, is_hidden, season, episode, grouped_id, has_tg_thumb, created_at
FROM tg_catalog_files
WHERE title_id = $1 AND season = $2 AND episode = $3 AND resolution = $4 AND NOT is_hidden
ORDER BY quality_score DESC, size DESC, msg_id ASC
LIMIT 1`, titleID, season, episode, resolution).Scan(
		&f.ChannelID, &f.MsgID, &f.TGDocID, &f.TitleID, &f.FileName, &f.Size, &f.MimeType,
		&f.DurationSec, &f.Width, &f.Height, &f.Resolution, &f.QualityLabel, &f.QualityScore,
		&f.IsSample, &f.IsHidden, &f.Season, &f.Episode, &f.GroupedID, &f.HasTGThumb, &f.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// UpsertCatalogEntry collapses logical titles (same movie/series) and enforces 3-tier edition dedup
// inside a serialized PostgreSQL transaction.
func (s *Store) UpsertCatalogEntry(ctx context.Context, title CatalogTitle, file CatalogFile, policy string) (UpsertCatalogResult, error) {
	var res UpsertCatalogResult
	if s == nil || s.pool == nil || file.MsgID <= 0 || file.TGDocID == 0 {
		return res, nil
	}
	if file.CreatedAt.IsZero() {
		file.CreatedAt = time.Now().UTC()
	}
	keepAll := strings.EqualFold(strings.TrimSpace(policy), "keep_all_versions")

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lockKey := title.NormalizedName
	if lockKey == "" {
		lockKey = title.CanonicalKey
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, lockKey); err != nil {
		return res, err
	}

	// 1. Find existing logical title by canonical_key, tmdb_id, or normalized title+year.
	var titleID int64
	var existingPoster, existingBackdrop string
	var existingThumbMsg int
	err = tx.QueryRow(ctx, `
SELECT id, poster_url, backdrop_url, thumb_msg_id
FROM tg_catalog_titles
WHERE canonical_key = $1
   OR ($2 > 0 AND tmdb_id = $2 AND media_type = $3)
   OR (media_type = $3 AND normalized_name <> '' AND normalized_name = $4 AND ($5 = 0 OR year = 0 OR year = $5))
ORDER BY (canonical_key = $1) DESC, (tmdb_id > 0) DESC, id ASC
LIMIT 1`,
		title.CanonicalKey, title.TMDBID, title.MediaType, title.NormalizedName, title.Year,
	).Scan(&titleID, &existingPoster, &existingBackdrop, &existingThumbMsg)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return res, err
	}

	if errors.Is(err, pgx.ErrNoRows) {
		thumbChID := title.ThumbChannelID
		thumbID := title.ThumbMsgID
		if thumbID == 0 && file.HasTGThumb && !file.IsSample {
			thumbChID = file.ChannelID
			thumbID = file.MsgID
		}
		needsTMDB := title.TMDBID <= 0
		err = tx.QueryRow(ctx, `
INSERT INTO tg_catalog_titles (
	canonical_key, media_type, title, normalized_name, original_title, year,
	overview, rating, genres, tmdb_id, poster_url, backdrop_url, thumb_channel_id, thumb_msg_id, runtime_sec,
	needs_tmdb_sync, created_at, updated_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,NOW(),NOW())
RETURNING id`,
			title.CanonicalKey, title.MediaType, title.Title, title.NormalizedName, title.OriginalTitle, title.Year,
			title.Overview, title.Rating, title.Genres, title.TMDBID, title.PosterURL, title.BackdropURL, thumbChID, thumbID, title.RuntimeSec, needsTMDB,
		).Scan(&titleID)
		if err != nil {
			return res, err
		}
	} else {
		thumbChID := title.ThumbChannelID
		thumbID := existingThumbMsg
		if title.ThumbMsgID > 0 && existingThumbMsg == 0 {
			thumbID = title.ThumbMsgID
		}
		// Upgrade canonical_key if a fallback key just resolved an official TMDB key.
		updateKey := strings.HasPrefix(title.CanonicalKey, "tmdb:")
		if _, err := tx.Exec(ctx, `
UPDATE tg_catalog_titles
SET canonical_key = CASE WHEN $2 AND NOT EXISTS (SELECT 1 FROM tg_catalog_titles WHERE canonical_key = $3 AND id <> $1) THEN $3 ELSE canonical_key END,
    title = CASE WHEN $4 <> '' AND length($4) >= 2 THEN CASE WHEN tmdb_id = 0 OR $5 > 0 THEN $4 ELSE title END ELSE title END,
    original_title = CASE WHEN $6 <> '' THEN $6 ELSE original_title END,
    year = CASE WHEN year = 0 AND $7 > 0 THEN $7 ELSE year END,
    overview = CASE WHEN overview = '' AND $8 <> '' THEN $8 ELSE overview END,
    rating = CASE WHEN rating = 0 AND $9 > 0 THEN $9 ELSE rating END,
    genres = CASE WHEN genres = '' AND $10 <> '' THEN $10 ELSE genres END,
    tmdb_id = CASE WHEN tmdb_id = 0 AND $5 > 0 THEN $5 ELSE tmdb_id END,
    needs_tmdb_sync = CASE WHEN $5 > 0 THEN FALSE ELSE needs_tmdb_sync END,
    poster_url = CASE WHEN $11 <> '' THEN $11 ELSE poster_url END,
    backdrop_url = CASE WHEN $12 <> '' THEN $12 ELSE backdrop_url END,
    thumb_channel_id = CASE WHEN $13 > 0 AND thumb_msg_id = 0 THEN $15 ELSE thumb_channel_id END,
    thumb_msg_id = CASE WHEN $13 > 0 THEN $13 ELSE thumb_msg_id END,
    runtime_sec = CASE WHEN runtime_sec = 0 AND $14 > 0 THEN $14 ELSE runtime_sec END,
    updated_at = NOW()
WHERE id = $1`,
			titleID, updateKey, title.CanonicalKey, title.Title, title.TMDBID, title.OriginalTitle, title.Year,
			title.Overview, title.Rating, title.Genres, title.PosterURL, title.BackdropURL, thumbID, title.RuntimeSec, thumbChID,
		); err != nil {
			return res, err
		}
	}
	res.TitleID = titleID

	// 2. Check if this exact Telegram Document.ID is already cataloged under another (channel_id, msg_id).
	var existingChID int64
	var existingMsgID int
	var existingHidden bool
	err = tx.QueryRow(ctx, `SELECT channel_id, msg_id, is_hidden FROM tg_catalog_files WHERE tg_doc_id = $1 LIMIT 1`, file.TGDocID).Scan(&existingChID, &existingMsgID, &existingHidden)
	if err == nil && (existingChID != file.ChannelID || existingMsgID != file.MsgID) {
		res.CanonicalMsgID = existingMsgID
		res.HiddenNew = true
		if err := refreshTitleRollupTx(ctx, tx, titleID); err != nil {
			return res, err
		}
		if err := tx.Commit(ctx); err != nil {
			return res, err
		}
		return res, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return res, err
	}

	// 3. Apply Tier 3 Same-Resolution Edition Dedup (unless keep_all_versions or sample).
	file.IsHidden = false
	if !keepAll && !file.IsSample {
		rows, qErr := tx.Query(ctx, `
SELECT channel_id, msg_id, quality_score, size
FROM tg_catalog_files
WHERE title_id = $1 AND season = $2 AND episode = $3 AND resolution = $4
  AND NOT (channel_id = $5 AND msg_id = $6) AND NOT is_hidden AND NOT is_sample
ORDER BY quality_score DESC, size DESC, msg_id ASC`,
			titleID, file.Season, file.Episode, file.Resolution, file.ChannelID, file.MsgID,
		)
		if qErr != nil {
			return res, qErr
		}
		type contender struct {
			chID  int64
			msgID int
			score int
			size  int64
		}
		var active []contender
		for rows.Next() {
			var c contender
			if sErr := rows.Scan(&c.chID, &c.msgID, &c.score, &c.size); sErr == nil {
				active = append(active, c)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return res, err
		}

		if len(active) > 0 {
			best := active[0]
			if best.score > file.QualityScore || (best.score == file.QualityScore && best.size >= file.Size) {
				file.IsHidden = true
				res.HiddenNew = true
				res.CanonicalMsgID = best.msgID
			} else {
				res.ReplacedExisting = true
				for _, c := range active {
					res.HiddenMsgIDs = append(res.HiddenMsgIDs, c.msgID)
					if _, uErr := tx.Exec(ctx, `UPDATE tg_catalog_files SET is_hidden = TRUE WHERE channel_id = $1 AND msg_id = $2`, c.chID, c.msgID); uErr != nil {
						return res, uErr
					}
				}
			}
		}
	}

	// 4. Upsert tg_catalog_files row keyed by (channel_id, msg_id).
	var inserted bool
	err = tx.QueryRow(ctx, `
INSERT INTO tg_catalog_files (
	channel_id, msg_id, tg_doc_id, title_id, file_name, size, mime_type,
	duration_sec, width, height, resolution, quality_label, quality_score,
	is_sample, is_hidden, season, episode, grouped_id, has_tg_thumb, created_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)
ON CONFLICT (channel_id, msg_id) DO UPDATE
SET title_id = EXCLUDED.title_id,
    file_name = EXCLUDED.file_name,
    size = EXCLUDED.size,
    mime_type = EXCLUDED.mime_type,
    duration_sec = CASE WHEN EXCLUDED.duration_sec > 0 THEN EXCLUDED.duration_sec ELSE tg_catalog_files.duration_sec END,
    width = CASE WHEN EXCLUDED.width > 0 THEN EXCLUDED.width ELSE tg_catalog_files.width END,
    height = CASE WHEN EXCLUDED.height > 0 THEN EXCLUDED.height ELSE tg_catalog_files.height END,
    resolution = EXCLUDED.resolution,
    quality_label = EXCLUDED.quality_label,
    quality_score = EXCLUDED.quality_score,
    is_sample = EXCLUDED.is_sample,
    is_hidden = EXCLUDED.is_hidden,
    season = EXCLUDED.season,
    episode = EXCLUDED.episode,
    grouped_id = CASE WHEN EXCLUDED.grouped_id <> 0 THEN EXCLUDED.grouped_id ELSE tg_catalog_files.grouped_id END,
    has_tg_thumb = tg_catalog_files.has_tg_thumb OR EXCLUDED.has_tg_thumb
RETURNING (xmax = 0)`,
		file.ChannelID, file.MsgID, file.TGDocID, titleID, file.FileName, file.Size, file.MimeType,
		file.DurationSec, file.Width, file.Height, file.Resolution, file.QualityLabel, file.QualityScore,
		file.IsSample, file.IsHidden, file.Season, file.Episode, file.GroupedID, file.HasTGThumb, file.CreatedAt,
	).Scan(&inserted)
	if err != nil {
		return res, err
	}

	res.Inserted = inserted
	if res.CanonicalMsgID == 0 {
		res.CanonicalMsgID = file.MsgID
	}

	// Ensure title has thumb pointing to an active file with a Telegram thumb.
	if file.HasTGThumb && !file.IsHidden && !file.IsSample {
		_, _ = tx.Exec(ctx, `
UPDATE tg_catalog_titles
SET thumb_channel_id = CASE WHEN thumb_msg_id = 0 OR $2 THEN $4 ELSE thumb_channel_id END,
    thumb_msg_id = CASE WHEN thumb_msg_id = 0 OR $2 THEN $3 ELSE thumb_msg_id END,
    updated_at = NOW()
WHERE id = $1`, titleID, res.ReplacedExisting, file.MsgID, file.ChannelID)
	}

	if err := refreshTitleRollupTx(ctx, tx, titleID); err != nil {
		return res, err
	}

	// Prune any empty title rows left behind if a file moved to an upgraded TMDB canonical_key.
	_, _ = tx.Exec(ctx, `DELETE FROM tg_catalog_titles t WHERE t.id <> $1 AND t.active_file_count = 0 AND NOT EXISTS (SELECT 1 FROM tg_catalog_files f WHERE f.title_id = t.id)`, titleID)

	if err := tx.Commit(ctx); err != nil {
		return res, err
	}
	return res, nil
}

func refreshTitleRollupTx(ctx context.Context, tx pgx.Tx, titleID int64) error {
	_, err := tx.Exec(ctx, `
UPDATE tg_catalog_titles t
SET active_file_count = sub.fc,
    active_ep_count = sub.ec,
    best_channel_id = sub.bch,
    best_msg_id = sub.bmsg,
    best_file_name = sub.bname,
    best_quality_label = sub.bq,
    best_size = sub.bsz
FROM (
	SELECT COUNT(*)::int AS fc,
	       COUNT(DISTINCT CASE WHEN season > 0 THEN (season::bigint << 20) | episode::bigint END)::int AS ec,
	       COALESCE((ARRAY_AGG(channel_id ORDER BY quality_score DESC, size DESC, msg_id ASC))[1], 0) AS bch,
	       COALESCE((ARRAY_AGG(msg_id ORDER BY quality_score DESC, size DESC, msg_id ASC))[1], 0) AS bmsg,
	       COALESCE((ARRAY_AGG(file_name ORDER BY quality_score DESC, size DESC, msg_id ASC))[1], '') AS bname,
	       COALESCE((ARRAY_AGG(quality_label ORDER BY quality_score DESC, size DESC, msg_id ASC))[1], '') AS bq,
	       COALESCE((ARRAY_AGG(size ORDER BY quality_score DESC, size DESC, msg_id ASC))[1], 0) AS bsz
	FROM tg_catalog_files
	WHERE title_id = $1 AND NOT is_hidden AND NOT is_sample
) sub
WHERE t.id = $1`, titleID)
	return err
}

// UpdateTitleArtworkFromAlbum attaches an album photo msgID as poster fallback on all titles sharing groupedID.
func (s *Store) UpdateTitleArtworkFromAlbum(ctx context.Context, groupedID int64, photoMsgID int) error {
	return s.UpdateTitleArtworkFromAlbumInChannel(ctx, 0, groupedID, photoMsgID)
}

// UpdateTitleArtworkFromAlbumInChannel attaches an album photo (channelID, photoMsgID) as poster fallback.
func (s *Store) UpdateTitleArtworkFromAlbumInChannel(ctx context.Context, channelID int64, groupedID int64, photoMsgID int) error {
	if s == nil || s.pool == nil || groupedID == 0 || photoMsgID <= 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
UPDATE tg_catalog_titles t
SET thumb_channel_id = $1, thumb_msg_id = $3, updated_at = NOW()
FROM tg_catalog_files f
WHERE f.title_id = t.id AND f.channel_id = $1 AND f.grouped_id = $2 AND t.thumb_msg_id = 0`, channelID, groupedID, photoMsgID)
	return err
}

// MarkCatalogFileDeleted removes missing LOG_CHANNEL messages from tg_catalog_files.
func (s *Store) MarkCatalogFileDeleted(ctx context.Context, msgID int) error {
	return s.MarkCatalogFileDeletedInChannel(ctx, 0, msgID)
}

// MarkCatalogFileDeletedInChannel removes (channelID, msgID) and promotes the next best copy cleanly.
func (s *Store) MarkCatalogFileDeletedInChannel(ctx context.Context, channelID int64, msgID int) error {
	if s == nil || s.pool == nil || msgID <= 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var titleID int64
	var season, episode int
	var resolution string
	err = tx.QueryRow(ctx, `DELETE FROM tg_catalog_files WHERE channel_id = $1 AND msg_id = $2 RETURNING title_id, season, episode, resolution`, channelID, msgID).
		Scan(&titleID, &season, &episode, &resolution)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	// Promote best hidden copy if no visible copy remains for that resolution.
	_, _ = tx.Exec(ctx, `
WITH candidate AS (
	SELECT channel_id, msg_id FROM tg_catalog_files
	WHERE title_id = $1 AND season = $2 AND episode = $3 AND resolution = $4 AND NOT is_sample
	ORDER BY quality_score DESC, size DESC, msg_id ASC
	LIMIT 1
)
UPDATE tg_catalog_files f
SET is_hidden = FALSE
FROM candidate c
WHERE f.channel_id = c.channel_id AND f.msg_id = c.msg_id
  AND NOT EXISTS (
	SELECT 1 FROM tg_catalog_files a
	WHERE a.title_id = $1 AND a.season = $2 AND a.episode = $3 AND a.resolution = $4 AND NOT a.is_hidden
  )`, titleID, season, episode, resolution)

	_ = refreshTitleRollupTx(ctx, tx, titleID)
	_, _ = tx.Exec(ctx, `DELETE FROM tg_catalog_titles WHERE id = $1 AND active_file_count = 0 AND NOT EXISTS (SELECT 1 FROM tg_catalog_files WHERE title_id = $1)`, titleID)
	return tx.Commit(ctx)
}

// MaxCatalogMsgID returns the highest archived channel msg_id across catalog and recent_files.
func (s *Store) MaxCatalogMsgID(ctx context.Context) (int, error) {
	_, overall, err := s.CatalogWatermarks(ctx)
	return overall, err
}

// CatalogWatermarks returns (catalogMaxMsgID, highestKnownMsgID across catalog & recent_files).
func (s *Store) CatalogWatermarks(ctx context.Context) (catalogMax int, overallMax int, err error) {
	if s == nil || s.pool == nil {
		return 0, 0, nil
	}
	err = s.pool.QueryRow(ctx, `
SELECT
	COALESCE((SELECT MAX(msg_id) FROM tg_catalog_files), 0),
	GREATEST(
		COALESCE((SELECT MAX(msg_id) FROM tg_catalog_files), 0),
		COALESCE((SELECT MAX(msg_id) FROM tg_recent_files), 0)
	)`).Scan(&catalogMax, &overallMax)
	return catalogMax, overallMax, err
}

// ListIndexedMsgIDs returns indexed msg_ids for channel backfill / missing-post verification.
func (s *Store) ListIndexedMsgIDs(ctx context.Context, limit int) ([]int, error) {
	if s == nil || s.pool == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 2000
	}
	rows, err := s.pool.Query(ctx, `SELECT msg_id FROM tg_catalog_files WHERE channel_id = 0 ORDER BY msg_id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// GetThumbInfo looks up poster metadata needed to serve /api/app/thumb/{msgID}.
func (s *Store) GetThumbInfo(ctx context.Context, msgID int) (*ThumbLookup, error) {
	return s.GetThumbInfoInChannel(ctx, 0, msgID)
}

// GetThumbInfoInChannel looks up poster metadata across primary LOG_CHANNEL or archive channels.
func (s *Store) GetThumbInfoInChannel(ctx context.Context, channelID int64, msgID int) (*ThumbLookup, error) {
	if s == nil || s.pool == nil || msgID <= 0 {
		return nil, nil
	}
	var info ThumbLookup
	err := s.pool.QueryRow(ctx, `
SELECT f.channel_id, f.msg_id, t.id, t.poster_url, t.thumb_channel_id, t.thumb_msg_id, f.grouped_id, f.has_tg_thumb
FROM tg_catalog_files f
JOIN tg_catalog_titles t ON t.id = f.title_id
WHERE (f.channel_id = $1 AND f.msg_id = $2) OR (t.thumb_channel_id = $1 AND t.thumb_msg_id = $2)
ORDER BY (f.channel_id = $1 AND f.msg_id = $2) DESC
LIMIT 1`, channelID, msgID).Scan(&info.ChannelID, &info.MsgID, &info.TitleID, &info.PosterURL, &info.ThumbChannelID, &info.ThumbMsgID, &info.GroupedID, &info.HasTGThumb)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &info, nil
}

const catalogTitleSummarySQL = `
SELECT
	t.id, t.canonical_key, t.media_type, t.title, t.normalized_name, t.original_title, t.year,
	t.overview, t.rating, t.genres, t.tmdb_id, t.poster_url, t.backdrop_url, t.thumb_channel_id, t.thumb_msg_id,
	t.runtime_sec, t.created_at, t.updated_at,
	t.active_file_count,
	t.active_ep_count,
	t.best_channel_id,
	t.best_msg_id,
	t.best_file_name,
	t.best_quality_label,
	t.best_size,
	t.needs_tmdb_sync,
	COALESCE(wp.msg_id, 0),
	COALESCE(wp.position_ms, 0),
	COALESCE(wp.duration_ms, 0),
	(uw.title_id IS NOT NULL)
FROM tg_catalog_titles t
LEFT JOIN tg_watch_progress wp ON wp.title_id = t.id AND wp.user_key = $1
LEFT JOIN tg_user_watchlist uw ON uw.title_id = t.id AND uw.user_key = $1`

func scanCatalogTitleSummary(row pgx.Row) (CatalogTitle, error) {
	var t CatalogTitle
	err := row.Scan(
		&t.ID, &t.CanonicalKey, &t.MediaType, &t.Title, &t.NormalizedName, &t.OriginalTitle, &t.Year,
		&t.Overview, &t.Rating, &t.Genres, &t.TMDBID, &t.PosterURL, &t.BackdropURL, &t.ThumbChannelID, &t.ThumbMsgID,
		&t.RuntimeSec, &t.CreatedAt, &t.UpdatedAt,
		&t.FileCount, &t.EpisodeCount,
		&t.BestChannelID, &t.BestMsgID, &t.BestFileName, &t.BestQualityLabel, &t.BestSize,
		&t.NeedsTMDBSync,
		&t.ResumeMsgID, &t.ResumePositionMs, &t.ResumeDurationMs, &t.InMyList,
	)
	return t, err
}

// GetCatalogHome returns categorized Netflix shelves and genre pills for userKey.
func (s *Store) GetCatalogHome(ctx context.Context, userKey string) (*CatalogHomeData, error) {
	return s.GetCatalogHomeScoped(ctx, userKey, false)
}

// GetCatalogHomeScoped returns categorized Netflix shelves honoring optional Kids profile filtering.
func (s *Store) GetCatalogHomeScoped(ctx context.Context, userKey string, kidsOnly bool) (*CatalogHomeData, error) {
	out := &CatalogHomeData{
		ContinueWatching: []CatalogTitle{},
		MyList:           []CatalogTitle{},
		RecentlyAdded:    []CatalogTitle{},
		Movies:           []CatalogTitle{},
		Series:           []CatalogTitle{},
		Genres:           []string{},
	}
	if s == nil || s.pool == nil {
		return out, nil
	}
	kidsClause := ""
	if kidsOnly {
		kidsClause = " AND t.genres NOT ILIKE '%Horror%'"
	}

	// Continue Watching
	cwRows, err := s.pool.Query(ctx, catalogTitleSummarySQL+`
WHERE t.active_file_count > 0 AND wp.position_ms > 5000 AND (wp.duration_ms = 0 OR wp.position_ms < (wp.duration_ms * 95) / 100)`+kidsClause+`
ORDER BY wp.updated_at DESC
LIMIT 20`, userKey)
	if err == nil {
		for cwRows.Next() {
			if item, sErr := scanCatalogTitleSummary(cwRows); sErr == nil {
				out.ContinueWatching = append(out.ContinueWatching, item)
			}
		}
		cwRows.Close()
	}

	// My List (Watchlist)
	wlRows, err := s.pool.Query(ctx, catalogTitleSummarySQL+`
WHERE t.active_file_count > 0 AND uw.user_key IS NOT NULL`+kidsClause+`
ORDER BY uw.created_at DESC
LIMIT 40`, userKey)
	if err == nil {
		for wlRows.Next() {
			if item, sErr := scanCatalogTitleSummary(wlRows); sErr == nil {
				out.MyList = append(out.MyList, item)
			}
		}
		wlRows.Close()
	}

	// Recently Added (up to 40)
	recRows, err := s.pool.Query(ctx, catalogTitleSummarySQL+`
WHERE t.active_file_count > 0`+kidsClause+`
ORDER BY t.updated_at DESC, t.id DESC
LIMIT 40`, userKey)
	if err != nil {
		return nil, err
	}
	genreSet := make(map[string]struct{})
	for recRows.Next() {
		item, sErr := scanCatalogTitleSummary(recRows)
		if sErr != nil {
			continue
		}
		out.RecentlyAdded = append(out.RecentlyAdded, item)
		if item.MediaType == "series" {
			if len(out.Series) < 25 {
				out.Series = append(out.Series, item)
			}
		} else {
			if len(out.Movies) < 25 {
				out.Movies = append(out.Movies, item)
			}
		}
		for _, g := range strings.Split(item.Genres, ",") {
			g = strings.TrimSpace(g)
			if g != "" {
				genreSet[g] = struct{}{}
			}
		}
	}
	recRows.Close()
	if err := recRows.Err(); err != nil {
		return nil, err
	}

	// Backfill separate Movies / Series queries if RecentlyAdded skewed to one type.
	if len(out.Movies) < 25 {
		mRows, mErr := s.pool.Query(ctx, catalogTitleSummarySQL+` WHERE t.active_file_count > 0 AND t.media_type = 'movie'`+kidsClause+` ORDER BY t.updated_at DESC LIMIT 25`, userKey)
		if mErr == nil {
			out.Movies = out.Movies[:0]
			for mRows.Next() {
				if item, sErr := scanCatalogTitleSummary(mRows); sErr == nil {
					out.Movies = append(out.Movies, item)
				}
			}
			mRows.Close()
		}
	}
	if len(out.Series) < 25 {
		sRows, sErr := s.pool.Query(ctx, catalogTitleSummarySQL+` WHERE t.active_file_count > 0 AND t.media_type = 'series'`+kidsClause+` ORDER BY t.updated_at DESC LIMIT 25`, userKey)
		if sErr == nil {
			out.Series = out.Series[:0]
			for sRows.Next() {
				if item, scanErr := scanCatalogTitleSummary(sRows); scanErr == nil {
					out.Series = append(out.Series, item)
				}
			}
			sRows.Close()
		}
	}

	if len(out.RecentlyAdded) > 0 {
		// Pick featured title preferring items with backdrop/poster and highest rating/recent timestamp.
		bestIdx := 0
		bestScore := -1.0
		for i, item := range out.RecentlyAdded {
			sc := item.Rating
			if item.BackdropURL != "" {
				sc += 20
			} else if item.PosterURL != "" {
				sc += 10
			} else if item.ThumbMsgID > 0 {
				sc += 5
			}
			if i == 0 {
				sc += 1
			}
			if sc > bestScore {
				bestScore = sc
				bestIdx = i
			}
		}
		feat := out.RecentlyAdded[bestIdx]
		out.Featured = &feat
	}

	for g := range genreSet {
		out.Genres = append(out.Genres, g)
	}
	sort.Strings(out.Genres)
	return out, nil
}

func normalizeSearchQuery(raw string) string {
	cleaned := strings.NewReplacer("'", "", "’", "", "`", "").Replace(strings.ToLower(strings.TrimSpace(raw)))
	var b strings.Builder
	b.Grow(len(cleaned))
	prevSpace := false
	for _, r := range cleaned {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace && b.Len() > 0 {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// QueryCatalogTitles searches and filters catalog titles with pagination.
func (s *Store) QueryCatalogTitles(ctx context.Context, q, mediaType, genre, userKey string, limit, offset int) ([]CatalogTitle, int, error) {
	if s == nil || s.pool == nil {
		return []CatalogTitle{}, 0, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	if offset < 0 {
		offset = 0
	}
	q = strings.TrimSpace(q)
	normQ := normalizeSearchQuery(q)
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	genre = strings.TrimSpace(genre)

	var total int
	err := s.pool.QueryRow(ctx, `
SELECT COUNT(*) FROM (
	SELECT 1
	FROM tg_catalog_titles t
	WHERE t.active_file_count > 0
	  AND ($1 = '' OR t.media_type = $1)
	  AND ($2 = '' OR t.title ILIKE '%' || $2 || '%' OR t.original_title ILIKE '%' || $2 || '%' OR ($4 <> '' AND t.normalized_name ILIKE '%' || $4 || '%'))
	  AND ($3 = '' OR t.genres ILIKE '%' || $3 || '%')
	LIMIT 2000
) sub`,
		mediaType, q, genre, normQ,
	).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	rows, err := s.pool.Query(ctx, catalogTitleSummarySQL+`
WHERE t.active_file_count > 0
  AND ($2 = '' OR t.media_type = $2)
  AND ($3 = '' OR t.title ILIKE '%' || $3 || '%' OR t.original_title ILIKE '%' || $3 || '%' OR ($7 <> '' AND t.normalized_name ILIKE '%' || $7 || '%'))
  AND ($4 = '' OR t.genres ILIKE '%' || $4 || '%')
ORDER BY
  CASE
    WHEN $3 = '' THEN 1
    WHEN LOWER(t.title) = LOWER($3) OR ($7 <> '' AND t.normalized_name = $7) THEN 0
    WHEN LEFT(LOWER(t.title), LENGTH($3)) = LOWER($3) OR ($7 <> '' AND LEFT(t.normalized_name, LENGTH($7)) = $7) THEN 1
    ELSE 2
  END ASC,
  t.updated_at DESC, t.id DESC
LIMIT $5 OFFSET $6`,
		userKey, mediaType, q, genre, limit, offset, normQ,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]CatalogTitle, 0, limit)
	for rows.Next() {
		if item, sErr := scanCatalogTitleSummary(rows); sErr == nil {
			items = append(items, item)
		}
	}
	return items, total, rows.Err()
}

// GetCatalogTitleDetail returns full title metadata, playable editions/episodes, and watch progress.
func (s *Store) GetCatalogTitleDetail(ctx context.Context, titleID int64, userKey string) (*CatalogTitleDetail, error) {
	if s == nil || s.pool == nil || titleID <= 0 {
		return nil, nil
	}
	title, err := scanCatalogTitleSummary(s.pool.QueryRow(ctx, catalogTitleSummarySQL+` WHERE t.id = $2`, userKey, titleID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
SELECT channel_id, msg_id, tg_doc_id, title_id, file_name, size, mime_type,
       duration_sec, width, height, resolution, quality_label, quality_score,
       is_sample, is_hidden, season, episode, grouped_id, has_tg_thumb, created_at
FROM tg_catalog_files
WHERE title_id = $1 AND NOT is_hidden AND NOT is_sample
ORDER BY season ASC, episode ASC, quality_score DESC, size DESC, msg_id ASC`, titleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	files := make([]CatalogFile, 0, 8)
	for rows.Next() {
		var f CatalogFile
		if sErr := rows.Scan(
			&f.ChannelID, &f.MsgID, &f.TGDocID, &f.TitleID, &f.FileName, &f.Size, &f.MimeType,
			&f.DurationSec, &f.Width, &f.Height, &f.Resolution, &f.QualityLabel, &f.QualityScore,
			&f.IsSample, &f.IsHidden, &f.Season, &f.Episode, &f.GroupedID, &f.HasTGThumb, &f.CreatedAt,
		); sErr == nil {
			files = append(files, f)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var prog *WatchProgress
	if title.ResumeMsgID > 0 || title.ResumePositionMs > 0 {
		prog = &WatchProgress{
			UserKey:    userKey,
			TitleID:    titleID,
			MsgID:      title.ResumeMsgID,
			PositionMs: title.ResumePositionMs,
			DurationMs: title.ResumeDurationMs,
		}
	}

	episodes, _ := s.ListCatalogEpisodes(ctx, titleID)
	epProgress, _ := s.ListEpisodeProgress(ctx, userKey, titleID)
	subtitles, _ := s.ListSubtitlesForTitle(ctx, titleID, title.NormalizedName)

	return &CatalogTitleDetail{
		Title:           title,
		Files:           files,
		Episodes:        episodes,
		EpisodeProgress: epProgress,
		Subtitles:       subtitles,
		Progress:        prog,
	}, nil
}

// UpsertWatchProgress saves title-level AND per-episode watch progress for Continue Watching & Series UI.
func (s *Store) UpsertWatchProgress(ctx context.Context, userKey string, titleID int64, msgID int, positionMs, durationMs int64) error {
	if s == nil || s.pool == nil || userKey == "" || titleID <= 0 || msgID <= 0 {
		return nil
	}
	if positionMs < 0 {
		positionMs = 0
	}
	if durationMs < 0 {
		durationMs = 0
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO tg_watch_progress (user_key, title_id, msg_id, position_ms, duration_ms, updated_at)
VALUES ($1, $2, $3, $4, $5, NOW())
ON CONFLICT (user_key, title_id) DO UPDATE
SET msg_id = EXCLUDED.msg_id,
    position_ms = EXCLUDED.position_ms,
    duration_ms = CASE WHEN EXCLUDED.duration_ms > 0 THEN EXCLUDED.duration_ms ELSE tg_watch_progress.duration_ms END,
    updated_at = NOW()`,
		userKey, titleID, msgID, positionMs, durationMs)
	if err != nil {
		return err
	}

	var season, episode int
	if qErr := s.pool.QueryRow(ctx, `SELECT season, episode FROM tg_catalog_files WHERE title_id = $1 AND msg_id = $2 LIMIT 1`, titleID, msgID).Scan(&season, &episode); qErr == nil && season > 0 && episode > 0 {
		completed := durationMs > 0 && (positionMs*100 >= durationMs*90)
		_, _ = s.pool.Exec(ctx, `
INSERT INTO tg_episode_progress (user_key, title_id, season, episode, msg_id, position_ms, duration_ms, completed, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())
ON CONFLICT (user_key, title_id, season, episode) DO UPDATE
SET msg_id = EXCLUDED.msg_id,
    position_ms = EXCLUDED.position_ms,
    duration_ms = CASE WHEN EXCLUDED.duration_ms > 0 THEN EXCLUDED.duration_ms ELSE tg_episode_progress.duration_ms END,
    completed = tg_episode_progress.completed OR EXCLUDED.completed,
    updated_at = NOW()`,
			userKey, titleID, season, episode, msgID, positionMs, durationMs, completed)
	}
	return nil
}

// UpsertCatalogEpisodes caches TMDB episode names, overviews, and still URLs for a TV series.
func (s *Store) UpsertCatalogEpisodes(ctx context.Context, eps []CatalogEpisode) error {
	if s == nil || s.pool == nil || len(eps) == 0 {
		return nil
	}
	for _, ep := range eps {
		if ep.TitleID <= 0 || ep.Season <= 0 || ep.Episode <= 0 {
			continue
		}
		_, _ = s.pool.Exec(ctx, `
INSERT INTO tg_catalog_episodes (title_id, season, episode, name, overview, air_date, still_url, runtime_sec, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())
ON CONFLICT (title_id, season, episode) DO UPDATE
SET name = CASE WHEN EXCLUDED.name <> '' THEN EXCLUDED.name ELSE tg_catalog_episodes.name END,
    overview = CASE WHEN EXCLUDED.overview <> '' THEN EXCLUDED.overview ELSE tg_catalog_episodes.overview END,
    air_date = CASE WHEN EXCLUDED.air_date <> '' THEN EXCLUDED.air_date ELSE tg_catalog_episodes.air_date END,
    still_url = CASE WHEN EXCLUDED.still_url <> '' THEN EXCLUDED.still_url ELSE tg_catalog_episodes.still_url END,
    runtime_sec = CASE WHEN EXCLUDED.runtime_sec > 0 THEN EXCLUDED.runtime_sec ELSE tg_catalog_episodes.runtime_sec END,
    updated_at = NOW()`,
			ep.TitleID, ep.Season, ep.Episode, ep.Name, ep.Overview, ep.AirDate, ep.StillURL, ep.RuntimeSec)
	}
	return nil
}

// ListCatalogEpisodes lists cached episode metadata for titleID ordered by season and episode.
func (s *Store) ListCatalogEpisodes(ctx context.Context, titleID int64) ([]CatalogEpisode, error) {
	if s == nil || s.pool == nil || titleID <= 0 {
		return []CatalogEpisode{}, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT title_id, season, episode, name, overview, air_date, still_url, runtime_sec
FROM tg_catalog_episodes
WHERE title_id = $1
ORDER BY season ASC, episode ASC`, titleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CatalogEpisode, 0, 24)
	for rows.Next() {
		var e CatalogEpisode
		if sErr := rows.Scan(&e.TitleID, &e.Season, &e.Episode, &e.Name, &e.Overview, &e.AirDate, &e.StillURL, &e.RuntimeSec); sErr == nil {
			out = append(out, e)
		}
	}
	return out, rows.Err()
}

// ListEpisodeProgress returns per-episode watch progress for (userKey, titleID).
func (s *Store) ListEpisodeProgress(ctx context.Context, userKey string, titleID int64) ([]EpisodeProgress, error) {
	if s == nil || s.pool == nil || userKey == "" || titleID <= 0 {
		return []EpisodeProgress{}, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT season, episode, msg_id, position_ms, duration_ms, completed
FROM tg_episode_progress
WHERE user_key = $1 AND title_id = $2
ORDER BY season ASC, episode ASC`, userKey, titleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]EpisodeProgress, 0, 16)
	for rows.Next() {
		var ep EpisodeProgress
		if sErr := rows.Scan(&ep.Season, &ep.Episode, &ep.MsgID, &ep.PositionMs, &ep.DurationMs, &ep.Completed); sErr == nil {
			out = append(out, ep)
		}
	}
	return out, rows.Err()
}

// UpsertCatalogSubtitle stores an indexed sidecar subtitle (.srt/.vtt/.ass) and links it by grouped_id or title.
func (s *Store) UpsertCatalogSubtitle(ctx context.Context, sub CatalogSubtitle) error {
	if s == nil || s.pool == nil || sub.MsgID <= 0 || sub.TGDocID == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO tg_catalog_subtitles (channel_id, msg_id, tg_doc_id, title_id, normalized_name, language, file_name, season, episode, grouped_id)
VALUES ($1, $2, $3, NULLIF($4, 0), $5, $6, $7, $8, $9, $10)
ON CONFLICT (channel_id, msg_id) DO UPDATE
SET normalized_name = EXCLUDED.normalized_name,
    language = EXCLUDED.language,
    file_name = EXCLUDED.file_name,
    season = EXCLUDED.season,
    episode = EXCLUDED.episode,
    grouped_id = CASE WHEN EXCLUDED.grouped_id <> 0 THEN EXCLUDED.grouped_id ELSE tg_catalog_subtitles.grouped_id END`,
		sub.ChannelID, sub.MsgID, sub.TGDocID, sub.TitleID, sub.NormalizedName, sub.Language, sub.FileName, sub.Season, sub.Episode, sub.GroupedID)
	return err
}

// ListSubtitlesForTitle returns external subtitle files associated with titleID via title link, album grouped_id, or normalized name.
func (s *Store) ListSubtitlesForTitle(ctx context.Context, titleID int64, normalizedName string) ([]CatalogSubtitle, error) {
	if s == nil || s.pool == nil || titleID <= 0 {
		return []CatalogSubtitle{}, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT DISTINCT s.channel_id, s.msg_id, s.tg_doc_id, COALESCE(s.title_id, $1), s.normalized_name, s.language, s.file_name, s.season, s.episode, s.grouped_id
FROM tg_catalog_subtitles s
WHERE s.title_id = $1
   OR ($2 <> '' AND s.normalized_name = $2)
   OR (s.grouped_id <> 0 AND EXISTS (SELECT 1 FROM tg_catalog_files f WHERE f.title_id = $1 AND f.channel_id = s.channel_id AND f.grouped_id = s.grouped_id))
ORDER BY s.season ASC, s.episode ASC, s.msg_id ASC`, titleID, normalizedName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CatalogSubtitle, 0, 8)
	for rows.Next() {
		var sub CatalogSubtitle
		if sErr := rows.Scan(&sub.ChannelID, &sub.MsgID, &sub.TGDocID, &sub.TitleID, &sub.NormalizedName, &sub.Language, &sub.FileName, &sub.Season, &sub.Episode, &sub.GroupedID); sErr == nil {
			out = append(out, sub)
		}
	}
	return out, rows.Err()
}

// ListSimilarTitles finds playable titles in AuroraPlay matching TMDB recommendation IDs or overlapping genres.
func (s *Store) ListSimilarTitles(ctx context.Context, excludeTitleID int64, genres string, recTMDBIDs []int64, userKey string, limit int) ([]CatalogTitle, error) {
	if s == nil || s.pool == nil {
		return []CatalogTitle{}, nil
	}
	if limit <= 0 || limit > 20 {
		limit = 10
	}
	primaryGenre := ""
	if parts := strings.Split(genres, ","); len(parts) > 0 {
		primaryGenre = strings.TrimSpace(parts[0])
	}
	rows, err := s.pool.Query(ctx, catalogTitleSummarySQL+`
WHERE t.id <> $2 AND t.active_file_count > 0
  AND (
      (cardinality($3::bigint[]) > 0 AND t.tmdb_id = ANY($3))
      OR ($4 <> '' AND t.genres ILIKE '%' || $4 || '%')
  )
ORDER BY (cardinality($3::bigint[]) > 0 AND t.tmdb_id = ANY($3)) DESC, t.rating DESC, t.updated_at DESC
LIMIT $5`, userKey, excludeTitleID, recTMDBIDs, primaryGenre, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CatalogTitle, 0, limit)
	for rows.Next() {
		if item, sErr := scanCatalogTitleSummary(rows); sErr == nil {
			out = append(out, item)
		}
	}
	return out, rows.Err()
}

// AppUserRecord represents a watch-only mobile app user registered via /api/app/register.
type AppUserRecord struct {
	ID          int64     `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	Disabled    bool      `json:"disabled"`
	CreatedAt   time.Time `json:"created_at"`
	LastLoginAt time.Time `json:"last_login_at"`
}

var (
	ErrAppUserExists   = errors.New("username already registered")
	ErrAppUserDisabled = errors.New("account disabled by administrator")
)

// RegisterAppUser inserts a new watch-only app user and returns its canonical user_key ("user:<username>").
func (s *Store) RegisterAppUser(ctx context.Context, username, displayName, passwordHash string) (string, error) {
	if s == nil || s.pool == nil {
		return "", errors.New("database unavailable")
	}
	uname := strings.ToLower(strings.TrimSpace(username))
	if uname == "" {
		return "", errors.New("username required")
	}
	dname := strings.TrimSpace(displayName)
	if dname == "" {
		dname = uname
	}
	var id int64
	err := s.pool.QueryRow(ctx, `
INSERT INTO tg_app_users (username, display_name, password_hash, disabled, created_at, last_login_at)
VALUES ($1, $2, $3, FALSE, NOW(), NOW())
ON CONFLICT (username) DO NOTHING
RETURNING id`, uname, dname, passwordHash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrAppUserExists
	}
	if err != nil {
		return "", err
	}
	return "user:" + uname, nil
}

// AuthenticateAppUser verifies username/password against tg_app_users using verifyHashFn.
// Returns (userKey, displayName, found, err).
func (s *Store) AuthenticateAppUser(ctx context.Context, username, password string, verifyHashFn func(pw, encoded string) bool) (string, string, bool, error) {
	if s == nil || s.pool == nil {
		return "", "", false, nil
	}
	uname := strings.ToLower(strings.TrimSpace(username))
	if uname == "" {
		return "", "", false, nil
	}
	var displayName, hash string
	var disabled bool
	err := s.pool.QueryRow(ctx, `
SELECT display_name, password_hash, disabled
FROM tg_app_users
WHERE username = $1
LIMIT 1`, uname).Scan(&displayName, &hash, &disabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	if !verifyHashFn(password, hash) {
		return "", "", true, errors.New("invalid password")
	}
	if disabled {
		return "", "", true, ErrAppUserDisabled
	}
	_, _ = s.pool.Exec(ctx, `UPDATE tg_app_users SET last_login_at = NOW() WHERE username = $1`, uname)
	return "user:" + uname, displayName, true, nil
}

// ListAppUsers lists registered mobile app viewer accounts for Admin UI moderation.
func (s *Store) ListAppUsers(ctx context.Context) ([]AppUserRecord, error) {
	if s == nil || s.pool == nil {
		return []AppUserRecord{}, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, username, display_name, disabled, created_at, last_login_at
FROM tg_app_users
ORDER BY created_at DESC
LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AppUserRecord, 0, 16)
	for rows.Next() {
		var u AppUserRecord
		if sErr := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Disabled, &u.CreatedAt, &u.LastLoginAt); sErr == nil {
			out = append(out, u)
		}
	}
	return out, rows.Err()
}

// SetAppUserDisabled toggles a registered mobile viewer's disabled flag.
func (s *Store) SetAppUserDisabled(ctx context.Context, username string, disabled bool) (bool, error) {
	if s == nil || s.pool == nil {
		return false, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE tg_app_users SET disabled = $2 WHERE username = $1`, strings.ToLower(strings.TrimSpace(username)), disabled)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// CatalogPublicStats holds privacy-safe aggregate counts for the AuroraPlay landing page.
type CatalogPublicStats struct {
	Movies       int64 `json:"movies"`
	Series       int64 `json:"series"`
	TotalTitles  int64 `json:"total_titles"`
	IndexedFiles int64 `json:"indexed_files"`
}

// GetCatalogPublicStats returns aggregate active catalog counts (movies, series, indexed files).
func (s *Store) GetCatalogPublicStats(ctx context.Context) (CatalogPublicStats, error) {
	var out CatalogPublicStats
	if s == nil || s.pool == nil {
		return out, nil
	}
	err := s.pool.QueryRow(ctx, `
SELECT
	COALESCE(COUNT(*) FILTER (WHERE active_file_count > 0 AND media_type = 'movie'), 0),
	COALESCE(COUNT(*) FILTER (WHERE active_file_count > 0 AND media_type = 'series'), 0),
	COALESCE(COUNT(*) FILTER (WHERE active_file_count > 0), 0),
	COALESCE(SUM(active_file_count) FILTER (WHERE active_file_count > 0), 0)
FROM tg_catalog_titles`).Scan(&out.Movies, &out.Series, &out.TotalTitles, &out.IndexedFiles)
	return out, err
}

// CatalogPublicUpdate holds safe metadata for one recently indexed catalog title on the public website.
type CatalogPublicUpdate struct {
	Title        string    `json:"title"`
	MediaType    string    `json:"media_type"`
	Year         int       `json:"year"`
	Rating       float64   `json:"rating,omitempty"`
	QualityLabel string    `json:"quality_label,omitempty"`
	PosterURL    string    `json:"poster_url,omitempty"`
	BackdropURL  string    `json:"backdrop_url,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func sanitizePublicTMDBURL(raw string) string {
	u := strings.TrimSpace(raw)
	if strings.HasPrefix(u, "https://image.tmdb.org/") {
		return u
	}
	return ""
}

// GetCatalogRecentUpdates returns the most recently indexed titles (without file IDs or stream tokens).
func (s *Store) GetCatalogRecentUpdates(ctx context.Context, limit int) ([]CatalogPublicUpdate, error) {
	if s == nil || s.pool == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 24 {
		limit = 12
	}
	rows, err := s.pool.Query(ctx, `
SELECT title, media_type, year, rating, best_quality_label, poster_url, backdrop_url, updated_at
FROM tg_catalog_titles
WHERE active_file_count > 0
ORDER BY updated_at DESC, id DESC
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]CatalogPublicUpdate, 0, limit)
	for rows.Next() {
		var u CatalogPublicUpdate
		if sErr := rows.Scan(&u.Title, &u.MediaType, &u.Year, &u.Rating, &u.QualityLabel, &u.PosterURL, &u.BackdropURL, &u.UpdatedAt); sErr == nil {
			u.PosterURL = sanitizePublicTMDBURL(u.PosterURL)
			u.BackdropURL = sanitizePublicTMDBURL(u.BackdropURL)
			out = append(out, u)
		}
	}
	return out, rows.Err()
}

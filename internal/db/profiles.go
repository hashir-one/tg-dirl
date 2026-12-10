package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const maxProfilesPerAccount = 5

// UserProfile represents a Netflix-style viewer profile under an AuroraPlay account.
type UserProfile struct {
	ID           int64     `json:"id"`
	OwnerUserKey string    `json:"owner_user_key"`
	Name         string    `json:"name"`
	AvatarID     string    `json:"avatar_id"`
	HasPIN       bool      `json:"has_pin"`
	IsKids       bool      `json:"is_kids"`
	IsDefault    bool      `json:"is_default"`
	CreatedAt    time.Time `json:"created_at"`
}

// EnsureDefaultProfile guarantees ownerUserKey has at least one primary default profile
// and returns all profiles ordered by default/creation order.
func (s *Store) EnsureDefaultProfile(ctx context.Context, ownerUserKey, defaultName string) ([]UserProfile, error) {
	if s == nil || s.pool == nil || ownerUserKey == "" {
		return []UserProfile{}, nil
	}
	list, err := s.ListProfiles(ctx, ownerUserKey)
	if err != nil {
		return nil, err
	}
	if len(list) > 0 {
		return list, nil
	}

	name := strings.TrimSpace(defaultName)
	if name == "" {
		name = strings.TrimPrefix(strings.TrimPrefix(ownerUserKey, "user:"), "app:")
	}
	if name == "" {
		name = "Main"
	}
	if len(name) > 24 {
		name = name[:24]
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "prof:"+ownerUserKey); err != nil {
		return nil, err
	}
	var cnt int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM tg_user_profiles WHERE owner_user_key = $1`, ownerUserKey).Scan(&cnt); err != nil {
		return nil, err
	}
	if cnt == 0 {
		if _, err := tx.Exec(ctx, `
INSERT INTO tg_user_profiles (owner_user_key, name, avatar_id, pin_hash, is_kids, is_default)
VALUES ($1, $2, 'gold_crown', '', FALSE, TRUE)`, ownerUserKey, name); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.ListProfiles(ctx, ownerUserKey)
}

// ListProfiles lists all viewer profiles belonging to ownerUserKey.
func (s *Store) ListProfiles(ctx context.Context, ownerUserKey string) ([]UserProfile, error) {
	if s == nil || s.pool == nil || ownerUserKey == "" {
		return []UserProfile{}, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, owner_user_key, name, avatar_id, (pin_hash <> ''), is_kids, is_default, created_at
FROM tg_user_profiles
WHERE owner_user_key = $1
ORDER BY is_default DESC, id ASC`, ownerUserKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]UserProfile, 0, maxProfilesPerAccount)
	for rows.Next() {
		var p UserProfile
		if sErr := rows.Scan(&p.ID, &p.OwnerUserKey, &p.Name, &p.AvatarID, &p.HasPIN, &p.IsKids, &p.IsDefault, &p.CreatedAt); sErr == nil {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

// ResolveEffectiveUserKey maps (ownerUserKey, profileID) to an isolated watchlist/progress scope.
// The default profile preserves the base ownerUserKey so existing progress remains intact.
func (s *Store) ResolveEffectiveUserKey(ctx context.Context, ownerUserKey string, profileID int64) (string, bool, error) {
	if s == nil || s.pool == nil || ownerUserKey == "" || profileID <= 0 {
		return ownerUserKey, false, nil
	}
	var isDefault, isKids bool
	err := s.pool.QueryRow(ctx, `
SELECT is_default, is_kids
FROM tg_user_profiles
WHERE id = $1 AND owner_user_key = $2`, profileID, ownerUserKey).Scan(&isDefault, &isKids)
	if errors.Is(err, pgx.ErrNoRows) {
		return ownerUserKey, false, nil
	}
	if err != nil {
		return ownerUserKey, false, err
	}
	if isDefault {
		return ownerUserKey, isKids, nil
	}
	return fmt.Sprintf("%s#p%d", ownerUserKey, profileID), isKids, nil
}

// CreateProfile creates an additional profile (up to maxProfilesPerAccount) for ownerUserKey.
func (s *Store) CreateProfile(ctx context.Context, ownerUserKey, name, avatarID, pinHash string, isKids bool) (UserProfile, error) {
	var p UserProfile
	if s == nil || s.pool == nil {
		return p, errors.New("database unavailable")
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 24 {
		return p, errors.New("profile name must be 1-24 characters")
	}
	avatarID = strings.TrimSpace(avatarID)
	if avatarID == "" {
		avatarID = "amber_star"
	}

	if _, err := s.EnsureDefaultProfile(ctx, ownerUserKey, ""); err != nil {
		return p, err
	}

	var cnt int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM tg_user_profiles WHERE owner_user_key = $1`, ownerUserKey).Scan(&cnt); err != nil {
		return p, err
	}
	if cnt >= maxProfilesPerAccount {
		return p, fmt.Errorf("maximum of %d profiles reached", maxProfilesPerAccount)
	}

	err := s.pool.QueryRow(ctx, `
INSERT INTO tg_user_profiles (owner_user_key, name, avatar_id, pin_hash, is_kids, is_default)
VALUES ($1, $2, $3, $4, $5, FALSE)
RETURNING id, owner_user_key, name, avatar_id, (pin_hash <> ''), is_kids, is_default, created_at`,
		ownerUserKey, name, avatarID, pinHash, isKids,
	).Scan(&p.ID, &p.OwnerUserKey, &p.Name, &p.AvatarID, &p.HasPIN, &p.IsKids, &p.IsDefault, &p.CreatedAt)
	return p, err
}

// UpdateProfile updates name, avatar, PIN, or Kids mode for an owned profile.
func (s *Store) UpdateProfile(ctx context.Context, ownerUserKey string, profileID int64, name, avatarID, pinHash *string, clearPIN bool, isKids *bool) (UserProfile, error) {
	var p UserProfile
	if s == nil || s.pool == nil || profileID <= 0 {
		return p, errors.New("invalid profile")
	}
	cur, err := s.getProfileByID(ctx, ownerUserKey, profileID)
	if err != nil {
		return p, err
	}
	nextName := cur.Name
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if trimmed == "" || len(trimmed) > 24 {
			return p, errors.New("profile name must be 1-24 characters")
		}
		nextName = trimmed
	}
	nextAvatar := cur.AvatarID
	if avatarID != nil && strings.TrimSpace(*avatarID) != "" {
		nextAvatar = strings.TrimSpace(*avatarID)
	}
	nextKids := cur.IsKids
	if isKids != nil && !cur.IsDefault {
		nextKids = *isKids
	}

	updatePIN := false
	nextPINHash := ""
	if clearPIN {
		updatePIN = true
		nextPINHash = ""
	} else if pinHash != nil {
		updatePIN = true
		nextPINHash = *pinHash
	}

	err = s.pool.QueryRow(ctx, `
UPDATE tg_user_profiles
SET name = $3,
    avatar_id = $4,
    is_kids = $5,
    pin_hash = CASE WHEN $6 THEN $7 ELSE pin_hash END
WHERE id = $1 AND owner_user_key = $2
RETURNING id, owner_user_key, name, avatar_id, (pin_hash <> ''), is_kids, is_default, created_at`,
		profileID, ownerUserKey, nextName, nextAvatar, nextKids, updatePIN, nextPINHash,
	).Scan(&p.ID, &p.OwnerUserKey, &p.Name, &p.AvatarID, &p.HasPIN, &p.IsKids, &p.IsDefault, &p.CreatedAt)
	return p, err
}

func (s *Store) getProfileByID(ctx context.Context, ownerUserKey string, profileID int64) (UserProfile, error) {
	var p UserProfile
	err := s.pool.QueryRow(ctx, `
SELECT id, owner_user_key, name, avatar_id, (pin_hash <> ''), is_kids, is_default, created_at
FROM tg_user_profiles
WHERE id = $1 AND owner_user_key = $2`, profileID, ownerUserKey,
	).Scan(&p.ID, &p.OwnerUserKey, &p.Name, &p.AvatarID, &p.HasPIN, &p.IsKids, &p.IsDefault, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, errors.New("profile not found")
	}
	return p, err
}

// DeleteProfile removes a non-default profile and any progress/watchlist scoped to it.
func (s *Store) DeleteProfile(ctx context.Context, ownerUserKey string, profileID int64) error {
	if s == nil || s.pool == nil || profileID <= 0 {
		return errors.New("invalid profile")
	}
	var isDefault bool
	err := s.pool.QueryRow(ctx, `SELECT is_default FROM tg_user_profiles WHERE id = $1 AND owner_user_key = $2`, profileID, ownerUserKey).Scan(&isDefault)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("profile not found")
	}
	if err != nil {
		return err
	}
	if isDefault {
		return errors.New("cannot delete primary default profile")
	}
	scopedKey := fmt.Sprintf("%s#p%d", ownerUserKey, profileID)
	_, _ = s.pool.Exec(ctx, `DELETE FROM tg_watch_progress WHERE user_key = $1`, scopedKey)
	_, _ = s.pool.Exec(ctx, `DELETE FROM tg_episode_progress WHERE user_key = $1`, scopedKey)
	_, _ = s.pool.Exec(ctx, `DELETE FROM tg_user_watchlist WHERE user_key = $1`, scopedKey)
	_, err = s.pool.Exec(ctx, `DELETE FROM tg_user_profiles WHERE id = $1 AND owner_user_key = $2`, profileID, ownerUserKey)
	return err
}

// VerifyProfilePIN checks a 4-digit PIN lock on profileID (returns true if profile has no PIN or PIN matches).
func (s *Store) VerifyProfilePIN(ctx context.Context, ownerUserKey string, profileID int64, pin string, verifyFn func(pw, encoded string) bool) (bool, error) {
	if s == nil || s.pool == nil || profileID <= 0 {
		return false, errors.New("invalid profile")
	}
	var pinHash string
	err := s.pool.QueryRow(ctx, `SELECT pin_hash FROM tg_user_profiles WHERE id = $1 AND owner_user_key = $2`, profileID, ownerUserKey).Scan(&pinHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, errors.New("profile not found")
	}
	if err != nil {
		return false, err
	}
	if pinHash == "" {
		return true, nil
	}
	return verifyFn(pin, pinHash), nil
}

// SetAppUserPassword updates password_hash for a registered app-only viewer account.
func (s *Store) SetAppUserPassword(ctx context.Context, ownerUserKey, newHash string) error {
	if s == nil || s.pool == nil {
		return errors.New("database unavailable")
	}
	if !strings.HasPrefix(ownerUserKey, "user:") {
		return errors.New("password changes inside the app are only available for registered viewer accounts; use Admin Panel for admin password")
	}
	uname := strings.TrimPrefix(ownerUserKey, "user:")
	tag, err := s.pool.Exec(ctx, `UPDATE tg_app_users SET password_hash = $2 WHERE username = $1`, uname, newHash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("account not found")
	}
	return nil
}

// SetWatchlist adds or removes titleID from userKey's My List.
func (s *Store) SetWatchlist(ctx context.Context, userKey string, titleID int64, add bool) error {
	if s == nil || s.pool == nil || userKey == "" || titleID <= 0 {
		return nil
	}
	if add {
		_, err := s.pool.Exec(ctx, `
INSERT INTO tg_user_watchlist (user_key, title_id, created_at)
VALUES ($1, $2, NOW())
ON CONFLICT (user_key, title_id) DO NOTHING`, userKey, titleID)
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM tg_user_watchlist WHERE user_key = $1 AND title_id = $2`, userKey, titleID)
	return err
}

// DeleteWatchProgress clears a title from Continue Watching.
func (s *Store) DeleteWatchProgress(ctx context.Context, userKey string, titleID int64) error {
	if s == nil || s.pool == nil || userKey == "" || titleID <= 0 {
		return nil
	}
	_, _ = s.pool.Exec(ctx, `DELETE FROM tg_episode_progress WHERE user_key = $1 AND title_id = $2`, userKey, titleID)
	_, err := s.pool.Exec(ctx, `DELETE FROM tg_watch_progress WHERE user_key = $1 AND title_id = $2`, userKey, titleID)
	return err
}

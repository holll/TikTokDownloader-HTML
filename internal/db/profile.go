package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"TikTokDownloader-HTML/internal/models"
)

// SaveUserProfile stores only the typed profile fields in the scan transaction.
func SaveUserProfile(ctx context.Context, tx *sql.Tx, profile *models.UserProfile) error {
	data, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO user_profiles (uid, data) VALUES (?, ?)
		ON CONFLICT(uid) DO UPDATE SET data = excluded.data`, profile.UID, string(data))
	return err
}

// DeleteUserProfile removes a missing or invalid sidecar from the index.
func DeleteUserProfile(ctx context.Context, tx *sql.Tx, uid string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM user_profiles WHERE uid = ?`, uid)
	return err
}

const userProfileQuery = `SELECT data FROM user_profiles WHERE uid = ?`

// GetUserProfileContext returns nil for legacy archives without a profile.
func GetUserProfileContext(ctx context.Context, uid string) (*models.UserProfile, error) {
	return scanUserProfile(DB.QueryRowContext(ctx, userProfileQuery, uid))
}

func scanUserProfile(row *sql.Row) (*models.UserProfile, error) {
	var data string
	err := row.Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var profile models.UserProfile
	if err := json.Unmarshal([]byte(data), &profile); err != nil {
		return nil, err
	}
	return &profile, nil
}

// loadAvatarURLs only enriches the selected feed rows, not the sampling candidates.
func loadAvatarURLs(ctx context.Context, tx *sql.Tx, metas []postMeta) (map[string]string, error) {
	avatars := make(map[string]string, len(metas))
	args := make([]any, 0, len(metas))
	for _, post := range metas {
		if _, ok := avatars[post.UID]; !ok {
			avatars[post.UID] = ""
			args = append(args, post.UID)
		}
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rows, err := tx.QueryContext(ctx, `SELECT uid, json_extract(data, '$.avatar_url') FROM user_profiles WHERE uid IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uid string
		var avatar sql.NullString
		if err := rows.Scan(&uid, &avatar); err != nil {
			return nil, err
		}
		avatars[uid] = avatar.String
	}
	return avatars, rows.Err()
}

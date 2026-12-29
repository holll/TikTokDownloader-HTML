package db

import (
	"context"
	"database/sql"
)

// ScanState describes the index already committed for one user. Version is
// bumped when filename parsing or grouping rules change.
type ScanState struct {
	UID, Nickname, DirName, DirPath string
	DirMtimeNS                      int64
	Version, PostsCount, MediaFiles int
	ProfileRetry                    bool
}

// LoadScanStates includes legacy users without a scan marker. Those users must
// be rebuilt if still on disk or deleted if no longer present.
func LoadScanStates(ctx context.Context, d *sql.DB) (map[string]ScanState, error) {
	rows, err := d.QueryContext(ctx, `
		SELECT u.uid, u.nickname, u.dir_name, u.dir_path,
		       COALESCE(s.dir_mtime_ns, 0), COALESCE(s.version, 0),
		       COALESCE(s.posts_count, 0), COALESCE(s.media_files, 0), COALESCE(s.profile_retry, 0)
		FROM users u LEFT JOIN scan_index_state s ON s.uid = u.uid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make(map[string]ScanState)
	for rows.Next() {
		var s ScanState
		if err := rows.Scan(&s.UID, &s.Nickname, &s.DirName, &s.DirPath, &s.DirMtimeNS, &s.Version, &s.PostsCount, &s.MediaFiles, &s.ProfileRetry); err != nil {
			return nil, err
		}
		states[s.UID] = s
	}
	return states, rows.Err()
}

// SaveScanState records the metadata in the same transaction as the index.
func SaveScanState(ctx context.Context, tx *sql.Tx, s ScanState) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO scan_index_state (uid, dir_mtime_ns, version, posts_count, media_files, profile_retry)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(uid) DO UPDATE SET
			dir_mtime_ns = excluded.dir_mtime_ns, version = excluded.version,
			posts_count = excluded.posts_count, media_files = excluded.media_files,
			profile_retry = excluded.profile_retry`, s.UID, s.DirMtimeNS, s.Version, s.PostsCount, s.MediaFiles, s.ProfileRetry)
	return err
}

// DeleteIndexedUser deletes one user's index, child rows first to support
// existing databases whose posts and media foreign keys do not cascade.
func DeleteIndexedUser(ctx context.Context, tx *sql.Tx, uid string) error {
	if err := DeleteIndexedPosts(ctx, tx, uid); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM users WHERE uid = ?", uid)
	return err
}

// DeleteIndexedPosts clears posts and media without cascading to the profile.
func DeleteIndexedPosts(ctx context.Context, tx *sql.Tx, uid string) error {
	for _, query := range []string{
		"DELETE FROM media WHERE post_id IN (SELECT id FROM posts WHERE uid = ?)",
		"DELETE FROM posts WHERE uid = ?",
	} {
		if _, err := tx.ExecContext(ctx, query, uid); err != nil {
			return err
		}
	}
	return nil
}

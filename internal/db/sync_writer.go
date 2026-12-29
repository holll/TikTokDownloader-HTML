package db

import (
	"context"
	"database/sql"

	"TikTokDownloader-HTML/internal/models"
)

// SyncWriter reuses prepared inserts while rebuilding changed user indexes.
// Post inserts retain their LastInsertId contract for the associated media rows.
type SyncWriter struct {
	tx          *sql.Tx
	replaceUser *sql.Stmt
	insertPost  *sql.Stmt
	insertMedia *sql.Stmt
}

// NewSyncWriter prepares the sync write statements inside tx. On failure no
// statement is left open and the caller is expected to roll back tx.
func NewSyncWriter(ctx context.Context, tx *sql.Tx) (*SyncWriter, error) {
	w := &SyncWriter{tx: tx}
	prepares := []struct {
		dst   **sql.Stmt
		query string
	}{
		{&w.replaceUser, `
			INSERT INTO users (uid, nickname, dir_name, dir_path)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(uid) DO UPDATE SET nickname = excluded.nickname,
				dir_name = excluded.dir_name, dir_path = excluded.dir_path
		`},
		{&w.insertPost, `
			INSERT INTO posts (uid, aweme_id, create_time, create_time_display,
			                   desc, media_type, media_type_cn)
			VALUES (?, ?, ?, ?, ?, ?, ?)
		`},
		{&w.insertMedia, `
			INSERT INTO media (post_id, type, filename, part)
			VALUES (?, ?, ?, ?)
		`},
	}
	for _, p := range prepares {
		stmt, err := tx.PrepareContext(ctx, p.query)
		if err != nil {
			_ = w.Close()
			return nil, err
		}
		*p.dst = stmt
	}
	return w, nil
}

// Close releases all prepared statements. It is safe to call more than once;
// Commit and Rollback also release the statements owned by the transaction.
func (w *SyncWriter) Close() error {
	var firstErr error
	for _, stmt := range []*sql.Stmt{w.replaceUser, w.insertPost, w.insertMedia} {
		if stmt == nil {
			continue
		}
		if err := stmt.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ReplaceUser upserts a user row using the prepared statement.
func (w *SyncWriter) ReplaceUser(ctx context.Context, uid, nickname, dirName, dirPath string) error {
	_, err := w.replaceUser.ExecContext(ctx, uid, nickname, dirName, dirPath)
	return err
}

// InsertPost inserts a post row and returns its generated id.
func (w *SyncWriter) InsertPost(ctx context.Context, uid string, p *models.Post) (int64, error) {
	res, err := w.insertPost.ExecContext(ctx, uid, p.AwemeID, p.CreateTime, p.CreateTimeDisplay,
		p.Desc, p.MediaType, p.MediaTypeCN)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// InsertMedia inserts a media row using the prepared statement.
func (w *SyncWriter) InsertMedia(ctx context.Context, postID int64, m *models.Media) error {
	_, err := w.insertMedia.ExecContext(ctx, postID, m.Type, m.Filename, m.Part)
	return err
}

// LogScan records totals even when there are no changed index rows.
func LogScan(ctx context.Context, tx *sql.Tx, usersCount, postsCount int) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO sync_log (scanned_at, users_count, posts_count)
		VALUES (datetime('now'), ?, ?)`, usersCount, postsCount)
	return err
}

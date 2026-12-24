package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"TikTokDownloader-HTML/internal/models"
)

var DB *sql.DB

// ErrInvalidPagination is returned when offset or limit is negative.
var ErrInvalidPagination = errors.New("invalid pagination")

// Open opens (or creates) the SQLite database at dbPath and runs migrations.
// The caller owns the returned *sql.DB and must close it.
func Open(dbPath string) (*sql.DB, error) {
	dsn, err := sqliteURI(dbPath)
	if err != nil {
		return nil, fmt.Errorf("build sqlite uri: %w", err)
	}

	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	d.SetMaxOpenConns(10) // WAL mode supports concurrent reads
	d.SetMaxIdleConns(5)

	if err := migrate(d); err != nil {
		_ = d.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return d, nil
}

// Init opens (or creates) the SQLite database at dbPath, runs migrations and
// stores the handle in the package-level DB.
func Init(dbPath string) error {
	d, err := Open(dbPath)
	if err != nil {
		return err
	}
	if DB != nil {
		_ = DB.Close()
	}
	DB = d
	return nil
}

// Close shuts down the database connection.
func Close() {
	if DB != nil {
		_ = DB.Close()
		DB = nil
	}
}

// sqliteURI builds a modernc.org/sqlite "file:" URI for dbPath.
//
// Paths are converted to absolute, slash-separated form and percent-encoded so
// that file names containing spaces, '#', '?', '%' or a Windows drive letter
// are passed as a literal path. Pragmas are supplied through the driver's
// supported "_pragma" query parameters and are applied to every new connection.
func sqliteURI(dbPath string) (string, error) {
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		return "", err
	}
	p := filepath.ToSlash(abs)
	// SQLite expects an absolute URI path. On Windows a volume path is
	// "C:/...", so prefix the leading slash required by "file:///C:/...".
	if runtime.GOOS == "windows" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	} else if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}

	u := &url.URL{Scheme: "file", Path: p}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	// Serialise write transactions (including schema migration) with
	// BEGIN IMMEDIATE so concurrent Open calls do not race on DDL.
	q.Add("_txlock", "immediate")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ── Migrations ────────────────────────────────────────────────

const (
	// migrationTimeout bounds how long Open may keep retrying a migration
	// that keeps losing SQLite lock races. The per-attempt busy handler still
	// waits up to the DSN's busy_timeout(5000) before returning SQLITE_BUSY.
	migrationTimeout        = 30 * time.Second
	migrationMaxAttempts    = 8
	migrationInitialBackoff = 10 * time.Millisecond
	migrationMaxBackoff     = 500 * time.Millisecond
)

// migrate runs the schema migration with a bounded retry budget.
func migrate(d *sql.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), migrationTimeout)
	defer cancel()
	return migrateContext(ctx, d)
}

// migrateContext retries the whole migration transaction when SQLite reports
// BUSY/LOCKED. Concurrent first-open or legacy-schema upgrades can fail before
// the busy handler can help (for example while a new connection applies its
// journal_mode pragma or when a lock attempt races another writer). Each
// attempt uses its own BEGIN IMMEDIATE transaction and is rolled back before
// the next attempt, so DDL and legacy backfills are never partially applied or
// applied twice. Non-transient errors are returned immediately.
func migrateContext(ctx context.Context, d *sql.DB) error {
	backoff := migrationInitialBackoff
	var lastErr error
	for attempt := 1; attempt <= migrationMaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("migration canceled: %w", err)
		}
		err := migrateTx(ctx, d)
		if err == nil {
			return nil
		}
		lastErr = err
		if !isSQLiteBusy(err) || attempt == migrationMaxAttempts {
			break
		}

		// Wait before retrying the entire transaction. Respect context
		// cancellation/deadline while waiting so shutdown is not blocked.
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("migration interrupted while waiting to retry: %w (last error: %v)", ctx.Err(), lastErr)
		case <-timer.C:
		}
		backoff *= 2
		if backoff > migrationMaxBackoff {
			backoff = migrationMaxBackoff
		}
	}
	if lastErr != nil && isSQLiteBusy(lastErr) && ctx.Err() != nil {
		return fmt.Errorf("migration canceled after retries: %w (last error: %v)", ctx.Err(), lastErr)
	}
	return lastErr
}

// isSQLiteBusy reports whether err is a transient SQLite lock conflict.
// Extended result codes share the low 8-bit primary code.
func isSQLiteBusy(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	code := sqliteErr.Code() & 0xff
	return code == sqlite3.SQLITE_BUSY || code == sqlite3.SQLITE_LOCKED
}

// migrateTx applies the schema migration in one immediate transaction. Any
// error rolls the transaction back before returning, leaving the schema and
// legacy rows untouched for a later retry.
func migrateTx(ctx context.Context, d *sql.DB) error {
	ddl := `
	CREATE TABLE IF NOT EXISTS users (
		uid      TEXT PRIMARY KEY,
		nickname TEXT NOT NULL,
		dir_name TEXT NOT NULL DEFAULT '',
		dir_path TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS posts (
		id                 INTEGER PRIMARY KEY AUTOINCREMENT,
		uid                TEXT    NOT NULL,
		aweme_id           TEXT    NOT NULL,
		create_time        TEXT    NOT NULL,
		create_time_display TEXT   NOT NULL,
		desc               TEXT    DEFAULT '',
		media_type         TEXT    NOT NULL,
		media_type_cn      TEXT    NOT NULL,
		FOREIGN KEY (uid) REFERENCES users(uid)
	);

	CREATE TABLE IF NOT EXISTS media (
		id       INTEGER PRIMARY KEY AUTOINCREMENT,
		post_id  INTEGER NOT NULL,
		type     TEXT    NOT NULL,
		filename TEXT    NOT NULL,
		part     INTEGER DEFAULT 1,
		FOREIGN KEY (post_id) REFERENCES posts(id)
	);

	CREATE INDEX IF NOT EXISTS idx_posts_uid          ON posts(uid);
	CREATE INDEX IF NOT EXISTS idx_posts_time         ON posts(uid, create_time DESC);
	CREATE INDEX IF NOT EXISTS idx_posts_create_time  ON posts(create_time DESC);
	CREATE INDEX IF NOT EXISTS idx_media_post_id      ON media(post_id);

	CREATE TABLE IF NOT EXISTS sync_log (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		scanned_at  TEXT    NOT NULL,
		users_count INTEGER,
		posts_count INTEGER
	);
	`
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}

	hasDirName, err := tableHasColumn(ctx, tx, "users", "dir_name")
	if err != nil {
		return fmt.Errorf("inspect users schema: %w", err)
	}
	if !hasDirName {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE users ADD COLUMN dir_name TEXT NOT NULL DEFAULT ''"); err != nil {
			return fmt.Errorf("add users.dir_name: %w", err)
		}
		if err := backfillUserDirName(ctx, tx); err != nil {
			return fmt.Errorf("backfill users.dir_name: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}
	return nil
}

// tableHasColumn inspects PRAGMA table_info for the given table.
func tableHasColumn(ctx context.Context, tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid     int
			name    string
			typ     string
			notnull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if strings.EqualFold(name, column) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// dirBaseName returns the final component of a stored directory path using
// both Unix and Windows separators, without requiring the path to exist.
func dirBaseName(p string) string {
	p = strings.TrimRight(p, `/\`)
	if p == "" {
		return ""
	}
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		p = p[i+1:]
	}
	return p
}

// backfillUserDirName populates the newly added dir_name column from legacy
// dir_path values. Only basename values are copied; ServeMedia still validates
// that dir_name matches the requested UID and the user-directory format.
func backfillUserDirName(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT uid, dir_path FROM users WHERE dir_name = ''")
	if err != nil {
		return err
	}
	type userPath struct {
		uid     string
		dirPath string
	}
	var pending []userPath
	for rows.Next() {
		var u userPath
		if err := rows.Scan(&u.uid, &u.dirPath); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, u)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, u := range pending {
		if _, err := tx.ExecContext(ctx, "UPDATE users SET dir_name = ? WHERE uid = ?", dirBaseName(u.dirPath), u.uid); err != nil {
			return err
		}
	}
	return nil
}

// ── Read-only snapshot helpers ────────────────────────────────

// withReadTx runs fn inside a read-only transaction so that counts, pages and
// media for one response are taken from the same database snapshot.
func withReadTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func validatePagination(offset, limit int) error {
	if offset < 0 || limit < 0 {
		return fmt.Errorf("%w: offset=%d limit=%d", ErrInvalidPagination, offset, limit)
	}
	return nil
}

func mediaURL(uid, filename string) string {
	return "/media/" + url.PathEscape(uid) + "/" + url.PathEscape(filename)
}

// fetchMedia loads media for all postIDs in a single batched query, ordered by
// post_id then part and row id so repeated pages are deterministic. The add
// callback receives every row; it must not assume the post exists in a page.
func fetchMedia(ctx context.Context, tx *sql.Tx, postIDs []int64, add func(postID int64, m models.Media)) error {
	if len(postIDs) == 0 {
		return nil
	}
	placeholders := make([]string, len(postIDs))
	args := make([]interface{}, len(postIDs))
	for i, id := range postIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := "SELECT post_id, type, filename, part FROM media WHERE post_id IN (" +
		strings.Join(placeholders, ",") + ") ORDER BY post_id, part, id"
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var postID int64
		var m models.Media
		if err := rows.Scan(&postID, &m.Type, &m.Filename, &m.Part); err != nil {
			return err
		}
		add(postID, m)
	}
	return rows.Err()
}

// ── Query helpers ─────────────────────────────────────────────

// ListUsers returns all users with post counts and first thumbnails.
// Uses a single joined subquery with ROW_NUMBER() to avoid N+1 per-user lookups.
func ListUsers() ([]models.UserSummary, error) {
	return ListUsersContext(context.Background())
}

// ListUsersContext is the context-aware variant of ListUsers.
func ListUsersContext(ctx context.Context) ([]models.UserSummary, error) {
	const query = `
	SELECT
		u.uid,
		u.nickname,
		COUNT(p.id) AS post_count,
		t.first_thumb
	FROM users u
	LEFT JOIN posts p ON p.uid = u.uid
	LEFT JOIN (
		SELECT uid, filename AS first_thumb
		FROM (
			SELECT p2.uid, m.filename,
				ROW_NUMBER() OVER (
					PARTITION BY p2.uid
					ORDER BY p2.create_time DESC, p2.id DESC, m.part ASC, m.id ASC
				) AS rn
			FROM posts p2
			JOIN media m ON m.post_id = p2.id
			WHERE m.type = 'image'
		)
		WHERE rn = 1
	) t ON t.uid = u.uid
	GROUP BY u.uid
	ORDER BY u.nickname, u.uid
	`
	var out []models.UserSummary
	err := withReadTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s models.UserSummary
			var thumb sql.NullString
			if err := rows.Scan(&s.UID, &s.Nickname, &s.PostCount, &thumb); err != nil {
				return err
			}
			if thumb.Valid && thumb.String != "" {
				s.FirstThumb = mediaURL(s.UID, thumb.String)
			}
			out = append(out, s)
		}
		return rows.Err()
	})
	return out, err
}

// GetUserPosts returns a paginated slice of posts for the given uid.
// orderAsc=false (default): newest first; orderAsc=true: oldest first.
func GetUserPosts(uid string, offset, limit int, orderAsc bool) (nickname string, posts []models.Post, total int, err error) {
	return GetUserPostsContext(context.Background(), uid, offset, limit, orderAsc)
}

// GetUserPostsContext is the context-aware variant of GetUserPosts.
func GetUserPostsContext(ctx context.Context, uid string, offset, limit int, orderAsc bool) (nickname string, posts []models.Post, total int, err error) {
	if err := validatePagination(offset, limit); err != nil {
		return "", nil, 0, err
	}

	orderDir := "DESC"
	if orderAsc {
		orderDir = "ASC"
	}

	err = withReadTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM posts WHERE uid = ?", uid).Scan(&total); err != nil {
			return err
		}

		// Fetch nickname (fallback to uid).
		var nick sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT nickname FROM users WHERE uid = ?", uid).Scan(&nick); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		nickname = nick.String
		if nickname == "" {
			nickname = uid
		}

		rows, err := tx.QueryContext(ctx, `
			SELECT id, aweme_id, create_time, create_time_display,
			       desc, media_type, media_type_cn
			FROM posts
			WHERE uid = ?
			ORDER BY create_time `+orderDir+`, id `+orderDir+`
			LIMIT ? OFFSET ?
		`, uid, limit, offset)
		if err != nil {
			return err
		}
		defer rows.Close()

		var postIDs []int64
		postMap := make(map[int64]*models.Post)
		for rows.Next() {
			var p models.Post
			var postID int64
			if err := rows.Scan(&postID, &p.AwemeID, &p.CreateTime,
				&p.CreateTimeDisplay, &p.Desc, &p.MediaType, &p.MediaTypeCN); err != nil {
				return err
			}
			p.Media = make([]models.Media, 0)
			postIDs = append(postIDs, postID)
			postMap[postID] = &p
		}
		if err := rows.Err(); err != nil {
			return err
		}

		if len(postIDs) == 0 {
			return nil
		}

		if err := fetchMedia(ctx, tx, postIDs, func(postID int64, m models.Media) {
			p, ok := postMap[postID]
			if !ok {
				return
			}
			m.URL = mediaURL(uid, m.Filename)
			p.Media = append(p.Media, m)
		}); err != nil {
			return err
		}

		posts = make([]models.Post, 0, len(postIDs))
		for _, pid := range postIDs {
			p := postMap[pid]
			p.MediaCount = len(p.Media)
			posts = append(posts, *p)
		}
		return nil
	})
	if err != nil {
		return "", nil, 0, err
	}
	return nickname, posts, total, nil
}

// ── Cross-user query helpers ──────────────────────────────────

// postMeta holds post row data before media enrichment.
type postMeta struct {
	PostID            int64
	UID               string
	Nickname          string
	AwemeID           string
	CreateTime        string
	CreateTimeDisplay string
	Desc              string
	MediaType         string
	MediaTypeCN       string
}

// fetchPostsCore scans post rows (including uid + nickname) into postMeta structs.
func fetchPostsCore(ctx context.Context, tx *sql.Tx, query string, args ...interface{}) ([]postMeta, error) {
	var metas []postMeta
	// Ensure exactly the right column count for scan
	scanQuery := `SELECT p.id, p.uid, u.nickname, p.aweme_id, p.create_time,
		p.create_time_display, p.desc, p.media_type, p.media_type_cn
		` + query

	rows, err := tx.QueryContext(ctx, scanQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var pm postMeta
		var nickname sql.NullString
		if err := rows.Scan(&pm.PostID, &pm.UID, &nickname,
			&pm.AwemeID, &pm.CreateTime, &pm.CreateTimeDisplay,
			&pm.Desc, &pm.MediaType, &pm.MediaTypeCN); err != nil {
			return nil, err
		}
		pm.Nickname = nickname.String
		if pm.Nickname == "" {
			pm.Nickname = pm.UID
		}
		metas = append(metas, pm)
	}
	return metas, rows.Err()
}

// metasToPosts converts postMeta slice to Post slice with a single batched
// media query, preserving the original order of metas in the output.
func metasToPosts(ctx context.Context, tx *sql.Tx, metas []postMeta) ([]models.Post, error) {
	if len(metas) == 0 {
		return nil, nil
	}

	posts := make([]*models.Post, 0, len(metas))
	postMap := make(map[int64]*models.Post, len(metas))
	postIDs := make([]int64, 0, len(metas))
	for _, pm := range metas {
		p := &models.Post{
			AwemeID:           pm.AwemeID,
			CreateTime:        pm.CreateTime,
			CreateTimeDisplay: pm.CreateTimeDisplay,
			Desc:              pm.Desc,
			MediaType:         pm.MediaType,
			MediaTypeCN:       pm.MediaTypeCN,
			UID:               pm.UID,
			Nickname:          pm.Nickname,
			Media:             make([]models.Media, 0),
		}
		posts = append(posts, p)
		postMap[pm.PostID] = p
		postIDs = append(postIDs, pm.PostID)
	}

	if err := fetchMedia(ctx, tx, postIDs, func(postID int64, m models.Media) {
		p, ok := postMap[postID]
		if !ok {
			return
		}
		m.URL = mediaURL(p.UID, m.Filename)
		p.Media = append(p.Media, m)
	}); err != nil {
		return nil, err
	}

	out := make([]models.Post, 0, len(posts))
	for _, p := range posts {
		p.MediaCount = len(p.Media)
		out = append(out, *p)
	}
	return out, nil
}

// GetTimelinePosts returns all posts from all users, ordered by create_time DESC.
func GetTimelinePosts(offset, limit int) ([]models.Post, int, error) {
	return GetTimelinePostsContext(context.Background(), offset, limit)
}

// GetTimelinePostsContext is the context-aware variant of GetTimelinePosts.
func GetTimelinePostsContext(ctx context.Context, offset, limit int) ([]models.Post, int, error) {
	if err := validatePagination(offset, limit); err != nil {
		return nil, 0, err
	}

	var total int
	var posts []models.Post
	err := withReadTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM posts").Scan(&total); err != nil {
			return err
		}
		query := `FROM posts p
			JOIN users u ON u.uid = p.uid
			ORDER BY p.create_time DESC, p.id DESC
			LIMIT ? OFFSET ?`
		metas, err := fetchPostsCore(ctx, tx, query, limit, offset)
		if err != nil {
			return err
		}
		posts, err = metasToPosts(ctx, tx, metas)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return posts, total, nil
}

// GetRandomPosts returns a random selection of posts from all users.
func GetRandomPosts(limit int) ([]models.Post, int, error) {
	return GetRandomPostsContext(context.Background(), limit)
}

// GetRandomPostsContext is the context-aware variant of GetRandomPosts.
func GetRandomPostsContext(ctx context.Context, limit int) ([]models.Post, int, error) {
	if err := validatePagination(0, limit); err != nil {
		return nil, 0, err
	}

	var total int
	var posts []models.Post
	err := withReadTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM posts").Scan(&total); err != nil {
			return err
		}
		query := `FROM posts p
			JOIN users u ON u.uid = p.uid
			ORDER BY RANDOM()
			LIMIT ?`
		metas, err := fetchPostsCore(ctx, tx, query, limit)
		if err != nil {
			return err
		}
		posts, err = metasToPosts(ctx, tx, metas)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return posts, total, nil
}

// ── Write helpers (used by sync) ──────────────────────────────

// ReplaceUser upserts a user row.
func ReplaceUser(tx *sql.Tx, uid, nickname, dirName, dirPath string) error {
	_, err := tx.Exec(`
		INSERT OR REPLACE INTO users (uid, nickname, dir_name, dir_path)
		VALUES (?, ?, ?, ?)
	`, uid, nickname, dirName, dirPath)
	return err
}

// InsertPost inserts a post row and returns its generated id.
func InsertPost(tx *sql.Tx, uid string, p *models.Post) (int64, error) {
	res, err := tx.Exec(`
		INSERT INTO posts (uid, aweme_id, create_time, create_time_display,
		                   desc, media_type, media_type_cn)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, uid, p.AwemeID, p.CreateTime, p.CreateTimeDisplay,
		p.Desc, p.MediaType, p.MediaTypeCN)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// InsertMedia inserts a media row.
func InsertMedia(tx *sql.Tx, postID int64, m *models.Media) error {
	_, err := tx.Exec(`
		INSERT INTO media (post_id, type, filename, part)
		VALUES (?, ?, ?, ?)
	`, postID, m.Type, m.Filename, m.Part)
	return err
}

// ClearAll removes all rows from users/posts/media (used before re-sync).
func ClearAll(tx *sql.Tx) error {
	for _, t := range []string{"media", "posts", "users"} {
		if _, err := tx.Exec("DELETE FROM " + t); err != nil {
			return err
		}
	}
	return nil
}

// LogSync records a sync event.
func LogSync(tx *sql.Tx, usersCount, postsCount int) error {
	_, err := tx.Exec(`
		INSERT INTO sync_log (scanned_at, users_count, posts_count)
		VALUES (datetime('now'), ?, ?)
	`, usersCount, postsCount)
	return err
}

// GetDateIndex returns per-date post counts and cumulative offsets for a user.
// orderAsc=false (default): newest-first offset; orderAsc=true: oldest-first offset.
func GetDateIndex(uid string, orderAsc bool) ([]models.DateIndexItem, error) {
	return GetDateIndexContext(context.Background(), uid, orderAsc)
}

// GetDateIndexContext is the context-aware variant of GetDateIndex.
func GetDateIndexContext(ctx context.Context, uid string, orderAsc bool) ([]models.DateIndexItem, error) {
	orderDir := "DESC"
	if orderAsc {
		orderDir = "ASC"
	}

	query := `
	SELECT
	  d.date,
	  d.cnt,
	  COALESCE(SUM(d.cnt) OVER (
	    ORDER BY d.date ` + orderDir + `
	    ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING
	  ), 0) AS offset
	FROM (
	  SELECT substr(create_time, 1, 10) AS date, COUNT(*) AS cnt
	  FROM posts WHERE uid = ?
	  GROUP BY date
	) d
	ORDER BY d.date ` + orderDir
	var items []models.DateIndexItem
	err := withReadTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, uid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item models.DateIndexItem
			if err := rows.Scan(&item.Date, &item.Count, &item.Offset); err != nil {
				return err
			}
			item.Label = item.Date
			items = append(items, item)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// IsEmpty returns true if the users table has no rows.
func IsEmpty() (bool, error) {
	var cnt int
	err := DB.QueryRow("SELECT COUNT(*) FROM users").Scan(&cnt)
	return cnt == 0, err
}

// GetUserDirPath returns the stored dir_path for a given uid.
// It is kept for compatibility; media serving must use dir_name via GetMediaDirName.
func GetUserDirPath(uid string) (string, error) {
	var dirPath string
	err := DB.QueryRow("SELECT dir_path FROM users WHERE uid = ?", uid).Scan(&dirPath)
	return dirPath, err
}

// GetMediaDirName returns the registered user directory name (dir_name) for a
// media file that belongs to uid. It returns ok=false when the file is not
// registered for that uid. The stored legacy dir_path is deliberately unused.
func GetMediaDirName(ctx context.Context, uid, filename string) (dirName string, ok bool, err error) {
	query := `
	SELECT u.dir_name
	FROM media m
	JOIN posts p ON p.id = m.post_id
	JOIN users u ON u.uid = p.uid
	WHERE p.uid = ? AND u.uid = ? AND m.filename = ?
	LIMIT 1`
	err = DB.QueryRowContext(ctx, query, uid, uid, filename).Scan(&dirName)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return dirName, true, nil
}

// Log helpers (print-friendly)
func init() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)
}

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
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
	// Cached results belong to a specific database handle; a new handle must
	// never serve entries computed from the previous one.
	InvalidateReadCache()
	return nil
}

// Close shuts down the database connection.
func Close() {
	InvalidateReadCache()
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

	CREATE TABLE IF NOT EXISTS user_profiles (
		uid  TEXT PRIMARY KEY REFERENCES users(uid) ON DELETE CASCADE,
		data TEXT NOT NULL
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

	CREATE INDEX IF NOT EXISTS idx_posts_uid ON posts(uid);
	-- Keep the id tie-breaker in both sort indexes for stable pagination.
	CREATE INDEX IF NOT EXISTS idx_posts_uid_created_id ON posts(uid, create_time DESC, id DESC);
	CREATE INDEX IF NOT EXISTS idx_posts_create_time_id ON posts(create_time DESC, id DESC);
	-- Retire the shorter prefixes on existing databases; no rows need rebuilding.
	DROP INDEX IF EXISTS idx_posts_time;
	DROP INDEX IF EXISTS idx_posts_create_time;
	-- Date-index groups a user's posts by the YYYY-MM-DD prefix. The covering
	-- expression index keeps GROUP BY in index order (no temp B-tree for the
	-- grouping and no table read), but it still has to visit one index entry
	-- per post of the user: it does not materialize per-day counts.
	CREATE INDEX IF NOT EXISTS idx_posts_uid_date
		ON posts(uid, substr(create_time, 1, 10));
	CREATE INDEX IF NOT EXISTS idx_media_post_id      ON media(post_id);
	-- Media lookup is always by (filename, owner uid): the filename must be
	-- the leading column so a request touches only matching rows, and post_id
	-- lets the index cover the join back to posts without reading media's
	-- table rows. Reversing the columns (post_id, filename) would rebuild the
	-- old "walk every media row of every post owned by uid" scan.
	CREATE INDEX IF NOT EXISTS idx_media_filename_post_id
		ON media(filename, post_id);
	-- Partial index for ListUsers' latest-image lookup: only image media rows,
	-- ordered for the per-post (part, id) tie-break without a temp sort.
	CREATE INDEX IF NOT EXISTS idx_media_image
		ON media(post_id, part, id) WHERE type = 'image';

	CREATE TABLE IF NOT EXISTS admin_settings (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		scan_minutes INTEGER NOT NULL,
		warm_minutes INTEGER NOT NULL,
		warm_batch INTEGER NOT NULL
	);

	-- Key by canonical CDN origin and the exact /media URL components, not
	-- media.id: a full scan replaces the media rows and their IDs.
	CREATE TABLE IF NOT EXISTS cdn_warm_state (
		origin TEXT NOT NULL,
		uid TEXT NOT NULL,
		filename TEXT NOT NULL,
		succeeded_at INTEGER NOT NULL,
		retry_after INTEGER NOT NULL,
		PRIMARY KEY (origin, uid, filename)
	) WITHOUT ROWID;

	CREATE TABLE IF NOT EXISTS sync_log (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		scanned_at  TEXT    NOT NULL,
		users_count INTEGER,
		posts_count INTEGER
	);

	-- The old scan_state contained redundant JSON and is disposable. Do not
	-- trust it to certify rows from an older full-rebuild implementation.
	DROP TABLE IF EXISTS scan_state;
	CREATE TABLE IF NOT EXISTS scan_index_state (
		uid          TEXT PRIMARY KEY REFERENCES users(uid) ON DELETE CASCADE,
		dir_mtime_ns INTEGER NOT NULL,
		version      INTEGER NOT NULL,
		posts_count  INTEGER NOT NULL,
		media_files  INTEGER NOT NULL,
		profile_retry INTEGER NOT NULL DEFAULT 0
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
	hasProfileRetry, err := tableHasColumn(ctx, tx, "scan_index_state", "profile_retry")
	if err != nil {
		return fmt.Errorf("inspect scan_index_state schema: %w", err)
	}
	if !hasProfileRetry {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE scan_index_state ADD COLUMN profile_retry INTEGER NOT NULL DEFAULT 0"); err != nil {
			return fmt.Errorf("add scan_index_state.profile_retry: %w", err)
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

// finishPostMedia exposes only covers whose full stem identifies a video.
// Cover rows stay in SQLite so /media applies the normal registration checks.
func finishPostMedia(p *models.Post) {
	type covers struct{ poster, motion string }
	var byStem map[string]covers
	content := p.Media[:0]
	for _, m := range p.Media {
		if m.Type != "cover" && m.Type != "motion" {
			content = append(content, m)
			continue
		}
		stem := strings.TrimSuffix(m.Filename, filepath.Ext(m.Filename))
		stem, ok := strings.CutSuffix(stem, "."+m.Type)
		if !ok {
			continue
		}
		if byStem == nil {
			byStem = make(map[string]covers)
		}
		c := byStem[stem]
		if m.Type == "cover" && c.poster == "" {
			c.poster = m.URL
		} else if m.Type == "motion" && c.motion == "" {
			c.motion = m.URL
		}
		byStem[stem] = c
	}
	for i := range content {
		m := &content[i]
		if m.Type == "video" {
			c := byStem[strings.TrimSuffix(m.Filename, filepath.Ext(m.Filename))]
			m.Poster = c.poster
			m.AnimatedCoverURL = c.motion
		}
	}
	p.Media = content
	p.MediaCount = len(content)
}

// ── Query helpers ─────────────────────────────────────────────

// listUsersQuery returns one row per user with the post count and the first
// image filename. The two correlated scalar subqueries are deliberate:
//
//   - The count is a covering index lookup on posts(uid).
//   - The thumbnail walk uses idx_posts_uid_created_id to visit a user's posts
//     newest-first and idx_media_image (a partial index on image media only)
//     to find the first image with the required part/id ordering. No global
//     ROW_NUMBER() window over all image media is materialized or sorted.
//
// The ordering mirrors the former window query exactly: newest post by
// create_time then id, then smallest media part then id. Users are ordered by
// nickname then uid.
const listUsersQuery = `
	SELECT
		u.uid,
		u.nickname,
		(SELECT COUNT(*) FROM posts p WHERE p.uid = u.uid) AS post_count,
		(SELECT m.filename
		 FROM posts p2
		 JOIN media m ON m.post_id = p2.id
		 WHERE p2.uid = u.uid AND m.type = 'image'
		 ORDER BY p2.create_time DESC, p2.id DESC, m.part ASC, m.id ASC
		 LIMIT 1) AS first_thumb,
		(SELECT json_extract(up.data, '$.avatar_url') FROM user_profiles up WHERE up.uid = u.uid) AS avatar_url
	FROM users u
	ORDER BY u.nickname, u.uid
	`

// ListUsers returns all users with post counts and first thumbnails.
// The query relies on per-user index lookups instead of a global window scan.
func ListUsers() ([]models.UserSummary, error) {
	return ListUsersContext(context.Background())
}

// ListUsersContext is the context-aware variant of ListUsers.
func ListUsersContext(ctx context.Context) ([]models.UserSummary, error) {
	return readThroughCache(ctx, readCacheKeyListUsers(), loadListUsersContext)
}

func loadListUsersContext(ctx context.Context) ([]models.UserSummary, error) {
	var out []models.UserSummary
	err := withReadTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, listUsersQuery)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s models.UserSummary
			var thumb, avatar sql.NullString
			if err := rows.Scan(&s.UID, &s.Nickname, &s.PostCount, &thumb, &avatar); err != nil {
				return err
			}
			s.AvatarURL = avatar.String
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

// userPostsReadResult keeps the entire user page in one cache entry. JSON
// decoding gives each caller an independent copy of the posts and profile.
type userPostsReadResult struct {
	Nickname string
	Posts    []models.Post
	Total    int
	Profile  *models.UserProfile
}

// GetUserPostsContext is the context-aware variant of GetUserPosts.
func GetUserPostsContext(ctx context.Context, uid string, offset, limit int, orderAsc bool) (nickname string, posts []models.Post, total int, err error) {
	nickname, posts, total, _, err = GetUserPostsWithProfileContext(ctx, uid, offset, limit, orderAsc)
	return nickname, posts, total, err
}

// GetUserPostsWithProfileContext returns a user page and optional profile from
// one SQLite snapshot or the corresponding cached copy.
func GetUserPostsWithProfileContext(ctx context.Context, uid string, offset, limit int, orderAsc bool) (nickname string, posts []models.Post, total int, profile *models.UserProfile, err error) {
	if err := validatePagination(offset, limit); err != nil {
		return "", nil, 0, nil, err
	}
	result, err := readThroughCache(ctx, readCacheKeyUserPosts(uid, offset, limit, orderAsc), func(ctx context.Context) (userPostsReadResult, error) {
		return loadUserPostsContext(ctx, uid, offset, limit, orderAsc)
	})
	if err != nil {
		return "", nil, 0, nil, err
	}
	return result.Nickname, result.Posts, result.Total, result.Profile, nil
}

func loadUserPostsContext(ctx context.Context, uid string, offset, limit int, orderAsc bool) (userPostsReadResult, error) {
	var nickname string
	var posts []models.Post
	var total int
	var profile *models.UserProfile
	orderDir := "DESC"
	if orderAsc {
		orderDir = "ASC"
	}

	err := withReadTx(ctx, func(tx *sql.Tx) error {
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

		p, err := scanUserProfile(tx.QueryRowContext(ctx, userProfileQuery, uid))
		if err != nil {
			return err
		}
		profile = p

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
			finishPostMedia(p)
			posts = append(posts, *p)
		}
		return nil
	})
	if err != nil {
		return userPostsReadResult{}, err
	}
	return userPostsReadResult{Nickname: nickname, Posts: posts, Total: total, Profile: profile}, nil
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

	avatars, err := loadAvatarURLs(ctx, tx, metas)
	if err != nil {
		return nil, err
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
			AvatarURL:         avatars[pm.UID],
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
		finishPostMedia(p)
		out = append(out, *p)
	}
	return out, nil
}

// GetTimelinePosts returns all posts from all users, ordered by create_time DESC.
func GetTimelinePosts(offset, limit int) ([]models.Post, int, error) {
	return GetTimelinePostsContext(context.Background(), offset, limit)
}

// timelinePostsQuery is the FROM/ORDER BY suffix used by fetchPostsCore for the
// cross-user timeline. Every returned row must join a users row (visibility),
// and the (create_time DESC, id DESC) order matches idx_posts_create_time_id so
// LIMIT/OFFSET paging needs no tie-break sort.
const timelinePostsQuery = `FROM posts p
	JOIN users u ON u.uid = p.uid
	ORDER BY p.create_time DESC, p.id DESC
	LIMIT ? OFFSET ?`

// GetTimelinePostsContext is the context-aware variant of GetTimelinePosts.
func GetTimelinePostsContext(ctx context.Context, offset, limit int) ([]models.Post, int, error) {
	if err := validatePagination(offset, limit); err != nil {
		return nil, 0, err
	}
	result, err := readThroughCache(ctx, readCacheKeyTimeline(offset, limit), func(ctx context.Context) (timelineReadResult, error) {
		return loadTimelinePostsContext(ctx, offset, limit)
	})
	if err != nil {
		return nil, 0, err
	}
	return result.Posts, result.Total, nil
}

// timelineReadResult is the cached value for GetTimelinePostsContext. It is
// stored as JSON bytes, so each caller decodes its own copy.
type timelineReadResult struct {
	Posts []models.Post
	Total int
}

func loadTimelinePostsContext(ctx context.Context, offset, limit int) (timelineReadResult, error) {
	var total int
	var posts []models.Post
	err := withReadTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM posts").Scan(&total); err != nil {
			return err
		}
		metas, err := fetchPostsCore(ctx, tx, timelinePostsQuery, limit, offset)
		if err != nil {
			return err
		}
		posts, err = metasToPosts(ctx, tx, metas)
		return err
	})
	if err != nil {
		return timelineReadResult{}, err
	}
	return timelineReadResult{Posts: posts, Total: total}, nil
}

// ── Random sampling ──────────────────────────────────────────
//
// GET /api/random must not assign a random value to every post and sort the
// whole table. Every step runs inside the same read transaction:
//   - COUNT(*) is a standalone statement so SQLite can use its normal count
//     path instead of blocking it with MIN/MAX aggregates.
//   - MIN(id)/MAX(id) are independent scalar subqueries that resolve through
//     the integer primary key.
//   - Dense id ranges use bounded batch rejection sampling: draw uniform
//     candidate ids, look them up through the JOIN that defines visibility,
//     discard duplicates/orphans, and stop when need distinct rows exist.
//   - Sparse ranges, a large requested fraction, or an exhausted rejection
//     budget discard any partial rejection sample and use single-pass
//     reservoir sampling over JOIN-visible ids. That is O(N) time and
//     O(need) memory, uniform over posts rather than id gaps, and never uses
//     a contiguous id window.
//
// The selected rows are then batch-fetched, shuffled, and passed through the
// existing media enrichment path.

type randomSource struct {
	intN    func(n int) int
	uint64N func(n uint64) uint64
	shuffle func(n int, swap func(i, j int))
}

func defaultRandomSource() randomSource {
	return randomSource{intN: rand.IntN, uint64N: rand.Uint64N, shuffle: rand.Shuffle}
}

const (
	// randomPostsJoin selects the same post/user columns as other feed queries.
	randomPostsJoin = `FROM posts p JOIN users u ON u.uid = p.uid`
	// randomVisibleIDsQuery is the single-pass source for reservoir sampling.
	// The JOIN preserves the old endpoint's visibility rule: posts without a
	// matching user still count in total but are never returned.
	randomVisibleIDsQuery = `SELECT p.id FROM posts p JOIN users u ON u.uid = p.uid`
	randomMinMaxQuery     = `SELECT (SELECT MIN(id) FROM posts), (SELECT MAX(id) FROM posts)`

	// Below this id-range density, random candidate ids are expected to miss
	// too often; use the one-pass reservoir instead.
	randomRejectionMinDensity = 0.125
	// Bound every rejection IN lookup/result fetch.
	maxRandomRejectionBatch = 256
)

// randomPostsByIDsQuery builds the batched primary-key lookup used to fetch
// full post rows for sampled candidate ids.
func randomPostsByIDsQuery(n int) string {
	placeholders := strings.Repeat("?,", n)
	return randomPostsJoin + " WHERE p.id IN (" + placeholders[:len(placeholders)-1] + ")"
}

// randomIDInRange picks a uniformly random int64 in [minID, maxID]. The
// unsigned subtraction/addition keeps the full int64 range well defined.
// ok=false only for the degenerate full 2^64 span.
func randomIDInRange(minID, maxID int64, rng randomSource) (int64, bool) {
	span := uint64(maxID) - uint64(minID) + 1
	if span == 0 {
		return minID, false
	}
	return int64(uint64(minID) + rng.uint64N(span)), true
}

// fetchPostMetasByIDs loads full post rows (with their user) for the given
// ids in bounded IN batches. Results may be in any order.
func fetchPostMetasByIDs(ctx context.Context, tx *sql.Tx, ids []int64) ([]postMeta, error) {
	const batchSize = 400
	var out []postMeta
	for start := 0; start < len(ids); start += batchSize {
		end := start + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		args := make([]interface{}, len(part))
		for i, id := range part {
			args[i] = id
		}
		metas, err := fetchPostsCore(ctx, tx, randomPostsByIDsQuery(len(part)), args...)
		if err != nil {
			return nil, err
		}
		out = append(out, metas...)
	}
	return out, nil
}

// sampleRandomByRejection draws uniform primary-key candidates in bounded
// batches. complete=false means the attempt budget ran out before need
// distinct visible posts were collected; the caller must discard the partial
// sample and fall back to reservoir sampling rather than mixing the two.
func sampleRandomByRejection(ctx context.Context, tx *sql.Tx, minID, maxID int64, need int, rng randomSource) ([]postMeta, bool, error) {
	// At the density threshold the expected number of draws is 8*need. Keep
	// headroom while bounding total attempts to O(need).
	attemptsLeft := need*16 + 64
	selected := make(map[int64]postMeta, need)
	out := make([]postMeta, 0, need)
	for len(out) < need && attemptsLeft > 0 {
		batch := need - len(out) + 8
		if batch > maxRandomRejectionBatch {
			batch = maxRandomRejectionBatch
		}
		if batch > attemptsLeft {
			batch = attemptsLeft
		}
		ids := make([]int64, 0, batch)
		for i := 0; i < batch; i++ {
			id, ok := randomIDInRange(minID, maxID, rng)
			if !ok {
				break
			}
			ids = append(ids, id)
		}
		attemptsLeft -= len(ids)
		if len(ids) == 0 {
			break
		}
		metas, err := fetchPostMetasByIDs(ctx, tx, ids)
		if err != nil {
			return nil, false, err
		}
		byID := make(map[int64]postMeta, len(metas))
		for _, m := range metas {
			byID[m.PostID] = m
		}
		// Walk candidates in draw order so stopping at need preserves uniform
		// sampling without replacement; fetch results themselves are unordered.
		for _, id := range ids {
			if len(out) >= need {
				break
			}
			m, ok := byID[id]
			if !ok {
				continue // orphan post (no matching user)
			}
			if _, dup := selected[id]; dup {
				continue
			}
			selected[id] = m
			out = append(out, m)
		}
	}
	return out, len(out) >= need, nil
}

// sampleRandomByReservoir enumerates only JOIN-visible post ids in one pass
// and keeps a uniform reservoir of at most need rows. It is O(N) in visible
// posts and O(need) memory, independent of id gaps, holes, and orphan posts.
func sampleRandomByReservoir(ctx context.Context, tx *sql.Tx, need int, rng randomSource) ([]postMeta, error) {
	if need <= 0 {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, randomVisibleIDsQuery)
	if err != nil {
		return nil, err
	}
	reservoir := make([]int64, 0, need)
	seen := 0
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		seen++
		if len(reservoir) < need {
			reservoir = append(reservoir, id)
			continue
		}
		if j := rng.intN(seen); j < need {
			reservoir[j] = id
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(reservoir) == 0 {
		return nil, nil
	}
	return fetchPostMetasByIDs(ctx, tx, reservoir)
}

// sampleRandomPostMetas returns a uniform subset of at most need visible rows.
// Rejection sampling handles normal dense requests; sparse ranges, high
// requested fractions, or an exhausted rejection budget use reservoir
// sampling. A partial rejection sample is always discarded before falling
// back so it cannot bias the final selection.
func sampleRandomPostMetas(ctx context.Context, tx *sql.Tx, total int, minID, maxID int64, need int, rng randomSource) ([]postMeta, error) {
	if need <= 0 {
		return nil, nil
	}
	// A large fraction of the table is simpler and cheaper as one O(N)
	// reservoir pass than as rejection draws over nearly every row.
	if need*4 >= total {
		return sampleRandomByReservoir(ctx, tx, need, rng)
	}
	span := uint64(maxID) - uint64(minID) + 1
	density := 0.0
	if span != 0 {
		density = float64(total) / float64(span)
	}
	if density >= randomRejectionMinDensity {
		metas, complete, err := sampleRandomByRejection(ctx, tx, minID, maxID, need, rng)
		if err != nil {
			return nil, err
		}
		if complete {
			return metas, nil
		}
		// Discard the incomplete sample and restart with reservoir sampling.
	}
	return sampleRandomByReservoir(ctx, tx, need, rng)
}

// GetRandomPosts returns a random selection of posts from all users.
func GetRandomPosts(limit int) ([]models.Post, int, error) {
	return GetRandomPostsContext(context.Background(), limit)
}

// GetRandomPostsContext is the context-aware variant of GetRandomPosts. It
// keeps the limit/total contract of the old ORDER BY RANDOM() query while
// sampling inside one read transaction instead of sorting every post.
func GetRandomPostsContext(ctx context.Context, limit int) ([]models.Post, int, error) {
	return getRandomPostsContext(ctx, limit, defaultRandomSource())
}

func getRandomPostsContext(ctx context.Context, limit int, rng randomSource) ([]models.Post, int, error) {
	if err := validatePagination(0, limit); err != nil {
		return nil, 0, err
	}

	var total int
	var posts []models.Post
	err := withReadTx(ctx, func(tx *sql.Tx) error {
		// Keep COUNT(*) standalone so SQLite can choose its normal fast count
		// path, independent of the primary-key min/max seeks below.
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM posts").Scan(&total); err != nil {
			return err
		}
		if total == 0 || limit == 0 {
			return nil
		}
		var minID, maxID sql.NullInt64
		if err := tx.QueryRowContext(ctx, randomMinMaxQuery).Scan(&minID, &maxID); err != nil {
			return err
		}
		if !minID.Valid || !maxID.Valid {
			return nil
		}
		need := limit
		if need > total {
			need = total
		}
		metas, err := sampleRandomPostMetas(ctx, tx, total, minID.Int64, maxID.Int64, need, rng)
		if err != nil {
			return err
		}
		rng.shuffle(len(metas), func(i, j int) {
			metas[i], metas[j] = metas[j], metas[i]
		})
		if len(metas) > need {
			metas = metas[:need]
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

// dateIndexQuery builds the per-date count and cumulative offset query.
// orderDir is "DESC" (newest-first offsets) or "ASC" (oldest-first offsets).
// The date parsing (substr) and ordering semantics are the public contract.
func dateIndexQuery(orderDir string) string {
	return `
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
}

// GetDateIndexContext is the context-aware variant of GetDateIndex.
func GetDateIndexContext(ctx context.Context, uid string, orderAsc bool) ([]models.DateIndexItem, error) {
	return readThroughCache(ctx, readCacheKeyDateIndex(uid, orderAsc), func(ctx context.Context) ([]models.DateIndexItem, error) {
		return loadDateIndexContext(ctx, uid, orderAsc)
	})
}

func loadDateIndexContext(ctx context.Context, uid string, orderAsc bool) ([]models.DateIndexItem, error) {
	orderDir := "DESC"
	if orderAsc {
		orderDir = "ASC"
	}

	query := dateIndexQuery(orderDir)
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

// IsEmptyContext returns true if the users table has no rows.
func IsEmptyContext(ctx context.Context) (bool, error) {
	var empty bool
	err := DB.QueryRowContext(ctx, "SELECT NOT EXISTS (SELECT 1 FROM users)").Scan(&empty)
	return empty, err
}

// GetUserDirPath returns the stored dir_path for a given uid.
// It is kept for compatibility; media serving must use dir_name via GetMediaDirName.
func GetUserDirPath(uid string) (string, error) {
	var dirPath string
	err := DB.QueryRow("SELECT dir_path FROM users WHERE uid = ?", uid).Scan(&dirPath)
	return dirPath, err
}

// getMediaDirNameQuery looks a filename up through idx_media_filename_post_id
// first, then verifies that the owning post belongs to the requested uid and
// that the joined user is that same uid. CROSS JOIN pins that order so the
// planner cannot fall back to walking every post/media row of a heavy user.
// Both uid predicates remain mandatory: a filename registered under another
// user (or an unregistered filename) never resolves.
const getMediaDirNameQuery = `
	SELECT u.dir_name
	FROM media m
	CROSS JOIN posts p ON p.id = m.post_id
	CROSS JOIN users u ON u.uid = p.uid
	WHERE m.filename = ? AND p.uid = ? AND u.uid = ?
	LIMIT 1`

// GetMediaDirName returns the registered user directory name (dir_name) for a
// media file that belongs to uid. It returns ok=false when the file is not
// registered for that uid. The stored legacy dir_path is deliberately unused.
func GetMediaDirName(ctx context.Context, uid, filename string) (dirName string, ok bool, err error) {
	err = DB.QueryRowContext(ctx, getMediaDirNameQuery, filename, uid, uid).Scan(&dirName)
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

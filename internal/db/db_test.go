package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"TikTokDownloader-HTML/internal/models"
)

func openTestDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	if err := Init(path); err != nil {
		t.Fatalf("Init(%q): %v", path, err)
	}
	t.Cleanup(Close)
	return path
}

func TestOpenSpecialPathAndPragmas(t *testing.T) {
	dir := t.TempDir()
	name := "数据 #100%.db"
	if runtime.GOOS != "windows" { // '?' is not a legal Windows filename character
		name = "数据 #100%?.db"
	}
	path := filepath.Join(dir, name)

	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	defer d.Close()

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("literal database path %q was not created: %v", path, err)
	}

	d.SetMaxOpenConns(2)
	ctx := context.Background()
	c1, err := d.Conn(ctx)
	if err != nil {
		t.Fatalf("first connection: %v", err)
	}
	defer c1.Close()
	c2, err := d.Conn(ctx)
	if err != nil {
		t.Fatalf("second connection: %v", err)
	}
	defer c2.Close()

	checkPragmas := func(name string, c *sql.Conn) {
		t.Helper()
		var journal string
		if err := c.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journal); err != nil {
			t.Fatalf("%s journal_mode: %v", name, err)
		}
		if !strings.EqualFold(journal, "wal") {
			t.Errorf("%s journal_mode = %q, want wal", name, journal)
		}
		var busy int
		if err := c.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busy); err != nil {
			t.Fatalf("%s busy_timeout: %v", name, err)
		}
		if busy != 5000 {
			t.Errorf("%s busy_timeout = %d, want 5000", name, busy)
		}
		var fk int
		if err := c.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
			t.Fatalf("%s foreign_keys: %v", name, err)
		}
		if fk != 1 {
			t.Errorf("%s foreign_keys = %d, want 1", name, fk)
		}
	}
	checkPragmas("conn1", c1)
	checkPragmas("conn2", c2)

	// Foreign keys must also be enforced on a newly opened connection.
	_, err = c2.ExecContext(ctx, `INSERT INTO posts
		(uid, aweme_id, create_time, create_time_display, desc, media_type, media_type_cn)
		VALUES ('missing-user', 'a1', '2026-01-01T00:00:00', '2026-01-01 00:00:00', '', 'image', '图集')`)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "foreign key") {
		t.Fatalf("expected foreign key constraint error on second connection, got %v", err)
	}
}

func TestUserPostsStablePagination(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()

	tx, err := DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := ReplaceUser(tx, "42", "测试用户", "UID42_测试用户_发布作品", "/legacy/untrusted/path"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		p := &models.Post{
			AwemeID:           fmt.Sprintf("a%d", i),
			CreateTime:        "2026-01-01T00:00:00",
			CreateTimeDisplay: "2026-01-01 00:00:00",
			Desc:              "同一秒",
			MediaType:         "image",
			MediaTypeCN:       "图集",
		}
		postID, err := InsertPost(tx, "42", p)
		if err != nil {
			t.Fatal(err)
		}
		if err := InsertMedia(tx, postID, &models.Media{
			Type:     "image",
			Filename: fmt.Sprintf("图%02d # %%.png", i),
			Part:     1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	ids := func(posts []models.Post) []string {
		out := make([]string, len(posts))
		for i, p := range posts {
			out[i] = p.AwemeID
		}
		return out
	}

	var desc []string
	for offset := 0; offset < 6; offset += 2 {
		nickname, posts, total, err := GetUserPostsContext(ctx, "42", offset, 2, false)
		if err != nil {
			t.Fatalf("offset %d: %v", offset, err)
		}
		if nickname != "测试用户" || total != 5 {
			t.Fatalf("offset %d: nickname=%q total=%d", offset, nickname, total)
		}
		for _, p := range posts {
			if len(p.Media) != 1 || !strings.Contains(p.Media[0].URL, "%23") || !strings.Contains(p.Media[0].URL, "%25") {
				t.Fatalf("post %s has unexpected media: %+v", p.AwemeID, p.Media)
			}
		}
		desc = append(desc, ids(posts)...)
	}
	if got, want := strings.Join(desc, ","), "a5,a4,a3,a2,a1"; got != want {
		t.Fatalf("descending pages = %s, want %s", got, want)
	}

	_, posts, _, err := GetUserPostsContext(ctx, "42", 0, 10, true)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(ids(posts), ","), "a1,a2,a3,a4,a5"; got != want {
		t.Fatalf("ascending order = %s, want %s", got, want)
	}

	if _, _, _, err := GetUserPostsContext(ctx, "42", -1, 10, false); !errors.Is(err, ErrInvalidPagination) {
		t.Fatalf("negative offset error = %v, want ErrInvalidPagination", err)
	}
	if _, _, _, err := GetUserPostsContext(ctx, "42", 0, -1, false); !errors.Is(err, ErrInvalidPagination) {
		t.Fatalf("negative limit error = %v, want ErrInvalidPagination", err)
	}

	// Unknown users still produce empty data without error.
	nickname, posts, total, err := GetUserPostsContext(ctx, "999", 0, 10, false)
	if err != nil || nickname != "999" || len(posts) != 0 || total != 0 {
		t.Fatalf("unknown user: nickname=%q len(posts)=%d total=%d err=%v", nickname, len(posts), total, err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := GetUserPostsContext(canceled, "42", 0, 10, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context error = %v, want context.Canceled", err)
	}
}

func TestTimelineAndRandomBatchMedia(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()

	tx, err := DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := ReplaceUser(tx, "1", "甲", "UID1_甲_发布作品", "/bogus1"); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceUser(tx, "2", "乙", "UID2_乙_发布作品", "/bogus2"); err != nil {
		t.Fatal(err)
	}
	for i, uid := range []string{"1", "2"} {
		p := &models.Post{
			AwemeID:           fmt.Sprintf("p%d", i),
			CreateTime:        "2026-02-02T00:00:00",
			CreateTimeDisplay: "2026-02-02 00:00:00",
			MediaType:         "video",
			MediaTypeCN:       "视频",
		}
		postID, err := InsertPost(tx, uid, p)
		if err != nil {
			t.Fatal(err)
		}
		if err := InsertMedia(tx, postID, &models.Media{Type: "video", Filename: fmt.Sprintf("视频 %s #%%.mp4", uid), Part: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	posts, total, err := GetTimelinePostsContext(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(posts) != 2 {
		t.Fatalf("timeline total=%d len=%d", total, len(posts))
	}
	for _, p := range posts {
		if len(p.Media) != 1 || p.MediaCount != 1 {
			t.Fatalf("post %s missing media: %+v", p.AwemeID, p.Media)
		}
		if !strings.HasPrefix(p.Media[0].URL, "/media/"+p.UID+"/") {
			t.Fatalf("post %s media URL %q has wrong uid", p.AwemeID, p.Media[0].URL)
		}
	}

	random, total, err := GetRandomPostsContext(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(random) != 2 {
		t.Fatalf("random total=%d len=%d", total, len(random))
	}
	for _, p := range random {
		if len(p.Media) != 1 {
			t.Fatalf("random post %s missing media: %+v", p.AwemeID, p.Media)
		}
	}

	items, err := GetDateIndexContext(ctx, "1", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Date != "2026-02-02" || items[0].Count != 1 || items[0].Offset != 0 {
		t.Fatalf("date index = %+v", items)
	}

	if _, _, err := GetTimelinePostsContext(ctx, -1, 10); !errors.Is(err, ErrInvalidPagination) {
		t.Fatalf("negative timeline offset error = %v", err)
	}
}

const legacySchemaDDL = `
CREATE TABLE users (
	uid      TEXT PRIMARY KEY,
	nickname TEXT NOT NULL,
	dir_path TEXT NOT NULL
);
CREATE TABLE posts (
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
CREATE TABLE media (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	post_id  INTEGER NOT NULL,
	type     TEXT    NOT NULL,
	filename TEXT    NOT NULL,
	part     INTEGER DEFAULT 1,
	FOREIGN KEY (post_id) REFERENCES posts(id)
);
CREATE TABLE sync_log (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	scanned_at  TEXT    NOT NULL,
	users_count INTEGER,
	posts_count INTEGER
);
`

func createLegacyDB(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(legacySchemaDDL); err != nil {
		t.Fatalf("create legacy schema: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO users (uid, nickname, dir_path) VALUES
		('12345', '北辰', '/volume/UID12345_北辰_发布作品'),
		('67890', '青禾', ?)`, `D:\volume\UID67890_青禾_发布作品`); err != nil {
		t.Fatalf("insert legacy users: %v", err)
	}
	res, err := raw.Exec(`INSERT INTO posts
		(uid, aweme_id, create_time, create_time_display, desc, media_type, media_type_cn)
		VALUES ('12345', 'legacy-post', '2026-11-05T12:00:35', '2026-11-05 12:00:35', '旧数据', 'image', '图集')`)
	if err != nil {
		t.Fatalf("insert legacy post: %v", err)
	}
	postID, _ := res.LastInsertId()
	if _, err := raw.Exec(`INSERT INTO media (post_id, type, filename, part)
		VALUES (?, 'image', '2026-11-05 12.00.35-图集-北辰-旧数据 # %.png', 1)`, postID); err != nil {
		t.Fatalf("insert legacy media: %v", err)
	}
}

func TestOpenMigratesLegacySchemaPreservingData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	createLegacyDB(t, path)

	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open legacy db: %v", err)
	}
	assertMigrated := func(name string, db *sql.DB) {
		t.Helper()
		var users, posts, media int
		if err := db.QueryRow("SELECT COUNT(*) FROM users").Scan(&users); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow("SELECT COUNT(*) FROM posts").Scan(&posts); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow("SELECT COUNT(*) FROM media").Scan(&media); err != nil {
			t.Fatal(err)
		}
		if users != 2 || posts != 1 || media != 1 {
			t.Fatalf("%s counts users=%d posts=%d media=%d, want 2/1/1", name, users, posts, media)
		}
		want := map[string]struct{ nickname, dirPath, dirName string }{
			"12345": {"北辰", "/volume/UID12345_北辰_发布作品", "UID12345_北辰_发布作品"},
			"67890": {"青禾", `D:\volume\UID67890_青禾_发布作品`, "UID67890_青禾_发布作品"},
		}
		for uid, w := range want {
			var nickname, dirPath, dirName string
			if err := db.QueryRow("SELECT nickname, dir_path, dir_name FROM users WHERE uid = ?", uid).
				Scan(&nickname, &dirPath, &dirName); err != nil {
				t.Fatalf("%s user %s: %v", name, uid, err)
			}
			if nickname != w.nickname || dirPath != w.dirPath || dirName != w.dirName {
				t.Errorf("%s user %s = (%q,%q,%q), want (%q,%q,%q)",
					name, uid, nickname, dirPath, dirName, w.nickname, w.dirPath, w.dirName)
			}
		}
	}
	assertMigrated("after migration", d)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-opening an already-migrated database must be a no-op for data.
	d2, err := Open(path)
	if err != nil {
		t.Fatalf("re-open migrated db: %v", err)
	}
	defer d2.Close()
	assertMigrated("after re-open", d2)
}

func TestOpenMigratesProfileRetryPreservingScanState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old-scan-state.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`
		ALTER TABLE scan_index_state DROP COLUMN profile_retry;
		INSERT INTO users (uid, nickname, dir_name, dir_path) VALUES ('42', 'user', 'dir', '/dir');
		INSERT INTO scan_index_state (uid, dir_mtime_ns, version, posts_count, media_files)
		VALUES ('42', 123, 2, 10, 12);
	`); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	states, err := LoadScanStates(t.Context(), migrated)
	if err != nil {
		t.Fatal(err)
	}
	want := ScanState{UID: "42", Nickname: "user", DirName: "dir", DirPath: "/dir",
		DirMtimeNS: 123, Version: 2, PostsCount: 10, MediaFiles: 12, ProfileRetry: false}
	if got := states["42"]; got != want {
		t.Fatalf("migrated scan state = %+v, want %+v", got, want)
	}
}

func TestOpenLegacySchemaConcurrently(t *testing.T) {
	const (
		rounds = 5
		n      = 8
	)
	for round := 0; round < rounds; round++ {
		path := filepath.Join(t.TempDir(), "legacy-concurrent.db")
		createLegacyDB(t, path)

		errs := make(chan error, n)
		for i := 0; i < n; i++ {
			go func() {
				d, err := Open(path)
				if err == nil {
					err = d.Close()
				}
				errs <- err
			}()
		}
		for i := 0; i < n; i++ {
			if err := <-errs; err != nil {
				t.Fatalf("round %d concurrent Open failed: %v", round, err)
			}
		}

		d, err := Open(path)
		if err != nil {
			t.Fatalf("round %d reopen: %v", round, err)
		}
		var users, posts, media int
		if err := d.QueryRow("SELECT COUNT(*) FROM users").Scan(&users); err != nil {
			d.Close()
			t.Fatal(err)
		}
		if err := d.QueryRow("SELECT COUNT(*) FROM posts").Scan(&posts); err != nil {
			d.Close()
			t.Fatal(err)
		}
		if err := d.QueryRow("SELECT COUNT(*) FROM media").Scan(&media); err != nil {
			d.Close()
			t.Fatal(err)
		}
		if users != 2 || posts != 1 || media != 1 {
			d.Close()
			t.Fatalf("round %d counts users=%d posts=%d media=%d, want 2/1/1", round, users, posts, media)
		}
		for uid, want := range map[string]string{
			"12345": "UID12345_北辰_发布作品",
			"67890": "UID67890_青禾_发布作品",
		} {
			var dirName string
			if err := d.QueryRow("SELECT dir_name FROM users WHERE uid = ?", uid).Scan(&dirName); err != nil {
				d.Close()
				t.Fatalf("round %d user %s: %v", round, uid, err)
			}
			if dirName != want {
				d.Close()
				t.Fatalf("round %d user %s dir_name = %q, want %q", round, uid, dirName, want)
			}
		}
		if err := d.Close(); err != nil {
			t.Fatalf("round %d close: %v", round, err)
		}
	}
}

// sqliteTestDSN returns the production DSN with a shorter busy timeout so lock
// contention tests stay fast.
func sqliteTestDSN(t *testing.T, path string, busyTimeoutMS int) string {
	t.Helper()
	dsn, err := sqliteURI(path)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q["_pragma"] = []string{
		fmt.Sprintf("busy_timeout(%d)", busyTimeoutMS),
		"journal_mode(WAL)",
		"foreign_keys(1)",
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func TestMigrateRetriesBusyTransaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "retry.db")
	createLegacyDB(t, path)

	holder, err := sql.Open("sqlite", sqliteTestDSN(t, path, 5000))
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	htx, err := holder.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("holder begin: %v", err)
	}
	defer htx.Rollback()
	if _, err := htx.Exec("UPDATE users SET nickname = nickname"); err != nil {
		t.Fatalf("holder update: %v", err)
	}

	d, err := sql.Open("sqlite", sqliteTestDSN(t, path, 50))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- migrateContext(ctx, d) }()

	// Keep the write lock long enough for at least one migration attempt to
	// receive SQLITE_BUSY, then release it so a later retry can succeed.
	time.Sleep(400 * time.Millisecond)
	if err := htx.Commit(); err != nil {
		t.Fatalf("holder commit: %v", err)
	}
	if err := <-errc; err != nil {
		t.Fatalf("migrate retry failed: %v", err)
	}

	var dirName string
	if err := d.QueryRow("SELECT dir_name FROM users WHERE uid = '12345'").Scan(&dirName); err != nil {
		t.Fatal(err)
	}
	if dirName != "UID12345_北辰_发布作品" {
		t.Fatalf("dir_name = %q", dirName)
	}
}

func TestMigrateContextRespectsDeadlineWhileLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deadline.db")
	createLegacyDB(t, path)

	holder, err := sql.Open("sqlite", sqliteTestDSN(t, path, 5000))
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	htx, err := holder.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("holder begin: %v", err)
	}
	defer htx.Rollback()
	if _, err := htx.Exec("UPDATE users SET nickname = nickname"); err != nil {
		t.Fatalf("holder update: %v", err)
	}

	d, err := sql.Open("sqlite", sqliteTestDSN(t, path, 50))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = migrateContext(ctx, d)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("migration unexpectedly succeeded while the database was locked")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("migration ignored context deadline: took %v (error: %v)", elapsed, err)
	}
	if !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(strings.ToLower(err.Error()), "deadline exceeded") {
		t.Fatalf("migration error = %v, want context deadline exceeded", err)
	}
}

func TestMigrateDoesNotRetryPermanentErrorsAndRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "permanent.db")
	createLegacyDB(t, path)

	raw, err := sql.Open("sqlite", sqliteTestDSN(t, path, 5000))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TRIGGER reject_user_update
		BEFORE UPDATE ON users
		BEGIN
			SELECT RAISE(ABORT, 'user update rejected');
		END`); err != nil {
		raw.Close()
		t.Fatalf("create trigger: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	d, err := sql.Open("sqlite", sqliteTestDSN(t, path, 5000))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	start := time.Now()
	err = migrateContext(context.Background(), d)
	if err == nil {
		t.Fatal("migration unexpectedly succeeded despite the rejecting trigger")
	}
	if !strings.Contains(err.Error(), "user update rejected") {
		t.Fatalf("migration error = %v, want trigger error", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("permanent error was retried for %v: %v", elapsed, err)
	}

	var dirNameColumns int
	if err := d.QueryRow("SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = 'dir_name'").Scan(&dirNameColumns); err != nil {
		t.Fatal(err)
	}
	if dirNameColumns != 0 {
		t.Fatal("failed migration left users.dir_name behind; rollback did not restore the legacy schema")
	}
	var nickname string
	if err := d.QueryRow("SELECT nickname FROM users WHERE uid = '12345'").Scan(&nickname); err != nil {
		t.Fatal(err)
	}
	if nickname != "北辰" {
		t.Fatalf("legacy row changed after failed migration: nickname = %q", nickname)
	}
}

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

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

func TestOpenLegacySchemaConcurrently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-concurrent.db")
	createLegacyDB(t, path)

	const n = 4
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
			t.Fatalf("concurrent Open failed: %v", err)
		}
	}

	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var dirName string
	if err := d.QueryRow("SELECT dir_name FROM users WHERE uid = '12345'").Scan(&dirName); err != nil {
		t.Fatal(err)
	}
	if dirName != "UID12345_北辰_发布作品" {
		t.Fatalf("dir_name = %q", dirName)
	}
}

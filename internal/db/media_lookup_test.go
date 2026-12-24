package db

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"TikTokDownloader-HTML/internal/models"
)

func TestMediaLookupUsesFilenameIndexAcrossUIDs(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()

	tx, err := DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, u := range []struct{ uid, nick, dir string }{
		{"100", "甲", "UID100_甲_发布作品"},
		{"200", "乙", "UID200_乙_发布作品"},
	} {
		// dir_path is deliberately bogus: lookup must return dir_name only.
		if err := ReplaceUser(tx, u.uid, u.nick, u.dir, "/legacy/does/not/exist"); err != nil {
			t.Fatal(err)
		}
	}
	addPost := func(uid, aweme string, filenames ...string) {
		t.Helper()
		p := &models.Post{
			AwemeID:           aweme,
			CreateTime:        "2026-04-01T00:00:00",
			CreateTimeDisplay: "2026-04-01 00:00:00",
			MediaType:         "image",
			MediaTypeCN:       "图集",
		}
		postID, err := InsertPost(tx, uid, p)
		if err != nil {
			t.Fatal(err)
		}
		for i, filename := range filenames {
			if err := InsertMedia(tx, postID, &models.Media{
				Type: "image", Filename: filename, Part: i + 1,
			}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// A heavy user with many posts and media rows: the old lookup walked all
	// of these rows per request.
	for p := 0; p < 40; p++ {
		addPost("100", fmt.Sprintf("a-%02d", p),
			fmt.Sprintf("a-%02d-0.png", p),
			fmt.Sprintf("a-%02d-1.png", p),
			fmt.Sprintf("a-%02d-2.png", p))
	}
	addPost("100", "a-shared", "shared.png")
	addPost("200", "b-0", "b-file.png", "shared.png")
	addPost("200", "b-1", "b-other.png")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		uid       string
		filename  string
		wantOK    bool
		wantDir   string
		wantLabel string
	}{
		{"100", "a-39-0.png", true, "UID100_甲_发布作品", "registered file of heavy user"},
		{"200", "a-39-0.png", false, "", "another user's registered file"},
		{"100", "b-file.png", false, "", "other user's registered file"},
		{"100", "shared.png", true, "UID100_甲_发布作品", "shared filename owned by 100"},
		{"200", "shared.png", true, "UID200_乙_发布作品", "shared filename owned by 200"},
		{"100", "never-registered.png", false, "", "unregistered filename"},
		{"999", "a-39-0.png", false, "", "unknown uid with a registered filename"},
		{"100", "", false, "", "empty filename"},
	}
	for _, tc := range cases {
		dir, ok, err := GetMediaDirName(ctx, tc.uid, tc.filename)
		if err != nil {
			t.Fatalf("%s: %v", tc.wantLabel, err)
		}
		if ok != tc.wantOK || dir != tc.wantDir {
			t.Fatalf("%s: GetMediaDirName(%q,%q) = (%q,%v), want (%q,%v)",
				tc.wantLabel, tc.uid, tc.filename, dir, ok, tc.wantDir, tc.wantOK)
		}
	}
}

func TestMediaLookupQueryPlanUsesFilenameIndex(t *testing.T) {
	openTestDB(t)
	seedListUsers(t)

	plan := explainQueryPlanArgs(t, getMediaDirNameQuery, "file.png", "200", "200")
	var details []string
	for _, r := range plan {
		details = append(details, r.detail)
		lower := strings.ToLower(r.detail)
		if strings.Contains(lower, "scan") {
			t.Fatalf("media lookup still scans rows: %q\nplan: %v", r.detail, details)
		}
		if strings.Contains(lower, "temp b-tree") {
			t.Fatalf("media lookup sorts rows: %q\nplan: %v", r.detail, details)
		}
		if strings.Contains(lower, "idx_posts_uid") {
			t.Fatalf("media lookup walks posts by uid instead of filename: %q\nplan: %v", r.detail, details)
		}
	}
	found := false
	for _, d := range details {
		if strings.Contains(d, "SEARCH m USING") && strings.Contains(d, "idx_media_filename_post_id") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("media lookup does not use idx_media_filename_post_id\nplan: %v", details)
	}
}

func TestMediaFilenameIndexMigratesLegacyDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-media-index.db")
	createLegacyDB(t, path)

	if err := Init(path); err != nil {
		t.Fatalf("Init legacy db: %v", err)
	}
	t.Cleanup(Close)

	var indexSQL string
	if err := DB.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_media_filename_post_id'`).
		Scan(&indexSQL); err != nil {
		t.Fatalf("idx_media_filename_post_id missing after migration: %v", err)
	}
	if !strings.Contains(indexSQL, "(filename, post_id)") {
		t.Fatalf("idx_media_filename_post_id columns are wrong: %s", indexSQL)
	}
	if strings.Contains(strings.ToUpper(indexSQL), "WHERE") {
		t.Fatalf("idx_media_filename_post_id must cover all media, not be partial: %s", indexSQL)
	}

	rows, err := DB.Query(`PRAGMA index_info(idx_media_filename_post_id)`)
	if err != nil {
		t.Fatal(err)
	}
	var columns []string
	for rows.Next() {
		var seqno, cid int
		var name string
		if err := rows.Scan(&seqno, &cid, &name); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		columns = append(columns, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(columns, ","); got != "filename,post_id" {
		t.Fatalf("idx_media_filename_post_id column order = %s, want filename,post_id", got)
	}

	// The pre-existing performance indexes must survive the migration too.
	for _, index := range []string{
		"idx_posts_uid_created_id",
		"idx_media_image",
		"idx_media_post_id",
		"idx_media_filename_post_id",
	} {
		var name string
		if err := DB.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, index).
			Scan(&name); err != nil {
			t.Fatalf("index %s missing after migration: %v", index, err)
		}
	}

	ctx := context.Background()
	const legacyFilename = "2026-11-05 12.00.35-图集-北辰-旧数据 # %.png"
	dir, ok, err := GetMediaDirName(ctx, "12345", legacyFilename)
	if err != nil || !ok || dir != "UID12345_北辰_发布作品" {
		t.Fatalf("legacy media lookup = (%q,%v,%v), want (UID12345_北辰_发布作品,true,nil)", dir, ok, err)
	}
	if _, ok, err := GetMediaDirName(ctx, "67890", legacyFilename); err != nil || ok {
		t.Fatalf("cross-uid legacy lookup = (_,%v,%v), want (_,false,nil)", ok, err)
	}

	// Re-opening an already migrated database must keep the index without
	// creating duplicates or rewriting data.
	Close()
	if err := Init(path); err != nil {
		t.Fatalf("re-open legacy db: %v", err)
	}
	var count int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_media_filename_post_id'`).
		Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("idx_media_filename_post_id count after re-open = %d, want 1", count)
	}
}

// legacyMediaLookupQuery forces the pre-index plan: walk all posts owned by
// uid, then all of that post's media rows, and only then match filename. It is
// a benchmark/test oracle only and must not be used by the server.
const legacyMediaLookupQuery = `
	SELECT u.dir_name
	FROM posts p INDEXED BY idx_posts_uid
	JOIN media m INDEXED BY idx_media_post_id ON m.post_id = p.id
	JOIN users u ON u.uid = p.uid
	WHERE p.uid = ? AND u.uid = ? AND m.filename = ?
	LIMIT 1`

func legacyMediaLookup(ctx context.Context, uid, filename string) (string, bool, error) {
	var dirName string
	err := DB.QueryRowContext(ctx, legacyMediaLookupQuery, uid, uid, filename).Scan(&dirName)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return "", false, nil
		}
		return "", false, err
	}
	return dirName, true, nil
}

func BenchmarkMediaLookup(b *testing.B) {
	if err := Init(filepath.Join(b.TempDir(), "media-bench.db")); err != nil {
		b.Fatalf("Init: %v", err)
	}
	b.Cleanup(Close)

	const (
		uid          = "12345"
		dirName      = "UID12345_北辰_发布作品"
		posts        = 120
		mediaPerPost = 4
	)
	tx, err := DB.Begin()
	if err != nil {
		b.Fatal(err)
	}
	if err := ReplaceUser(tx, uid, "北辰", dirName, "/legacy/ignored"); err != nil {
		b.Fatal(err)
	}
	target := ""
	for p := 0; p < posts; p++ {
		postID, err := InsertPost(tx, uid, &models.Post{
			AwemeID:           fmt.Sprintf("bench-%d", p),
			CreateTime:        "2026-01-01T00:00:00",
			CreateTimeDisplay: "2026-01-01 00:00:00",
			MediaType:         "image",
			MediaTypeCN:       "图集",
		})
		if err != nil {
			b.Fatal(err)
		}
		for m := 0; m < mediaPerPost; m++ {
			filename := fmt.Sprintf("bench-%02d-%d.png", p, m)
			if p == posts-1 && m == mediaPerPost-1 {
				target = filename // registered at the end of the old walk
			}
			if err := InsertMedia(tx, postID, &models.Media{
				Type: "image", Filename: filename, Part: m + 1,
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()

	b.Run("filename-index", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			dir, ok, err := GetMediaDirName(ctx, uid, target)
			if err != nil || !ok || dir != dirName {
				b.Fatalf("lookup = (%q,%v,%v)", dir, ok, err)
			}
		}
	})
	b.Run("legacy-uid-walk", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			dir, ok, err := legacyMediaLookup(ctx, uid, target)
			if err != nil || !ok || dir != dirName {
				b.Fatalf("legacy lookup = (%q,%v,%v)", dir, ok, err)
			}
		}
	})
}

package sync

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/models"
	"TikTokDownloader-HTML/internal/parser"
)

func setupSyncEnv(t *testing.T) (volumeDir string) {
	t.Helper()
	t.Setenv("VOLUME_MARKER", "")
	root := t.TempDir()
	volumeDir = filepath.Join(root, "volume # %")
	if err := os.MkdirAll(volumeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := db.Init(filepath.Join(root, "data # %.db")); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	t.Cleanup(db.Close)
	oldCollect := collectMediaFiles
	t.Cleanup(func() { collectMediaFiles = oldCollect })
	return volumeDir
}

func writeUserDir(t *testing.T, volumeDir, dirName string, files ...string) {
	t.Helper()
	dir := filepath.Join(volumeDir, dirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("media"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func counts(t *testing.T) (users, posts, media int) {
	t.Helper()
	if err := db.DB.QueryRow("SELECT COUNT(*) FROM users").Scan(&users); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.QueryRow("SELECT COUNT(*) FROM posts").Scan(&posts); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.QueryRow("SELECT COUNT(*) FROM media").Scan(&media); err != nil {
		t.Fatal(err)
	}
	return
}

func TestFullScanDuplicateUIDSelectsNewestDirectory(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	first := "UID123_甲_发布作品"
	writeUserDir(t, volumeDir, first, "2026-01-01 00.00.00-图集-甲-图片.png")
	oldTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(volumeDir, first), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("initial FullScan: %v", err)
	}

	second := "UID123_乙_发布作品"
	writeUserDir(t, volumeDir, second, "2026-01-02 00.00.00-视频-乙-视频.mp4")
	newTime := oldTime.Add(24 * time.Hour)
	if err := os.Chtimes(filepath.Join(volumeDir, second), newTime, newTime); err != nil {
		t.Fatal(err)
	}
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("duplicate FullScan: %v", err)
	}

	u, p, m := counts(t)
	if u != 1 || p != 1 || m != 1 {
		t.Fatalf("after duplicate counts users=%d posts=%d media=%d", u, p, m)
	}
	var dirName string
	if err := db.DB.QueryRow("SELECT dir_name FROM users WHERE uid = '123'").Scan(&dirName); err != nil {
		t.Fatal(err)
	}
	if dirName != second {
		t.Fatalf("stored dir_name = %q, want newer directory %q", dirName, second)
	}
}

func TestFullScanReadErrorRollsBackOldIndex(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	writeUserDir(t, volumeDir, "UID7_丙_发布作品", "2026-02-02 10.00.00-图集-丙-图片.png")
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("initial FullScan: %v", err)
	}

	markDirectoryChanged(t, volumeDir, "UID7_丙_发布作品")
	collectMediaFiles = func(fs.FS, string) ([]*models.MediaFile, error) {
		return nil, errors.New("synthetic directory read failure")
	}
	if err := FullScan(volumeDir); err == nil || !strings.Contains(err.Error(), "synthetic directory read failure") {
		t.Fatalf("FullScan error = %v, want synthetic read failure", err)
	}

	u, p, m := counts(t)
	if u != 1 || p != 1 || m != 1 {
		t.Fatalf("after read error counts users=%d posts=%d media=%d; old index was not preserved", u, p, m)
	}
}

func TestFullScanBusyAndEmptyVolume(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	writeUserDir(t, volumeDir, "UID9_丁_发布作品", "2026-03-03 10.00.00-图集-丁-图片.png")

	original := parser.CollectMediaFilesFrom
	entered := make(chan struct{})
	release := make(chan struct{})
	collectMediaFiles = func(volumeFS fs.FS, dir string) ([]*models.MediaFile, error) {
		close(entered)
		<-release
		return original(volumeFS, dir)
	}

	done := make(chan error, 1)
	go func() { done <- FullScan(volumeDir) }()
	<-entered
	if err := FullScan(volumeDir); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent FullScan error = %v, want ErrBusy", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first FullScan: %v", err)
	}

	// An empty (but valid) volume is a successful scan with an empty index.
	collectMediaFiles = original
	if err := os.RemoveAll(filepath.Join(volumeDir, "UID9_丁_发布作品")); err != nil {
		t.Fatal(err)
	}
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("empty-volume FullScan: %v", err)
	}
	u, p, m := counts(t)
	if u != 0 || p != 0 || m != 0 {
		t.Fatalf("empty volume counts users=%d posts=%d media=%d", u, p, m)
	}
}

// A second connection must be able to write while FullScan is reading a user
// directory. If the write transaction were already open, this INSERT would
// block on SQLite's write lock until the context deadline.
func TestFullScanCollectsMediaOutsideWriteTransaction(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	writeUserDir(t, volumeDir, "UID11_戊_发布作品", "2026-04-04 10.00.00-图集-戊-图片.png")

	if _, err := db.DB.Exec("CREATE TABLE write_probe (value INT)"); err != nil {
		t.Fatal(err)
	}
	original := parser.CollectMediaFilesFrom
	collectMediaFiles = func(volumeFS fs.FS, dir string) ([]*models.MediaFile, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if _, err := db.DB.ExecContext(ctx,
			"INSERT INTO write_probe VALUES (1)"); err != nil {
			t.Errorf("write probe during directory read failed (directory read appears to be inside the write transaction): %v", err)
		}
		return original(volumeFS, dir)
	}
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("FullScan: %v", err)
	}

	u, p, m := counts(t)
	if u != 1 || p != 1 || m != 1 {
		t.Fatalf("counts users=%d posts=%d media=%d, want 1/1/1", u, p, m)
	}
	var usersCount, postsCount int
	if err := db.DB.QueryRow("SELECT users_count, posts_count FROM sync_log ORDER BY id DESC LIMIT 1").
		Scan(&usersCount, &postsCount); err != nil {
		t.Fatal(err)
	}
	if usersCount != 1 || postsCount != 1 {
		t.Fatalf("sync_log users=%d posts=%d, want 1/1", usersCount, postsCount)
	}
}

// Cancellation while directory reading is still in progress must return the
// context error without touching the existing index.
func TestFullScanContextCanceledBeforeWritePreservesOldIndex(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	writeUserDir(t, volumeDir, "UID13_庚_发布作品", "2026-05-05 10.00.00-图集-庚-图片.png")
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("initial FullScan: %v", err)
	}

	markDirectoryChanged(t, volumeDir, "UID13_庚_发布作品")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	original := parser.CollectMediaFilesFrom
	collectMediaFiles = func(volumeFS fs.FS, dir string) ([]*models.MediaFile, error) {
		files, err := original(volumeFS, dir)
		cancel()
		return files, err
	}
	if err := FullScanContext(ctx, volumeDir); !errors.Is(err, context.Canceled) {
		t.Fatalf("FullScanContext error = %v, want context.Canceled", err)
	}

	u, p, m := counts(t)
	if u != 1 || p != 1 || m != 1 {
		t.Fatalf("after canceled scan counts users=%d posts=%d media=%d; old index was not preserved", u, p, m)
	}
}

// A failure while inserting rows must roll the whole transaction back, leaving
// the previous index untouched and no partial rows behind.
func TestFullScanWriteErrorRollsBackOldIndex(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	writeUserDir(t, volumeDir, "UID15_辛_发布作品", "2026-06-06 10.00.00-图集-辛-图片.png")
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("initial FullScan: %v", err)
	}

	if _, err := db.DB.Exec(`
		CREATE TRIGGER fail_sync_media BEFORE INSERT ON media
		WHEN NEW.filename LIKE '%触发失败%'
		BEGIN
			SELECT RAISE(ABORT, 'synthetic insert failure');
		END
	`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	t.Cleanup(func() { _, _ = db.DB.Exec("DROP TRIGGER IF EXISTS fail_sync_media") })

	writeUserDir(t, volumeDir, "UID15_辛_发布作品", "2026-06-07 10.00.00-图集-辛-触发失败.png")
	markDirectoryChanged(t, volumeDir, "UID15_辛_发布作品")
	if err := FullScan(volumeDir); err == nil || !strings.Contains(err.Error(), "synthetic insert failure") {
		t.Fatalf("FullScan error = %v, want synthetic insert failure", err)
	}

	u, p, m := counts(t)
	if u != 1 || p != 1 || m != 1 {
		t.Fatalf("after write error counts users=%d posts=%d media=%d; old index was not preserved", u, p, m)
	}
	var filename string
	if err := db.DB.QueryRow("SELECT filename FROM media").Scan(&filename); err != nil {
		t.Fatal(err)
	}
	if filename != "2026-06-06 10.00.00-图集-辛-图片.png" {
		t.Fatalf("old media filename = %q, want original", filename)
	}
}

func markDirectoryChanged(t *testing.T, root, name string) {
	t.Helper()
	path := filepath.Join(root, name)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	mtime := info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestScanKeepsUnchangedRowsAcrossReopen(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	const first = "UID401_己_发布作品"
	const second = "UID402_庚_发布作品"
	writeUserDir(t, volumeDir, first, "2026-05-05 10.00.00-图集-己-图片.png")
	writeUserDir(t, volumeDir, second, "2026-05-05 10.00.00-图集-庚-图片.png")
	if err := FullScan(volumeDir); err != nil {
		t.Fatal(err)
	}
	var original int64
	if err := db.DB.QueryRow("SELECT id FROM posts WHERE uid = '401'").Scan(&original); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := db.Init(filepath.Join(filepath.Dir(volumeDir), "data # %.db")); err != nil {
		t.Fatal(err)
	}
	// Fail if the unchanged user's index is touched, even in the write phase.
	if _, err := db.DB.Exec(`CREATE TRIGGER keep_401 BEFORE DELETE ON posts WHEN OLD.uid = '401'
		BEGIN SELECT RAISE(ABORT, 'unchanged index was rewritten'); END`); err != nil {
		t.Fatal(err)
	}
	collectMediaFiles = func(volumeFS fs.FS, path string) ([]*models.MediaFile, error) {
		if filepath.Base(path) != second {
			return nil, fmt.Errorf("unexpected directory read: %s", path)
		}
		return parser.CollectMediaFilesFrom(volumeFS, path)
	}
	if err := FullScan(volumeDir); err != nil {
		t.Fatal(err)
	}
	writeUserDir(t, volumeDir, second, "2026-05-06 10.00.00-图集-庚-新图.png")
	markDirectoryChanged(t, volumeDir, second)
	if err := FullScan(volumeDir); err != nil {
		t.Fatal(err)
	}
	if u, p, m := counts(t); u != 2 || p != 3 || m != 3 {
		t.Fatalf("after change = %d/%d/%d, want 2/3/3", u, p, m)
	}
	if err := os.Rename(filepath.Join(volumeDir, second), filepath.Join(t.TempDir(), second)); err != nil {
		t.Fatal(err)
	}
	if err := FullScan(volumeDir); err != nil {
		t.Fatal(err)
	}
	if u, p, m := counts(t); u != 1 || p != 1 || m != 1 {
		t.Fatalf("after removal = %d/%d/%d, want 1/1/1", u, p, m)
	}
	var retained int64
	if err := db.DB.QueryRow("SELECT id FROM posts WHERE uid = '401'").Scan(&retained); err != nil || retained != original {
		t.Fatalf("unchanged ID = %d, err = %v; want %d", retained, err, original)
	}
	var states int
	if err := db.DB.QueryRow("SELECT COUNT(*) FROM scan_index_state").Scan(&states); err != nil || states != 1 {
		t.Fatalf("scan states = %d, err = %v; want 1", states, err)
	}
}

func TestScanRebuildsWhenDirectoryTimestampWasRestored(t *testing.T) {
	volume := setupSyncEnv(t)
	const name = "UID403_己_发布作品"
	writeUserDir(t, volume, name, "2026-05-05 10.00.00-图集-己-旧.png")
	path := filepath.Join(volume, name)
	mtime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	writeUserDir(t, volume, name, "2026-05-06 10.00.00-图集-己-新.png")
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	if _, p, _ := counts(t); p != 1 {
		t.Fatalf("incremental posts = %d, want 1", p)
	}
	if err := RebuildContext(context.Background(), volume); err != nil {
		t.Fatal(err)
	}
	if _, p, _ := counts(t); p != 2 {
		t.Fatalf("rebuilt posts = %d, want 2", p)
	}
}

func TestRedundantIndexMigrationPreservesIncrementalScan(t *testing.T) {
	volume := setupSyncEnv(t)
	writeUserDir(t, volume, "UID403_己_发布作品", "2026-05-05 10.00.00-图集-己-图片.png")
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	// Recreate the prior release's indexes on an otherwise current database.
	if _, err := db.DB.Exec(`CREATE INDEX idx_posts_time ON posts(uid, create_time DESC);
		CREATE INDEX idx_posts_create_time ON posts(create_time DESC);`); err != nil {
		t.Fatal(err)
	}
	postID := func() int64 {
		t.Helper()
		var id int64
		if err := db.DB.QueryRow(`SELECT id FROM posts WHERE uid = '403'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	originalID := postID()
	db.Close()
	if err := db.Init(filepath.Join(filepath.Dir(volume), "data # %.db")); err != nil {
		t.Fatal(err)
	}
	reads := 0
	collectMediaFiles = func(volumeFS fs.FS, path string) ([]*models.MediaFile, error) {
		reads++
		return parser.CollectMediaFilesFrom(volumeFS, path)
	}
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	if id := postID(); reads != 0 || id != originalID {
		t.Fatalf("upgrade reindexed unchanged user: reads=%d, id=%d, want 0/%d", reads, id, originalID)
	}
	if err := RebuildContext(t.Context(), volume); err != nil {
		t.Fatal(err)
	}
	if u, p, m := counts(t); reads != 1 || u != 1 || p != 1 || m != 1 {
		t.Fatalf("forced rebuild reads=%d, counts=%d/%d/%d, want 1 and 1/1/1", reads, u, p, m)
	}
}

func TestScanRebuildsLegacyIndexWithoutTrustingJSON(t *testing.T) {
	volume := setupSyncEnv(t)
	const name = "UID404_己_发布作品"
	writeUserDir(t, volume, name, "2026-05-05 10.00.00-图集-己-图片.png")
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`DROP TABLE scan_index_state;
		CREATE TABLE scan_state (uid TEXT PRIMARY KEY, dir_name TEXT NOT NULL,
			dir_path TEXT NOT NULL, dir_mtime_ns INTEGER NOT NULL, posts_json TEXT NOT NULL,
			media_files INTEGER NOT NULL DEFAULT 0);
		INSERT INTO scan_state SELECT uid, dir_name, dir_path, 0, '[]', 0 FROM users`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := db.Init(filepath.Join(filepath.Dir(volume), "data # %.db")); err != nil {
		t.Fatal(err)
	}
	if u, p, m := counts(t); u != 1 || p != 1 || m != 1 {
		t.Fatalf("migration changed existing index: %d/%d/%d", u, p, m)
	}
	reads := 0
	collectMediaFiles = func(volumeFS fs.FS, path string) ([]*models.MediaFile, error) {
		reads++
		return parser.CollectMediaFilesFrom(volumeFS, path)
	}
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Fatalf("legacy directory reads = %d, want 1", reads)
	}
	if u, p, m := counts(t); u != 1 || p != 1 || m != 1 {
		t.Fatalf("rebuilt legacy index = %d/%d/%d, want 1/1/1", u, p, m)
	}
}

// Repeated full scans must produce the same logical rows and sync-log counts,
// including users with no posts and posts with multiple media parts.
func TestFullScanResultsAndCountsAreStable(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	writeUserDir(t, volumeDir, "UID200_甲_发布作品",
		"2026-01-01 00.00.00-图集-甲-双图_2.png",
		"2026-01-01 00.00.00-图集-甲-双图_1.png",
		"2026-01-02 00.00.00-视频-甲-视频.mp4",
	)
	writeUserDir(t, volumeDir, "UID100_乙_发布作品", "2026-01-03 00.00.00-图集-乙-单图.png")
	writeUserDir(t, volumeDir, "UID300_丙_发布作品")

	const fingerprintQuery = `
		SELECT u.uid, u.nickname, u.dir_name,
		       (SELECT COUNT(*) FROM posts p WHERE p.uid = u.uid),
		       COALESCE((SELECT group_concat(p.aweme_id || ':' || m.filename, '|')
		                 FROM posts p JOIN media m ON m.post_id = p.id
		                 WHERE p.uid = u.uid ORDER BY p.id, m.id), '')
		FROM users u ORDER BY u.uid
	`
	fingerprint := func() []string {
		rows, err := db.DB.Query(fingerprintQuery)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var uid, nickname, dirName, files string
			var postCount int
			if err := rows.Scan(&uid, &nickname, &dirName, &postCount, &files); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s|%s|%s|%d|%s", uid, nickname, dirName, postCount, files))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("first FullScan: %v", err)
	}
	first := fingerprint()
	if len(first) != 3 {
		t.Fatalf("user rows = %d, want 3", len(first))
	}
	u, p, m := counts(t)
	if u != 3 || p != 3 || m != 4 {
		t.Fatalf("counts users=%d posts=%d media=%d, want 3/3/4", u, p, m)
	}

	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("second FullScan: %v", err)
	}
	second := fingerprint()
	if strings.Join(first, "\n") != strings.Join(second, "\n") {
		t.Fatalf("re-sync changed rows:\nfirst:\n%s\nsecond:\n%s", strings.Join(first, "\n"), strings.Join(second, "\n"))
	}
	u, p, m = counts(t)
	if u != 3 || p != 3 || m != 4 {
		t.Fatalf("after re-sync counts users=%d posts=%d media=%d, want 3/3/4", u, p, m)
	}

	rows, err := db.DB.Query("SELECT users_count, posts_count FROM sync_log ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var logCount int
	for rows.Next() {
		var usersCount, postsCount int
		if err := rows.Scan(&usersCount, &postsCount); err != nil {
			t.Fatal(err)
		}
		if usersCount != 3 || postsCount != 3 {
			t.Fatalf("sync_log entry users=%d posts=%d, want 3/3", usersCount, postsCount)
		}
		logCount++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if logCount != 2 {
		t.Fatalf("sync_log rows = %d, want 2", logCount)
	}
}

// BenchmarkFullScan measures a full read+parse+write cycle over a synthetic
// volume with multiple users and multi-media posts.
func BenchmarkFullScan(b *testing.B) {
	root := b.TempDir()
	volumeDir := filepath.Join(root, "volume")
	if err := os.MkdirAll(volumeDir, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := db.Init(filepath.Join(root, "data.db")); err != nil {
		b.Fatalf("db.Init: %v", err)
	}
	defer db.Close()

	const userCount = 10
	const postsPerUser = 10
	const mediaPerPost = 3
	for u := 0; u < userCount; u++ {
		dir := filepath.Join(volumeDir, fmt.Sprintf("UID%d_用户%d_发布作品", 1000+u, u))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		for p := 0; p < postsPerUser; p++ {
			for m := 0; m < mediaPerPost; m++ {
				name := fmt.Sprintf("2026-01-%02d 10.00.00-图集-用户%d-作品%d_%d.png", p+1, u, p, m+1)
				if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
					b.Fatal(err)
				}
			}
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := RebuildContext(context.Background(), volumeDir); err != nil {
			b.Fatalf("FullScan: %v", err)
		}
	}
}

// BenchmarkFullScanCached measures a repeated scan where user directories are
// unchanged and the index remains untouched.
func BenchmarkFullScanCached(b *testing.B) {
	root := b.TempDir()
	volumeDir := filepath.Join(root, "volume")
	if err := os.MkdirAll(volumeDir, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := db.Init(filepath.Join(root, "data.db")); err != nil {
		b.Fatalf("db.Init: %v", err)
	}
	defer db.Close()

	for u := 0; u < 10; u++ {
		dir := filepath.Join(volumeDir, fmt.Sprintf("UID%d_用户%d_发布作品", 1000+u, u))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		for p := 0; p < 10; p++ {
			for m := 0; m < 3; m++ {
				name := fmt.Sprintf("2026-01-%02d 10.00.00-图集-用户%d-作品%d_%d.png", p+1, u, p, m+1)
				if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	if err := FullScan(volumeDir); err != nil {
		b.Fatalf("warmup FullScan: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := FullScan(volumeDir); err != nil {
			b.Fatalf("FullScan: %v", err)
		}
	}
}

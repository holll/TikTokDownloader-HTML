package sync

import (
	"context"
	"errors"
	"fmt"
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

	collectMediaFiles = func(string) ([]*models.MediaFile, error) {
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

	original := parser.CollectMediaFilesChecked
	entered := make(chan struct{})
	release := make(chan struct{})
	collectMediaFiles = func(dir string) ([]*models.MediaFile, error) {
		close(entered)
		<-release
		return original(dir)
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

	original := parser.CollectMediaFilesChecked
	collectMediaFiles = func(dir string) ([]*models.MediaFile, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if _, err := db.DB.ExecContext(ctx,
			"INSERT INTO sync_log (scanned_at, users_count, posts_count) VALUES ('outside-tx-probe', 0, 0)"); err != nil {
			t.Errorf("write probe during directory read failed (directory read appears to be inside the write transaction): %v", err)
		}
		return original(dir)
	}
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("FullScan: %v", err)
	}
	if _, err := db.DB.Exec("DELETE FROM sync_log WHERE scanned_at = 'outside-tx-probe'"); err != nil {
		t.Fatal(err)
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

	ctx, cancel := context.WithCancel(context.Background())
	original := parser.CollectMediaFilesChecked
	collectMediaFiles = func(dir string) ([]*models.MediaFile, error) {
		files, err := original(dir)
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
		if err := FullScan(volumeDir); err != nil {
			b.Fatalf("FullScan: %v", err)
		}
	}
}

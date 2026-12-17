package sync

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestFullScanDuplicateUIDPreservesOldIndex(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	first := "UID123_甲_发布作品"
	writeUserDir(t, volumeDir, first, "2026-01-01 00.00.00-图集-甲-图片.png")

	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("initial FullScan: %v", err)
	}
	u, p, m := counts(t)
	if u != 1 || p != 1 || m != 1 {
		t.Fatalf("initial counts users=%d posts=%d media=%d", u, p, m)
	}

	// A second directory claiming the same UID makes the mapping ambiguous.
	second := "UID123_乙_发布作品"
	writeUserDir(t, volumeDir, second, "2026-01-02 00.00.00-视频-乙-视频.mp4")
	err := FullScan(volumeDir)
	if err == nil || !strings.Contains(err.Error(), "duplicate UID 123") {
		t.Fatalf("duplicate FullScan error = %v", err)
	}

	u, p, m = counts(t)
	if u != 1 || p != 1 || m != 1 {
		t.Fatalf("after duplicate counts users=%d posts=%d media=%d; old index was not preserved", u, p, m)
	}
	var dirName string
	if err := db.DB.QueryRow("SELECT dir_name FROM users WHERE uid = '123'").Scan(&dirName); err != nil {
		t.Fatal(err)
	}
	if dirName != first {
		t.Fatalf("stored dir_name = %q, want original %q", dirName, first)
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

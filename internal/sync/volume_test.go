package sync

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/models"
	"TikTokDownloader-HTML/internal/parser"
)

func writeVolumeMarker(t *testing.T, volume, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(volume, volumeMarkerName), []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestVolumeGuardPreservesIndexUntilDiskReturns(t *testing.T) {
	volume := setupSyncEnv(t)
	t.Setenv("VOLUME_MARKER", "n1-archive")
	writeVolumeMarker(t, volume, "n1-archive")
	writeUserDir(t, volume, "UID51_甲_发布作品", "2026-01-01 00.00.00-图集-甲-旧.png")
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	primeReadCache(t)
	invalidations := db.GetReadCacheStats().Invalidations
	logCount := func() int {
		t.Helper()
		var n int
		if err := db.DB.QueryRow("SELECT COUNT(*) FROM sync_log").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	disk := filepath.Join(filepath.Dir(volume), "detached-volume")
	if err := os.Rename(volume, disk); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(volume, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, scan := range []struct {
		name string
		run  func(context.Context, string) error
	}{
		{"incremental", FullScanContext},
		{"full", RebuildContext},
	} {
		t.Run(scan.name, func(t *testing.T) {
			if err := scan.run(t.Context(), volume); !errors.Is(err, ErrVolumeUnavailable) {
				t.Fatalf("scan on bare mount point = %v", err)
			}
		})
	}
	RunInitialSync(t.Context(), volume)
	writeVolumeMarker(t, volume, "other-disk")
	if err := RebuildContext(t.Context(), volume); !errors.Is(err, ErrVolumeUnavailable) {
		t.Fatalf("rebuild with wrong disk = %v", err)
	}
	if u, p, m := counts(t); u != 1 || p != 1 || m != 1 || logCount() != 1 {
		t.Fatalf("blocked scans changed index/log: %d/%d/%d, log=%d", u, p, m, logCount())
	}
	if got := db.GetReadCacheStats().Invalidations; got != invalidations {
		t.Fatalf("blocked scans invalidated the read cache: %d, want %d", got, invalidations)
	}

	writeUserDir(t, disk, "UID52_乙_发布作品", "2026-01-02 00.00.00-图集-乙-新.png")
	if err := os.Rename(volume, filepath.Join(filepath.Dir(volume), "bare-mount")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(disk, volume); err != nil {
		t.Fatal(err)
	}
	if err := FullScan(volume); err != nil {
		t.Fatalf("scan after reconnect: %v", err)
	}
	if u, p, m := counts(t); u != 2 || p != 2 || m != 2 || logCount() != 2 {
		t.Fatalf("reconnect scan counts %d/%d/%d, log=%d", u, p, m, logCount())
	}
}

func TestVolumeGuardRejectsMountSwitchDuringScan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows prevents renaming an open archive root")
	}
	volume := setupSyncEnv(t)
	t.Setenv("VOLUME_MARKER", "n1-archive")
	writeVolumeMarker(t, volume, "n1-archive")
	const author = "UID61_甲_发布作品"
	writeUserDir(t, volume, author, "2026-01-01 00.00.00-图集-甲-旧.png")
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	writeUserDir(t, volume, author, "2026-01-02 00.00.00-图集-甲-新.png")
	collectMediaFiles = func(openVolume fs.FS, dirName string) ([]*models.MediaFile, error) {
		if err := os.Rename(volume, filepath.Join(filepath.Dir(volume), "previous-volume")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(volume, 0o700); err != nil {
			t.Fatal(err)
		}
		// Even a copied marker must not let a replacement root commit the plan.
		writeVolumeMarker(t, volume, "n1-archive")
		files, err := parser.CollectMediaFilesFrom(openVolume, dirName)
		if err != nil || len(files) != 2 {
			t.Fatalf("scan did not read the pinned archive: %d, %v", len(files), err)
		}
		return files, err
	}
	if err := RebuildContext(t.Context(), volume); !errors.Is(err, ErrVolumeUnavailable) {
		t.Fatalf("rebuild after root changed = %v", err)
	}
	if u, p, m := counts(t); u != 1 || p != 1 || m != 1 {
		t.Fatalf("aborted rebuild changed index: %d/%d/%d", u, p, m)
	}
}

func TestVolumeGuardRejectsMarkerSymlink(t *testing.T) {
	volume := setupSyncEnv(t)
	t.Setenv("VOLUME_MARKER", "n1-archive")
	name := filepath.Join(volume, "wrong-location")
	if err := os.WriteFile(name, []byte("n1-archive\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(name, filepath.Join(volume, volumeMarkerName)); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create symbolic link: %v", err)
		}
		t.Fatal(err)
	}
	if err := FullScan(volume); !errors.Is(err, ErrVolumeUnavailable) {
		t.Fatalf("scan with a symlink marker = %v", err)
	}
}

func TestVolumeGuardAllowsGenuinelyEmptyArchive(t *testing.T) {
	volume := setupSyncEnv(t)
	t.Setenv("VOLUME_MARKER", "empty-archive")
	writeVolumeMarker(t, volume, "empty-archive")
	const author = "UID71_甲_发布作品"
	writeUserDir(t, volume, author, "2026-01-01 00.00.00-图集-甲-图片.png")
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(volume, author), filepath.Join(filepath.Dir(volume), author)); err != nil {
		t.Fatal(err)
	}
	if err := FullScan(volume); err != nil {
		t.Fatalf("correct volume without users should still reconcile: %v", err)
	}
	if u, p, m := counts(t); u != 0 || p != 0 || m != 0 {
		t.Fatalf("empty marked volume counts %d/%d/%d", u, p, m)
	}
}

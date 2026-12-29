package sync

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/models"
	"TikTokDownloader-HTML/internal/parser"
)

func cachedUsers(t *testing.T) []string {
	t.Helper()
	users, err := db.ListUsersContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	uids := make([]string, 0, len(users))
	for _, u := range users {
		uids = append(uids, u.UID)
	}
	return uids
}

func primeReadCache(t *testing.T) {
	t.Helper()
	cachedUsers(t)
	cachedUsers(t)
	stats := db.GetReadCacheStats()
	if stats.Hits == 0 || stats.Entries == 0 {
		t.Fatalf("read cache was not primed: %+v", stats)
	}
}

func TestFullScanSuccessInvalidatesReadCache(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	writeUserDir(t, volumeDir, "UID301_甲_发布作品", "2026-01-01 00.00.00-图集-甲-图片.png")
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("initial FullScan: %v", err)
	}

	before := db.GetReadCacheStats()
	if uids := cachedUsers(t); len(uids) != 1 || uids[0] != "301" {
		t.Fatalf("cached users = %v, want [301]", uids)
	}
	if uids := cachedUsers(t); len(uids) != 1 || uids[0] != "301" {
		t.Fatalf("cached users = %v, want [301]", uids)
	}
	primed := db.GetReadCacheStats()
	if primed.Hits != before.Hits+1 || primed.Misses != before.Misses+1 {
		t.Fatalf("cache stats before scan = %+v, before first read = %+v", primed, before)
	}

	writeUserDir(t, volumeDir, "UID302_乙_发布作品", "2026-01-02 00.00.00-图集-乙-图片.png")
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("second FullScan: %v", err)
	}

	afterScan := db.GetReadCacheStats()
	if afterScan.Invalidations != primed.Invalidations+1 {
		t.Fatalf("successful FullScan invalidations = %d, want %d", afterScan.Invalidations, primed.Invalidations+1)
	}
	if afterScan.Entries != 0 {
		t.Fatalf("successful FullScan left %d cache entries, want 0", afterScan.Entries)
	}

	// A read after the commit must observe the new index, not the stale entry.
	uids := cachedUsers(t)
	if len(uids) != 2 || !strings.Contains(strings.Join(uids, ","), "301") || !strings.Contains(strings.Join(uids, ","), "302") {
		t.Fatalf("users after successful rescan = %v, want 301 and 302", uids)
	}
	if stats := db.GetReadCacheStats(); stats.Misses != afterScan.Misses+1 {
		t.Fatalf("post-invalidation read stats = %+v, after scan = %+v; want a miss", stats, afterScan)
	}
}

func TestFailedFullScanPreservesReadCache(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	writeUserDir(t, volumeDir, "UID303_丙_发布作品", "2026-02-02 10.00.00-图集-丙-图片.png")
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("initial FullScan: %v", err)
	}
	markDirectoryChanged(t, volumeDir, "UID303_丙_发布作品")
	primeReadCache(t)
	before := db.GetReadCacheStats()

	collectMediaFiles = func(fs.FS, string) ([]*models.MediaFile, error) {
		return nil, errors.New("synthetic cache failure")
	}
	if err := FullScan(volumeDir); err == nil || !strings.Contains(err.Error(), "synthetic cache failure") {
		t.Fatalf("FullScan error = %v, want synthetic failure", err)
	}

	after := db.GetReadCacheStats()
	if after.Invalidations != before.Invalidations {
		t.Fatalf("failed FullScan invalidated cache: invalidations=%d, before=%d", after.Invalidations, before.Invalidations)
	}
	if after.Entries != before.Entries {
		t.Fatalf("failed FullScan changed entries: entries=%d, before=%d", after.Entries, before.Entries)
	}
	if uids := cachedUsers(t); len(uids) != 1 || uids[0] != "303" {
		t.Fatalf("users after failed scan = %v, want cached [303]", uids)
	}
	if final := db.GetReadCacheStats(); final.Hits != before.Hits+1 {
		t.Fatalf("read after failed scan did not hit cache: stats=%+v, before=%+v", final, before)
	}
}

func TestCanceledFullScanPreservesReadCache(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	writeUserDir(t, volumeDir, "UID304_丁_发布作品", "2026-03-03 10.00.00-图集-丁-图片.png")
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("initial FullScan: %v", err)
	}
	markDirectoryChanged(t, volumeDir, "UID304_丁_发布作品")
	primeReadCache(t)
	before := db.GetReadCacheStats()

	ctx, cancel := context.WithCancel(context.Background())
	original := parser.CollectMediaFilesFrom
	collectMediaFiles = func(volumeFS fs.FS, dir string) ([]*models.MediaFile, error) {
		files, err := original(volumeFS, dir)
		cancel()
		return files, err
	}
	if err := FullScanContext(ctx, volumeDir); !errors.Is(err, context.Canceled) {
		t.Fatalf("FullScanContext error = %v, want context.Canceled", err)
	}

	after := db.GetReadCacheStats()
	if after.Invalidations != before.Invalidations {
		t.Fatalf("canceled FullScan invalidated cache: invalidations=%d, before=%d", after.Invalidations, before.Invalidations)
	}
	if after.Entries != before.Entries {
		t.Fatalf("canceled FullScan changed entries: entries=%d, before=%d", after.Entries, before.Entries)
	}
	if uids := cachedUsers(t); len(uids) != 1 || uids[0] != "304" {
		t.Fatalf("users after canceled scan = %v, want cached [304]", uids)
	}
	if final := db.GetReadCacheStats(); final.Hits != before.Hits+1 {
		t.Fatalf("read after canceled scan did not hit cache: stats=%+v, before=%+v", final, before)
	}
}

func TestBusyFullScanPreservesReadCache(t *testing.T) {
	volumeDir := setupSyncEnv(t)
	writeUserDir(t, volumeDir, "UID305_戊_发布作品", "2026-04-04 10.00.00-图集-戊-图片.png")
	if err := FullScan(volumeDir); err != nil {
		t.Fatalf("initial FullScan: %v", err)
	}
	markDirectoryChanged(t, volumeDir, "UID305_戊_发布作品")
	primeReadCache(t)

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

	before := db.GetReadCacheStats()
	if err := FullScan(volumeDir); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent FullScan error = %v, want ErrBusy", err)
	}
	after := db.GetReadCacheStats()
	if after.Invalidations != before.Invalidations {
		t.Fatalf("ErrBusy invalidated cache: invalidations=%d, before=%d", after.Invalidations, before.Invalidations)
	}
	if after.Entries != before.Entries {
		t.Fatalf("ErrBusy changed entries: entries=%d, before=%d", after.Entries, before.Entries)
	}
	if uids := cachedUsers(t); len(uids) != 1 || uids[0] != "305" {
		t.Fatalf("users during busy scan = %v, want cached [305]", uids)
	}

	// Once the in-flight scan commits, it must invalidate the cache.
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first FullScan: %v", err)
	}
	committed := db.GetReadCacheStats()
	if committed.Invalidations != before.Invalidations+1 {
		t.Fatalf("committed scan invalidations = %d, want %d", committed.Invalidations, before.Invalidations+1)
	}
}

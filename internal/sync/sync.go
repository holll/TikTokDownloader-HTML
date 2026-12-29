package sync

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	gosync "sync"
	"time"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/models"
	"TikTokDownloader-HTML/internal/parser"
	"TikTokDownloader-HTML/internal/scanner"
)

// ErrBusy is returned when another scan is active or commits during planning.
var ErrBusy = errors.New("sync already in progress")

var scanMu gosync.Mutex

// Tests can inject directory/profile read failures and cancellation here.
var (
	collectMediaFiles = parser.CollectMediaFilesFrom
	readProfile       = scanner.ReadProfile
)

// Bump this when filename parsing, post grouping or sidecar imports change.
const scanIndexVersion = 3

type scanUser struct {
	user    scanner.UserInfo
	profile *models.UserProfile
	state   db.ScanState
	posts   []models.Post
	rebuild bool
	sameDir bool
}

// FullScan reconciles the entire volume, rebuilding only changed user indexes.
func FullScan(volumeDir string) error {
	return FullScanContext(context.Background(), volumeDir)
}

// FullScanContext reconciles the volume with cancellation.
func FullScanContext(ctx context.Context, volumeDir string) error {
	return scan(ctx, volumeDir, false)
}

// RebuildContext bypasses directory mtime checks, for restored timestamps or
// filesystems that do not reliably report changes to directory entries.
func RebuildContext(ctx context.Context, volumeDir string) error {
	return scan(ctx, volumeDir, true)
}

func scan(ctx context.Context, volumeDir string, force bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !scanMu.TryLock() {
		log.Println("[sync] 已有扫描正在进行，拒绝并发扫描")
		return ErrBusy
	}
	defer scanMu.Unlock()

	started := time.Now()
	configuredMarker := os.Getenv("VOLUME_MARKER")
	marker := strings.TrimSpace(configuredMarker)
	if configuredMarker != "" && (marker == "" || len(marker) > maxMarkerIDBytes || strings.ContainsAny(marker, "\r\n\x00")) {
		return fmt.Errorf("%w: VOLUME_MARKER must be a non-empty single-line ID of at most %d bytes", ErrVolumeUnavailable, maxMarkerIDBytes)
	}
	volumeDir, err := filepath.Abs(volumeDir)
	if err != nil {
		return fmt.Errorf("resolve archive root: %w", err)
	}
	volume, err := os.OpenRoot(volumeDir)
	if err != nil {
		if marker != "" {
			return fmt.Errorf("%w: cannot open archive root: %v", ErrVolumeUnavailable, err)
		}
		return fmt.Errorf("open archive root: %w", err)
	}
	defer volume.Close()
	var volumeInfo os.FileInfo
	if marker != "" {
		if err := verifyVolumeMarker(volume, marker); err != nil {
			return err
		}
		volumeInfo, err = volume.Stat(".")
		if err != nil {
			return fmt.Errorf("%w: cannot stat archive root: %v", ErrVolumeUnavailable, err)
		}
	}
	d := db.DB
	const revisionQuery = "SELECT COALESCE(MAX(id), 0) FROM sync_log"
	var revision int64
	if err := d.QueryRowContext(ctx, revisionQuery).Scan(&revision); err != nil {
		return fmt.Errorf("read sync revision: %w", err)
	}
	states, err := db.LoadScanStates(ctx, d)
	if err != nil {
		return fmt.Errorf("load scan state: %w", err)
	}

	usersStarted := time.Now()
	users, err := scanner.ScanUsersRoot(volume, volumeDir)
	usersDuration := time.Since(usersStarted)
	if err != nil {
		return fmt.Errorf("scan user directories (old index preserved): %w", err)
	}
	volumeFS := volume.FS()

	// Cache hits use only metadata from directory enumeration, except for a
	// pending profile retry. Keep filesystem reads outside SQLite's write lock.
	plansStarted := time.Now()
	var plans []scanUser
	var totalPosts, totalMedia, rebuilt int
	for _, u := range users {
		if err := ctx.Err(); err != nil {
			return err
		}
		old := states[u.UID]
		delete(states, u.UID)
		sameDir := old.DirPath == u.DirPath && old.DirName == u.DirName
		rebuild := force || !sameDir || old.Nickname != u.Nickname ||
			old.Version != scanIndexVersion || old.DirMtimeNS != u.ModTime.UnixNano()
		if !rebuild && !old.ProfileRetry {
			totalPosts += old.PostsCount
			totalMedia += old.MediaFiles
			continue
		}
		p := scanUser{user: u, sameDir: sameDir, rebuild: rebuild, state: old}
		if rebuild {
			files, err := collectMediaFiles(volumeFS, u.DirName)
			if err != nil {
				return fmt.Errorf("read user directory %q: %w", u.DirName, err)
			}
			p.posts = parser.GroupPosts(files)
			p.state = db.ScanState{UID: u.UID, DirMtimeNS: u.ModTime.UnixNano(), Version: scanIndexVersion,
				PostsCount: len(p.posts), MediaFiles: len(files)}
			rebuilt++
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		profile, err := readProfile(volume, u)
		p.profile = profile
		p.state.ProfileRetry = err != nil && !errors.Is(err, scanner.ErrInvalidProfile)
		if err != nil {
			log.Printf("[sync] WARN 读取用户 %s 的 profile.json: %v (重试: %t)", u.UID, err, p.state.ProfileRetry)
		}
		info, err := volume.Lstat(u.DirName)
		if err != nil {
			return fmt.Errorf("verify user directory %q: %w", u.DirName, err)
		}
		if !info.IsDir() || !info.ModTime().Equal(u.ModTime) {
			return fmt.Errorf("user directory %q changed during scan; retry sync", u.DirName)
		}
		totalPosts += p.state.PostsCount
		totalMedia += p.state.MediaFiles
		if rebuild || !p.state.ProfileRetry {
			plans = append(plans, p)
		}
	}
	deleted := make([]string, 0, len(states))
	for uid := range states {
		deleted = append(deleted, uid)
	}
	sort.Strings(deleted)
	plansDuration := time.Since(plansStarted)

	if volumeInfo != nil {
		if err := verifyCurrentVolume(volumeDir, volumeInfo, marker); err != nil {
			return err
		}
	}
	dbStarted := time.Now()
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var currentRevision int64
	if err := tx.QueryRowContext(ctx, revisionQuery).Scan(&currentRevision); err != nil {
		return fmt.Errorf("check sync revision: %w", err)
	}
	if currentRevision != revision {
		return ErrBusy
	}

	deleteStarted := time.Now()
	for _, uid := range deleted {
		if err := db.DeleteIndexedUser(ctx, tx, uid); err != nil {
			return fmt.Errorf("remove indexed user %s: %w", uid, err)
		}
	}
	deleteDuration := time.Since(deleteStarted)

	writeStarted := time.Now()
	var writer *db.SyncWriter
	var rebuildDeleteDuration, insertDuration time.Duration
	if rebuilt > 0 {
		writer, err = db.NewSyncWriter(ctx, tx)
		if err != nil {
			return err
		}
		defer func() { _ = writer.Close() }()
	}
	for i := range plans {
		p := &plans[i]
		u := p.user
		if p.rebuild {
			// Preserve the old profile on a read failure only if the winning
			// directory is unchanged. A different directory gets a fresh index.
			removeIndex := db.DeleteIndexedUser
			if p.sameDir {
				removeIndex = db.DeleteIndexedPosts
			}
			deleteRebuildStarted := time.Now()
			if err := removeIndex(ctx, tx, u.UID); err != nil {
				return fmt.Errorf("replace indexed user %s: %w", u.UID, err)
			}
			rebuildDeleteDuration += time.Since(deleteRebuildStarted)
			insertStarted := time.Now()
			if err := writer.ReplaceUser(ctx, u.UID, u.Nickname, u.DirName, u.DirPath); err != nil {
				return err
			}
			for j := range p.posts {
				postID, err := writer.InsertPost(ctx, u.UID, &p.posts[j])
				if err != nil {
					return err
				}
				for k := range p.posts[j].Media {
					if err := writer.InsertMedia(ctx, postID, &p.posts[j].Media[k]); err != nil {
						return err
					}
				}
			}
			insertDuration += time.Since(insertStarted)
		}
		if !p.state.ProfileRetry {
			if p.profile != nil {
				if err := db.SaveUserProfile(ctx, tx, p.profile); err != nil {
					return fmt.Errorf("save profile uid=%s: %w", u.UID, err)
				}
			} else if err := db.DeleteUserProfile(ctx, tx, u.UID); err != nil {
				return fmt.Errorf("delete profile uid=%s: %w", u.UID, err)
			}
		}
		if err := db.SaveScanState(ctx, tx, p.state); err != nil {
			return fmt.Errorf("save scan state uid=%s: %w", u.UID, err)
		}
	}
	writeDuration := time.Since(writeStarted)
	if err := db.LogScan(ctx, tx, len(users), totalPosts); err != nil {
		return err
	}
	if volumeInfo != nil {
		if err := verifyCurrentVolume(volumeDir, volumeInfo, marker); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	commitStarted := time.Now()
	if err := tx.Commit(); err != nil {
		return err
	}
	commitDuration := time.Since(commitStarted)
	if len(plans)+len(deleted) > 0 {
		db.InvalidateReadCache()
	}

	log.Printf("[sync] 完成: %d 位用户, %d 条作品, %d 个媒体文件 (重建 %d, 补录资料 %d, 跳过 %d, 移除 %d; 目录 %s, 读取解析 %s, SQLite %s [删除 %s, 写入 %s (重建删除 %s, 插入 %s), 提交 %s], 总计 %s)",
		len(users), totalPosts, totalMedia, rebuilt, len(plans)-rebuilt, len(users)-len(plans), len(deleted), usersDuration.Round(time.Millisecond), plansDuration.Round(time.Millisecond), time.Since(dbStarted).Round(time.Millisecond), deleteDuration.Round(time.Millisecond), writeDuration.Round(time.Millisecond), rebuildDeleteDuration.Round(time.Millisecond), insertDuration.Round(time.Millisecond), commitDuration.Round(time.Millisecond), time.Since(started).Round(time.Millisecond))
	return nil
}

// RunInitialSync reconciles the volume at startup, even when the DB has data.
func RunInitialSync(ctx context.Context, volumeDir string) {
	empty, err := db.IsEmptyContext(ctx)
	if errors.Is(err, context.Canceled) {
		return
	}
	if err != nil {
		log.Printf("[sync] 检查数据库失败: %v", err)
		return
	}
	if empty {
		log.Println("[sync] 数据库为空，开始初始扫描...")
	} else {
		log.Println("[sync] 数据库已有数据，执行后台同步...")
	}
	if err := FullScanContext(ctx, volumeDir); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("[sync] 扫描失败: %v", err)
	}
}

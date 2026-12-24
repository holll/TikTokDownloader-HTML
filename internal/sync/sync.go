package sync

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	gosync "sync"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/models"
	"TikTokDownloader-HTML/internal/parser"
	"TikTokDownloader-HTML/internal/scanner"
)

// ErrBusy is returned when another full scan is already running.
var ErrBusy = errors.New("sync already in progress")

// scanMu serialises full scans across startup, periodic and manual triggers.
// TryLock is used so callers receive ErrBusy instead of queuing duplicate work.
var scanMu gosync.Mutex

// collectMediaFiles is a variable so tests can inject deterministic directory
// read failures; production always uses the real parser.
var collectMediaFiles = parser.CollectMediaFilesChecked

// scanUser is one fully-read and parsed user directory waiting to be written.
// All filesystem work happens before the write transaction starts, so SQLite's
// write lock is held only while clearing and inserting rows.
type scanUser struct {
	user  scanner.UserInfo
	posts []models.Post
}

// FullScan scans the Volume directory, parses all media files,
// and writes everything into the SQLite database inside a single transaction.
// Only one scan can run at a time; concurrent callers get ErrBusy.
func FullScan(volumeDir string) error {
	return FullScanContext(context.Background(), volumeDir)
}

// FullScanContext is FullScan with cancellation. Directory scanning and
// parsing happen before the transaction begins; if the context is canceled
// before that point the old index is never touched. Once the transaction has
// started, any error or cancellation rolls it back, so the previous index
// remains intact and no partial state is left behind.
func FullScanContext(ctx context.Context, volumeDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !scanMu.TryLock() {
		log.Println("[sync] 已有扫描正在进行，拒绝并发扫描")
		return ErrBusy
	}
	defer scanMu.Unlock()

	users, err := scanner.ScanUsers(volumeDir)
	if err != nil {
		log.Printf("[sync] 扫描用户目录失败，保留旧索引: %v", err)
		return err
	}

	// Read and parse every directory outside any database transaction. A
	// failure here returns before any write, leaving the old index untouched.
	plans := make([]scanUser, 0, len(users))
	for _, u := range users {
		if err := ctx.Err(); err != nil {
			log.Printf("[sync] 扫描已取消，保留旧索引: %v", err)
			return err
		}
		files, err := collectMediaFiles(filepath.Join(volumeDir, u.DirName))
		if err != nil {
			log.Printf("[sync] 读取用户目录失败，保留旧索引 uid=%s dir=%q: %v", u.UID, u.DirName, err)
			return fmt.Errorf("read user directory %q: %w", u.DirName, err)
		}
		plans = append(plans, scanUser{user: u, posts: parser.GroupPosts(files)})
	}

	if err := ctx.Err(); err != nil {
		log.Printf("[sync] 扫描已取消，保留旧索引: %v", err)
		return err
	}

	tx, err := db.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // safe no-op after Commit

	writer, err := db.NewSyncWriter(ctx, tx)
	if err != nil {
		return err
	}
	defer func() { _ = writer.Close() }()

	// Only now, with every directory read and parsed, replace the old index.
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := db.ClearAllContext(ctx, tx); err != nil {
		return err
	}

	totalPosts := 0
	for i := range plans {
		if err := ctx.Err(); err != nil {
			return err
		}
		u := plans[i].user
		if err := writer.ReplaceUser(ctx, u.UID, u.Nickname, u.DirName, u.DirPath); err != nil {
			return err
		}
		for j := range plans[i].posts {
			postID, err := writer.InsertPost(ctx, u.UID, &plans[i].posts[j])
			if err != nil {
				return err
			}
			for k := range plans[i].posts[j].Media {
				if err := writer.InsertMedia(ctx, postID, &plans[i].posts[j].Media[k]); err != nil {
					return err
				}
			}
			totalPosts++
		}
	}

	if err := writer.LogSync(ctx, len(users), totalPosts); err != nil {
		return err
	}

	// A cancellation before Commit must roll back rather than persist a
	// partially acknowledged sync for a client that is already gone.
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	// Only a committed scan publishes a new index. Failed, canceled and
	// rejected (ErrBusy) scans return above and keep existing cached reads.
	db.InvalidateReadCache()

	log.Printf("[sync] 完成: %d 位用户, %d 条作品", len(users), totalPosts)
	return nil
}

// RunInitialSync runs a full scan only if the database is empty.
func RunInitialSync(volumeDir string) {
	empty, err := db.IsEmpty()
	if err != nil {
		log.Printf("[sync] 检查数据库失败: %v", err)
		return
	}
	if empty {
		log.Println("[sync] 数据库为空，开始初始扫描...")
	} else {
		log.Println("[sync] 数据库已有数据，执行后台同步...")
	}
	if err := FullScan(volumeDir); err != nil {
		log.Printf("[sync] 扫描失败: %v", err)
	}
}

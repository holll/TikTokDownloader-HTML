package sync

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	gosync "sync"

	"TikTokDownloader-HTML/internal/db"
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

// FullScan scans the Volume directory, parses all media files,
// and writes everything into the SQLite database inside a single transaction.
// Only one scan can run at a time; concurrent callers get ErrBusy.
func FullScan(volumeDir string) error {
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

	tx, err := db.DB.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // safe no-op after Commit

	if err := db.ClearAll(tx); err != nil {
		return err
	}

	totalPosts := 0
	for _, u := range users {
		if err := db.ReplaceUser(tx, u.UID, u.Nickname, u.DirName, u.DirPath); err != nil {
			return err
		}

		files, err := collectMediaFiles(filepath.Join(volumeDir, u.DirName))
		if err != nil {
			// Returning before Commit rolls back the transaction, so the
			// previous index remains intact.
			log.Printf("[sync] 读取用户目录失败，回滚并保留旧索引 uid=%s dir=%q: %v", u.UID, u.DirName, err)
			return fmt.Errorf("read user directory %q: %w", u.DirName, err)
		}
		if len(files) == 0 {
			continue
		}

		posts := parser.GroupPosts(files)
		for i := range posts {
			postID, err := db.InsertPost(tx, u.UID, &posts[i])
			if err != nil {
				return err
			}
			for j := range posts[i].Media {
				if err := db.InsertMedia(tx, postID, &posts[i].Media[j]); err != nil {
					return err
				}
			}
			totalPosts++
		}
	}

	if err := db.LogSync(tx, len(users), totalPosts); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}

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

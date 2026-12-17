//go:build unix

package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/models"
)

func TestServeMediaRejectsFIFOWithoutBlocking(t *testing.T) {
	f := newMediaFixture(t, "2026-11-05 12.00.35-图集-北辰-样例.png", []byte("ok"))
	fifoName := "2026-11-05 12.00.38-图集-北辰-管道.png"
	if err := syscall.Mkfifo(filepath.Join(f.root, f.dirName, fifoName), 0o644); err != nil {
		t.Skipf("mkfifo not supported: %v", err)
	}
	tx, err := db.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	var postID int64
	if err := tx.QueryRow("SELECT id FROM posts LIMIT 1").Scan(&postID); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertMedia(tx, postID, &models.Media{Type: "image", Filename: fifoName, Part: 2}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, f.mediaURL(f.uid, fifoName), nil)
	w := httptest.NewRecorder()
	f.router().ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("FIFO status = %d, want 404", w.Code)
	}
	if _, err := os.Stat(filepath.Join(f.root, f.dirName, fifoName)); err != nil {
		t.Fatal(err)
	}
}

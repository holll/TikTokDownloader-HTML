package admin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"TikTokDownloader-HTML/internal/db"
)

func TestCDNWarmBatchCycleAndPersistence(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "archive.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	seed := `INSERT INTO users(uid, nickname, dir_name, dir_path) VALUES ('42', 'A', 'UID42_A_发布作品', 'unused');
		INSERT INTO posts(uid, aweme_id, create_time, create_time_display, media_type, media_type_cn)
		VALUES ('42','a','','','video',''), ('42','b','','','video','');
		INSERT INTO media(post_id,type,filename) VALUES (1,'video','01 片%#?.mp4'), (2,'video','01 片%#?.mp4'),
			(1,'image','02.jpg'), (1,'image','03.jpg'), (1,'image','../invalid.jpg');`
	if _, err := d.ExecContext(ctx, seed); err != nil {
		t.Fatal(err)
	}
	type request struct{ method, target, auth, mediaRange string }
	requests := make(chan request, 20)
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- request{r.Method, r.RequestURI, r.Header.Get("Authorization"), r.Header.Get("Range")}
		if r.URL.Path == "/media/42/02.jpg" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		fmt.Fprint(w, "complete-media")
	}))
	defer s.Close()
	client := s.Client()
	now := time.Date(2026, time.December, 28, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	run := func(limit, selected, ok, failed int) {
		t.Helper()
		r, err := runWarmBatch(ctx, d, client, s.URL, limit, clock)
		if err != nil || r.Selected != selected || r.OK != ok || r.Failed != failed || r.Bytes != int64(ok*len("complete-media")) {
			t.Fatalf("batch: %+v, %v; want %d/%d/%d", r, err, selected, ok, failed)
		}
	}
	run(2, 2, 1, 1)
	run(2, 1, 1, 0)
	run(2, 0, 0, 0)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Rebuilding the media index recreates media rows with new IDs. The
	// successful URL checkpoints still apply after that and reopening SQLite.
	if _, err := d.ExecContext(ctx, `DELETE FROM media; INSERT INTO media(post_id,type,filename)
		VALUES (1,'video','01 片%#?.mp4'), (1,'image','02.jpg'), (1,'image','03.jpg');`); err != nil {
		t.Fatal(err)
	}
	run(10, 0, 0, 0)
	now = now.Add(warmRetry)
	run(10, 1, 0, 1)
	now = now.Add(warmCycle - warmRetry - time.Second)
	run(10, 1, 0, 1)
	now = now.Add(time.Second)
	run(10, 2, 2, 0)
	otherOrigin, err := db.DueWarmCandidates(ctx, d, "https://different.example", now, warmCycle, 10)
	if err != nil || len(otherOrigin) != 3 {
		t.Fatalf("new CDN origin: %v, %v", otherOrigin, err)
	}
	var got []string
	for len(requests) > 0 {
		r := <-requests
		if r.method != http.MethodGet || r.auth != "" || r.mediaRange != "" {
			t.Errorf("unexpected warm request %+v", r)
		}
		got = append(got, r.target)
	}
	const escaped = "/media/42/01%20%E7%89%87%25%23%3F.mp4"
	want := []string{escaped, "/media/42/02.jpg", "/media/42/03.jpg", "/media/42/02.jpg", "/media/42/02.jpg", escaped, "/media/42/03.jpg"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("targets = %v, want %v", got, want)
	}
}

func TestWarmResponseValidation(t *testing.T) {
	client := newWarmClient()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=60")
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/image", http.StatusFound)
			return
		case "/html":
			w.Header().Set("Content-Type", "text/html")
		case "/private":
			w.Header().Add("Cache-Control", "no-store")
		case "/short":
			w.Header().Set("Content-Length", "100")
		case "/empty":
			return
		}
		fmt.Fprint(w, "image")
	}))
	defer s.Close()
	for _, tc := range []struct {
		path, contains string
	}{
		{"/image", ""}, {"/redirect", "302"}, {"/html", "不是图片"}, {"/private", "不允许公开缓存"},
		{"/short", "未完成"}, {"/empty", "内容为空"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			_, _, err := warmGet(t.Context(), client, s.URL+tc.path)
			if tc.contains == "" && err != nil || tc.contains != "" && (err == nil || !strings.Contains(err.Error(), tc.contains)) {
				t.Fatalf("error = %v, want substring %q", err, tc.contains)
			}
		})
	}
}

func TestLoadWarmStats(t *testing.T) {
	ctx := t.Context()
	d, err := db.Open(filepath.Join(t.TempDir(), "stats.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.ExecContext(ctx, `INSERT INTO users(uid,nickname,dir_name,dir_path) VALUES ('9','Nine','UID9_Nine_发布作品','unused');
		INSERT INTO posts(uid,aweme_id,create_time,create_time_display,media_type,media_type_cn) VALUES ('9','a','','','video',''),('9','b','','','video','');
		INSERT INTO media(post_id,type,filename) VALUES (1,'video','a.mp4'),(2,'video','b.mp4'),(2,'video','b.mp4');`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, time.December, 28, 0, 0, 0, 0, time.UTC)
	stats, err := db.LoadWarmStats(ctx, d, "https://cdn.example", now, warmCycle)
	if err != nil || stats.Total != 2 || stats.Cached != 0 || stats.Uncached != 2 {
		t.Fatalf("initial stats=%+v, %v", stats, err)
	}
	if err := db.RecordWarmResult(ctx, d, "https://cdn.example", db.WarmCandidate{UID: "9", Filename: "a.mp4"}, now, time.Time{}); err != nil {
		t.Fatal(err)
	}
	stats, err = db.LoadWarmStats(ctx, d, "https://cdn.example", now, warmCycle)
	if err != nil || stats.Total != 2 || stats.Cached != 1 || stats.Uncached != 1 || !stats.LastSuccessAt.Equal(now) {
		t.Fatalf("cached stats=%+v, %v", stats, err)
	}
}

func TestCDNOrigin(t *testing.T) {
	for _, raw := range []string{"http://cdn.example", "https://cdn.example/media", "https://cdn.example/?query", "https://cdn.example/?", "https://secret@cdn.example", "https://cdn.example/#", "https:opaque"} {
		if _, err := cdnOrigin(raw); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if got, err := cdnOrigin("https://CDN.EXAMPLE:443/"); got != "https://cdn.example" || err != nil {
		t.Fatalf("normalized CDN origin = %q, %v", got, err)
	}
}

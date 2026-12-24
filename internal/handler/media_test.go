package handler

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/models"
)

type mediaFixture struct {
	root     string
	uid      string
	dirName  string
	filename string
	content  []byte
}

func newMediaFixture(t *testing.T, filename string, content []byte) mediaFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	root := t.TempDir()
	mediaRoot := filepath.Join(root, "media root # %")
	if err := os.MkdirAll(mediaRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := db.Init(filepath.Join(root, "data # %.db")); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	t.Cleanup(db.Close)

	oldRoot := VolumeDir
	VolumeDir = mediaRoot
	t.Cleanup(func() { VolumeDir = oldRoot })

	uid := "12345"
	dirName := "UID12345_北辰_发布作品"
	if err := os.Mkdir(filepath.Join(mediaRoot, dirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaRoot, dirName, filename), content, 0o644); err != nil {
		t.Fatal(err)
	}

	tx, err := db.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	// The legacy dir_path is deliberately bogus: serving must use dir_name.
	if err := db.ReplaceUser(tx, uid, "北辰", dirName, "/legacy/does/not/exist"); err != nil {
		t.Fatal(err)
	}
	postID, err := db.InsertPost(tx, uid, &models.Post{
		AwemeID:           "aweme-1",
		CreateTime:        "2026-11-05T12:00:35",
		CreateTimeDisplay: "2026-11-05 12:00:35",
		MediaType:         "image",
		MediaTypeCN:       "图集",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InsertMedia(tx, postID, &models.Media{Type: "image", Filename: filename, Part: 1}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	return mediaFixture{root: mediaRoot, uid: uid, dirName: dirName, filename: filename, content: content}
}

func (f mediaFixture) router() *gin.Engine {
	r := gin.New()
	r.GET("/media/:uid/:file", ServeMedia)
	r.HEAD("/media/:uid/:file", ServeMedia)
	return r
}

func (f mediaFixture) mediaURL(uid, filename string) string {
	return "/media/" + uid + "/" + url.PathEscape(filename)
}

func TestServeMediaRegisteredRangeHeadAndHeaders(t *testing.T) {
	content := []byte("0123456789abcdef")
	f := newMediaFixture(t, "2026-11-05 12.00.35-图集-北辰-样例 35 # %.png", content)
	r := f.router()

	req := httptest.NewRequest(http.MethodGet, f.mediaURL(f.uid, f.filename), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET status = %d body=%q", w.Code, w.Body.String())
	}
	if w.Body.String() != string(content) {
		t.Fatalf("GET body = %q, want %q", w.Body.String(), content)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := w.Header().Get("Cache-Control"); got != CacheControlMedia {
		t.Errorf("Cache-Control = %q, want %q", got, CacheControlMedia)
	}
	if got := w.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", got)
	}

	// Range request must be supported by ServeContent.
	req = httptest.NewRequest(http.MethodGet, f.mediaURL(f.uid, f.filename), nil)
	req.Header.Set("Range", "bytes=2-5")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusPartialContent {
		t.Fatalf("Range status = %d body=%q", w.Code, w.Body.String())
	}
	if w.Body.String() != "2345" {
		t.Fatalf("Range body = %q, want 2345", w.Body.String())
	}
	if got := w.Header().Get("Content-Range"); got != fmt.Sprintf("bytes 2-5/%d", len(content)) {
		t.Errorf("Content-Range = %q", got)
	}

	// HEAD must return headers without a body.
	req = httptest.NewRequest(http.MethodHead, f.mediaURL(f.uid, f.filename), nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d", w.Code)
	}
	if w.Body.Len() != 0 {
		t.Fatalf("HEAD body = %q, want empty", w.Body.String())
	}
	if got := w.Header().Get("Content-Length"); got != fmt.Sprintf("%d", len(content)) {
		t.Errorf("HEAD Content-Length = %q, want %d", got, len(content))
	}
}

func TestServeMediaRejectsUnregisteredMissingAndNonRegular(t *testing.T) {
	f := newMediaFixture(t, "2026-11-05 12.00.35-图集-北辰-样例.png", []byte("ok"))
	r := f.router()

	// A file that exists on disk but is not registered in the database.
	unregistered := "2026-11-05 12.00.36-图集-北辰-未登记.png"
	if err := os.WriteFile(filepath.Join(f.root, f.dirName, unregistered), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, f.mediaURL(f.uid, unregistered), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unregistered status = %d, want 404", w.Code)
	}
	if got := w.Header().Get("Cache-Control"); got != CacheControlNoStore {
		t.Errorf("unregistered 404 Cache-Control = %q, want %q", got, CacheControlNoStore)
	}

	// A registered file requested under a different uid must not be served.
	req = httptest.NewRequest(http.MethodGet, f.mediaURL("99999", f.filename), nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("wrong uid status = %d, want 404", w.Code)
	}

	// Non-numeric uid and path-like filenames are rejected with 404.
	for _, path := range []string{
		"/media/notnumeric/" + url.PathEscape(f.filename),
		"/media/" + f.uid + "/..%2Fsecret.txt",
	} {
		req = httptest.NewRequest(http.MethodGet, path, nil)
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound && w.Code != http.StatusMovedPermanently {
			t.Errorf("path %q status = %d, want 404", path, w.Code)
		}
	}

	// Registered symlinks are not served even when the target is inside root.
	realPath := filepath.Join(f.root, f.dirName, f.filename)
	linkName := "2026-11-05 12.00.37-图集-北辰-链接.png"
	if err := os.Symlink(realPath, filepath.Join(f.root, f.dirName, linkName)); err == nil {
		tx, err := db.DB.Begin()
		if err != nil {
			t.Fatal(err)
		}
		var postID int64
		if err := tx.QueryRow("SELECT id FROM posts LIMIT 1").Scan(&postID); err != nil {
			t.Fatal(err)
		}
		if err := db.InsertMedia(tx, postID, &models.Media{Type: "image", Filename: linkName, Part: 2}); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		req = httptest.NewRequest(http.MethodGet, f.mediaURL(f.uid, linkName), nil)
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("symlink status = %d, want 404", w.Code)
		}
	}

	// Registered but missing on disk returns a uniform 404.
	if err := os.Remove(realPath); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, f.mediaURL(f.uid, f.filename), nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing file status = %d, want 404", w.Code)
	}
}

func TestServeMediaRejectsTraversalParamsDirectly(t *testing.T) {
	f := newMediaFixture(t, "2026-11-05 12.00.35-图集-北辰-样例.png", []byte("ok"))
	for _, filename := range []string{"../secret", "a/b", `a\b`, "..", ".", "a\x00b"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/media/"+f.uid+"/x", nil)
		c.Params = gin.Params{{Key: "uid", Value: f.uid}, {Key: "file", Value: filename}}
		ServeMedia(c)
		if w.Code != http.StatusNotFound {
			t.Errorf("filename %q status = %d, want 404", filename, w.Code)
		}
	}
}

func TestAPIUnknownUserAndPaginationValidation(t *testing.T) {
	newMediaFixture(t, "sample.png", []byte("x"))
	r := gin.New()
	r.GET("/api/users/:uid", GetUserPosts)
	r.GET("/api/users/:uid/date-index", GetDateIndex)
	r.GET("/api/timeline", GetTimelinePosts)

	for _, path := range []string{
		"/api/users/99999",
		"/api/users/99999/date-index",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", path, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Cache-Control"); got != CacheControlNoStore {
			t.Errorf("%s Cache-Control = %q, want %s", path, got, CacheControlNoStore)
		}
		if !strings.Contains(w.Body.String(), "[]") {
			t.Errorf("%s body = %s, want empty array", path, w.Body.String())
		}
	}

	for _, query := range []string{
		"offset=-1",
		"offset=99999999999999999999999",
		"limit=-1",
		"limit=99999999999999999999999",
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/users/12345?"+query, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("query %q status = %d body=%s, want 400", query, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Cache-Control"); got != CacheControlNoStore {
			t.Errorf("query %q Cache-Control = %q", query, got)
		}
	}

	// limit=0 must keep the historical fallback to the default limit (20),
	// which returns the one fixture post rather than an empty page.
	req := httptest.NewRequest(http.MethodGet, "/api/users/12345?limit=0", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("limit=0 status = %d body=%s, want 200", w.Code, w.Body.String())
	}
	var detail models.UserDetail
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode limit=0 response: %v", err)
	}
	if len(detail.Posts) != 1 {
		t.Fatalf("limit=0 returned %d posts, want default limit to include the fixture post", len(detail.Posts))
	}

	req = httptest.NewRequest(http.MethodGet, "/api/timeline?offset=-1", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("timeline negative offset status = %d, want 400", w.Code)
	}
}

func TestLegacySchemaMigrationAPIsAndServeMedia(t *testing.T) {
	gin.SetMode(gin.TestMode)
	root := t.TempDir()
	mediaRoot := filepath.Join(root, "volume")
	dirName := "UID12345_北辰_发布作品"
	filename := "2026-11-05 12.00.35-图集-北辰-旧数据 # %.png"
	content := []byte("legacy-media")
	if err := os.MkdirAll(filepath.Join(mediaRoot, dirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaRoot, dirName, filename), content, 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(root, "legacy.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	legacyDDL := `
	CREATE TABLE users (uid TEXT PRIMARY KEY, nickname TEXT NOT NULL, dir_path TEXT NOT NULL);
	CREATE TABLE posts (
		id INTEGER PRIMARY KEY AUTOINCREMENT, uid TEXT NOT NULL, aweme_id TEXT NOT NULL,
		create_time TEXT NOT NULL, create_time_display TEXT NOT NULL,
		desc TEXT DEFAULT '', media_type TEXT NOT NULL, media_type_cn TEXT NOT NULL
	);
	CREATE TABLE media (
		id INTEGER PRIMARY KEY AUTOINCREMENT, post_id INTEGER NOT NULL,
		type TEXT NOT NULL, filename TEXT NOT NULL, part INTEGER DEFAULT 1
	);`
	if _, err := raw.Exec(legacyDDL); err != nil {
		t.Fatalf("create legacy schema: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO users (uid, nickname, dir_path) VALUES ('12345', '北辰', ?)`,
		filepath.Join("/legacy/root", dirName)); err != nil {
		t.Fatal(err)
	}
	res, err := raw.Exec(`INSERT INTO posts
		(uid, aweme_id, create_time, create_time_display, desc, media_type, media_type_cn)
		VALUES ('12345', 'legacy-post', '2026-11-05T12:00:35', '2026-11-05 12:00:35', '旧数据', 'image', '图集')`)
	if err != nil {
		t.Fatal(err)
	}
	postID, _ := res.LastInsertId()
	if _, err := raw.Exec(`INSERT INTO media (post_id, type, filename, part) VALUES (?, 'image', ?, 1)`,
		postID, filename); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	if err := db.Init(dbPath); err != nil {
		t.Fatalf("db.Init legacy schema: %v", err)
	}
	t.Cleanup(db.Close)
	oldRoot := VolumeDir
	VolumeDir = mediaRoot
	t.Cleanup(func() { VolumeDir = oldRoot })

	r := gin.New()
	r.GET("/api/users", ListUsers)
	r.GET("/api/users/:uid", GetUserPosts)
	r.GET("/api/timeline", GetTimelinePosts)
	r.GET("/media/:uid/:file", ServeMedia)
	r.HEAD("/media/:uid/:file", ServeMedia)

	checks := []struct {
		path string
		want string
	}{
		{"/api/users", `"uid":"12345"`},
		{"/api/users/12345", `"aweme_id":"legacy-post"`},
		{"/api/timeline", `/media/12345/`},
	}
	for _, check := range checks {
		req := httptest.NewRequest(http.MethodGet, check.path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", check.path, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), check.want) {
			t.Errorf("%s body = %s, want containing %s", check.path, w.Body.String(), check.want)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/media/12345/"+url.PathEscape(filename), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("legacy media status = %d body=%q", w.Code, w.Body.String())
	}
	if w.Body.String() != string(content) {
		t.Fatalf("legacy media body = %q, want %q", w.Body.String(), content)
	}
}

func TestServeMediaSharedFilenameScopedToRegisteredUID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	root := t.TempDir()
	mediaRoot := filepath.Join(root, "media")
	if err := os.MkdirAll(mediaRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := db.Init(filepath.Join(root, "shared-name.db")); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	t.Cleanup(db.Close)
	oldRoot := VolumeDir
	VolumeDir = mediaRoot
	t.Cleanup(func() { VolumeDir = oldRoot })

	// Three users have a file with the same name on disk; only 100 and 200
	// have it registered in media. 300's file must stay unreachable.
	const filename = "2026-05-20 14.30.00-图集-同名-样例.png"
	users := []struct {
		uid, dir, body string
		registered     bool
	}{
		{"100", "UID100_甲_发布作品", "body-100", true},
		{"200", "UID200_乙_发布作品", "body-200", true},
		{"300", "UID300_丙_发布作品", "body-300-secret", false},
	}
	for _, u := range users {
		dirPath := filepath.Join(mediaRoot, u.dir)
		if err := os.MkdirAll(dirPath, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirPath, filename), []byte(u.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tx, err := db.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if err := db.ReplaceUser(tx, u.uid, "同一文件名", u.dir, "/legacy/does/not/exist"); err != nil {
			t.Fatal(err)
		}
		if !u.registered {
			continue
		}
		postID, err := db.InsertPost(tx, u.uid, &models.Post{
			AwemeID:           "shared-" + u.uid,
			CreateTime:        "2026-05-20T14:30:00",
			CreateTimeDisplay: "2026-05-20 14:30:00",
			MediaType:         "image",
			MediaTypeCN:       "图集",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.InsertMedia(tx, postID, &models.Media{
			Type: "image", Filename: filename, Part: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	r.GET("/media/:uid/:file", ServeMedia)
	r.HEAD("/media/:uid/:file", ServeMedia)
	for _, u := range users {
		req := httptest.NewRequest(http.MethodGet, "/media/"+u.uid+"/"+url.PathEscape(filename), nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if u.registered {
			if w.Code != http.StatusOK || w.Body.String() != u.body {
				t.Fatalf("uid %s status=%d body=%q, want 200 %q", u.uid, w.Code, w.Body.String(), u.body)
			}
			if got := w.Header().Get("Cache-Control"); got != CacheControlMedia {
				t.Errorf("uid %s Cache-Control = %q, want %q", u.uid, got, CacheControlMedia)
			}
			continue
		}
		if w.Code != http.StatusNotFound {
			t.Fatalf("unregistered uid %s status=%d, want 404", u.uid, w.Code)
		}
		if got := w.Header().Get("Cache-Control"); got != CacheControlNoStore {
			t.Errorf("unregistered uid %s Cache-Control = %q, want %q", u.uid, got, CacheControlNoStore)
		}
	}
}

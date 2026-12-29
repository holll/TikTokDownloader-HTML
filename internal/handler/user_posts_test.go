package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/models"
)

func TestGetUserPostsKeepsCachedPostsAndProfileTogether(t *testing.T) {
	if err := db.Init(filepath.Join(t.TempDir(), "index.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	const uid, dir = "123", "UID123_归档_发布作品"
	write := func(version string) {
		t.Helper()
		tx, err := db.DB.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		if err := db.DeleteIndexedUser(t.Context(), tx, uid); err != nil {
			t.Fatal(err)
		}
		if err := db.ReplaceUser(tx, uid, dir, dir, filepath.Join(t.TempDir(), dir)); err != nil {
			t.Fatal(err)
		}
		post := models.Post{AwemeID: version, MediaType: "video", MediaTypeCN: "视频"}
		if _, err := db.InsertPost(tx, uid, &post); err != nil {
			t.Fatal(err)
		}
		profile := &models.UserProfile{UID: uid, SchemaVersion: 1, Platform: "douyin", Nickname: version,
			AvatarURL: "https://cdn.example.test/" + version + ".jpg"}
		if err := db.SaveUserProfile(t.Context(), tx, profile); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	write("old")
	// Prime the same cache from the legacy DB method before changing the DB.
	if _, _, _, err := db.GetUserPosts(uid, 0, 20, false); err != nil {
		t.Fatal(err)
	}
	write("new")
	if liveProfile, err := db.GetUserProfileContext(t.Context(), uid); err != nil || liveProfile == nil || liveProfile.Nickname != "new" {
		t.Fatalf("live profile = %+v, %v; want new", liveProfile, err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/users/:uid", GetUserPosts)
	assertVersion := func(want string) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/users/"+uid, nil))
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != CacheControlNoStore {
			t.Fatalf("GET status = %d, headers = %v; body = %s", w.Code, w.Header(), w.Body)
		}
		var detail models.UserDetail
		if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
			t.Fatal(err)
		}
		if detail.UID != uid || detail.Total != 1 || detail.Profile == nil || detail.Profile.Nickname != want ||
			len(detail.Posts) != 1 || detail.Posts[0].AwemeID != want || detail.Posts[0].Nickname != want || detail.Posts[0].UID != uid ||
			detail.Posts[0].AvatarURL != "https://cdn.example.test/"+want+".jpg" || detail.Posts[0].AvatarURL != detail.Profile.AvatarURL {
			t.Fatalf("GET returned mixed or unexpected data: %+v profile=%+v; want version %q", detail, detail.Profile, want)
		}
	}
	// This models an API read between a writer's commit and cache invalidation.
	assertVersion("old")
	db.InvalidateReadCache()
	assertVersion("new")
}

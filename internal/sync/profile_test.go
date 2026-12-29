package sync

import (
	"context"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/models"
	"TikTokDownloader-HTML/internal/scanner"
)

func TestArchiveProfilesAndCoverSidecars(t *testing.T) {
	volume := setupSyncEnv(t)
	const userDir = "UID123_自定义_发布作品"
	const video = "2024-09-01 12.00.00-视频-作者-视频"
	const gallery = "2024-09-01 11.59.00-图集-作者-图集"
	writeUserDir(t, volume, userDir, video+".mp4", video+".cover.jpeg", video+".motion.webp", gallery+"_1.png", gallery+"_2.png",
		"2024-09-01 12.01.00-视频-作者-尚未下载.cover.jpeg")
	writeUserDir(t, volume, "UID124_旧归档_发布作品", gallery+"_1.png")
	name := filepath.Join(volume, userDir, "profile.json")
	writeProfile := func(data string) {
		t.Helper()
		if err := os.WriteFile(name+".tmp", []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(name+".tmp", name); err != nil {
			t.Fatal(err)
		}
		markDirectoryChanged(t, volume, userDir)
	}
	writeProfile(`{"schema_version":1,"platform":"douyin","uid":"123","nickname":"作者","sec_uid":"user-1","follower_count":0,"avatar_url":"https://cdn.example.test/avatar.jpg","profile_url":"https://wrong.test/"}`)
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	profile, err := db.GetUserProfileContext(t.Context(), "123")
	if err != nil || profile == nil || profile.Nickname != "作者" || profile.FollowerCount == nil || *profile.FollowerCount != 0 ||
		profile.ProfileURL != "https://www.douyin.com/user/user-1" || profile.AvatarURL != "https://cdn.example.test/avatar.jpg" {
		t.Fatalf("unexpected profile: %+v err=%v", profile, err)
	}
	if profile, err := db.GetUserProfileContext(t.Context(), "124"); err != nil || profile != nil {
		t.Fatalf("legacy profile: %+v err=%v", profile, err)
	}
	assertAvatars := func(want string) {
		t.Helper()
		users, err := db.ListUsers()
		if err != nil || len(users) != 2 {
			t.Fatalf("users: %+v, %v", users, err)
		}
		for _, user := range users {
			if user.AvatarURL != map[string]string{"123": want}[user.UID] {
				t.Errorf("user %s avatar = %q, expected 123 = %q and 124 empty", user.UID, user.AvatarURL, want)
			}
		}
		assertPosts := func(name string, posts []models.Post, err error) {
			t.Helper()
			if err != nil || len(posts) != 3 {
				t.Fatalf("%s: %+v, %v", name, posts, err)
			}
			for _, post := range posts {
				if post.AvatarURL != map[string]string{"123": want}[post.UID] {
					t.Errorf("%s post uid %s avatar = %q, expected 123 = %q and 124 empty", name, post.UID, post.AvatarURL, want)
				}
			}
		}
		timeline, _, err := db.GetTimelinePosts(0, 20)
		assertPosts("timeline", timeline, err)
		random, _, err := db.GetRandomPosts(20)
		assertPosts("random", random, err)
	}
	assertAvatars("https://cdn.example.test/avatar.jpg")
	_, posts, total, err := db.GetUserPosts("123", 0, 20, false)
	if err != nil || total != 2 || len(posts) != 2 || len(posts[0].Media) != 1 || len(posts[1].Media) != 2 {
		t.Fatalf("unexpected posts: %+v total=%d err=%v", posts, total, err)
	}
	m := posts[0].Media[0]
	if m.Type != "video" || !strings.HasSuffix(m.Poster, ".cover.jpeg") || !strings.HasSuffix(m.AnimatedCoverURL, ".motion.webp") {
		t.Fatalf("video cover URLs missing: %+v", m)
	}
	for _, file := range []string{video + ".cover.jpeg", video + ".motion.webp"} {
		if dir, ok, err := db.GetMediaDirName(context.Background(), "123", file); err != nil || !ok || dir != userDir {
			t.Fatalf("cover not registered: %q, %v, %v", dir, ok, err)
		}
	}
	writeProfile(`{"schema_version":1,"platform":"douyin","uid":"123","signature":"updated","avatar_url":"http://invalid.test/avatar.jpg"}`)
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	updated, err := db.GetUserProfileContext(t.Context(), "123")
	if err != nil || updated == nil || updated.Signature != "updated" || updated.AvatarURL != "" {
		t.Fatalf("profile update: %+v, %v", updated, err)
	}
	assertAvatars("")
	writeProfile(`{"schema_version":1,"platform":"douyin","uid":"124"}`)
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	if profile, err := db.GetUserProfileContext(t.Context(), "123"); err != nil || profile != nil {
		t.Fatalf("invalid profile still visible: %+v, %v", profile, err)
	}
	if _, _, total, err := db.GetUserPosts("123", 0, 20, false); err != nil || total != 2 {
		t.Fatalf("invalid profile should not hide media: total=%d err=%v", total, err)
	}
}

func TestProfileReadFailureRetainsAndRetriesWithoutMediaRescan(t *testing.T) {
	volume := setupSyncEnv(t)
	const dir = "UID123_作者_发布作品"
	writeUserDir(t, volume, dir, "2024-09-01 12.00.00-视频-作者-旧.mp4")
	write := func(signature string) {
		t.Helper()
		data := `{"schema_version":1,"platform":"douyin","uid":"123","signature":"` + signature + `"}`
		if err := os.WriteFile(filepath.Join(volume, dir, "profile.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	assertState := func(signature string, retry bool, total int) {
		t.Helper()
		profile, err := db.GetUserProfileContext(t.Context(), "123")
		if err != nil || profile == nil || profile.Signature != signature {
			t.Fatalf("profile = %+v, %v; want signature %q", profile, err, signature)
		}
		states, err := db.LoadScanStates(t.Context(), db.DB)
		if err != nil || states["123"].ProfileRetry != retry {
			t.Fatalf("scan state = %+v, %v; want retry %v", states, err, retry)
		}
		if _, _, count, err := db.GetUserPosts("123", 0, 20, false); err != nil || count != total {
			t.Fatalf("total posts = %d, %v; want %d", count, err, total)
		}
	}
	write("last good")
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	writeUserDir(t, volume, dir, "2024-09-02 12.00.00-视频-作者-新.mp4")
	markDirectoryChanged(t, volume, dir)
	write("recovered")
	originalRead := readProfile
	t.Cleanup(func() { readProfile = originalRead })
	readProfile = func(*os.Root, scanner.UserInfo) (*models.UserProfile, error) {
		return nil, &os.PathError{Op: "open", Path: "profile.json", Err: os.ErrPermission}
	}
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	assertState("last good", true, 2)

	// The retry survives a process restart and neither re-reads nor rewrites the media index.
	db.Close()
	if err := db.Init(filepath.Join(filepath.Dir(volume), "data # %.db")); err != nil {
		t.Fatal(err)
	}
	collectMediaFiles = func(fs.FS, string) ([]*models.MediaFile, error) {
		return nil, errors.New("profile-only retry must not scan media")
	}
	if _, err := db.DB.Exec(`CREATE TRIGGER fail_profile_retry BEFORE UPDATE ON user_profiles
		BEGIN SELECT RAISE(ABORT, 'synthetic profile write failure'); END`); err != nil {
		t.Fatal(err)
	}
	readProfile = originalRead
	if err := FullScan(volume); err == nil || !strings.Contains(err.Error(), "synthetic profile write failure") {
		t.Fatalf("retry should roll back after profile write error, got %v", err)
	}
	assertState("last good", true, 2)
	if _, err := db.DB.Exec(`DROP TRIGGER fail_profile_retry`); err != nil {
		t.Fatal(err)
	}
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	assertState("recovered", false, 2)

	readProfile = func(*os.Root, scanner.UserInfo) (*models.UserProfile, error) {
		t.Error("no profile retries expected after recovery")
		return nil, nil
	}
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
}

func TestProfileReadFailureDoesNotCarryAcrossDuplicateUIDDirectories(t *testing.T) {
	volume := setupSyncEnv(t)
	const first, second = "UID123_旧_发布作品", "UID123_新_发布作品"
	writeUserDir(t, volume, first, "2024-09-01 12.00.00-视频-作者-旧.mp4")
	data := []byte(`{"schema_version":1,"platform":"douyin","uid":"123","signature":"belongs to the old directory"}`)
	if err := os.WriteFile(filepath.Join(volume, first, "profile.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	older := time.Date(2024, 9, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(volume, first), older, older); err != nil {
		t.Fatal(err)
	}
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	if profile, err := db.GetUserProfileContext(t.Context(), "123"); err != nil || profile == nil {
		t.Fatalf("initial profile = %+v, %v", profile, err)
	}
	writeUserDir(t, volume, second, "2024-09-02 12.00.00-视频-作者-新.mp4")
	originalRead := readProfile
	t.Cleanup(func() { readProfile = originalRead })
	readProfile = func(*os.Root, scanner.UserInfo) (*models.UserProfile, error) {
		return nil, &os.PathError{Op: "open", Path: "profile.json", Err: os.ErrPermission}
	}
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	if profile, err := db.GetUserProfileContext(t.Context(), "123"); err != nil || profile != nil {
		t.Fatalf("new directory inherited the old profile = %+v, %v", profile, err)
	}
	states, err := db.LoadScanStates(t.Context(), db.DB)
	if err != nil || !states["123"].ProfileRetry || states["123"].DirName != second {
		t.Fatalf("state = %+v, %v; want retry for %q", states, err, second)
	}
	readProfile = originalRead
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	states, err = db.LoadScanStates(t.Context(), db.DB)
	if err != nil || states["123"].ProfileRetry {
		t.Fatalf("state = %+v, %v; want missing profile to clear retry", states, err)
	}
}

func TestCoverSidecarsMatchExactVideoStem(t *testing.T) {
	volume := setupSyncEnv(t)
	const dir = "UID123_作者_发布作品"
	const video = "2024-09-01 12.00.00-视频-作者-带小数.作品"
	const single = "2024-09-02 12.00.00-视频-作者-单个作品"
	writeUserDir(t, volume, dir,
		video+".cover.jpg", video+".motion.webp", // no unnumbered video
		video+"_1.mp4", video+"_1.cover.jpeg",
		video+"_2.MOV", video+"_2.motion.webp",
		video+"_3.mp4",
		single+"_2.mp4", single+".cover.jpg", // not even a lone video should inherit it
	)
	if err := FullScan(volume); err != nil {
		t.Fatal(err)
	}
	_, posts, _, err := db.GetUserPosts("123", 0, 20, false)
	if err != nil {
		t.Fatal(err)
	}
	assertMedia := func(posts []models.Post) {
		t.Helper()
		if len(posts) != 2 || len(posts[0].Media) != 1 || len(posts[1].Media) != 3 ||
			posts[0].MediaCount != 1 || posts[1].MediaCount != 3 {
			t.Fatalf("unexpected posts: %+v", posts)
		}
		want := []struct{ video, poster, motion string }{
			{single + "_2.mp4", "", ""},
			{video + "_1.mp4", video + "_1.cover.jpeg", ""},
			{video + "_2.MOV", "", video + "_2.motion.webp"},
			{video + "_3.mp4", "", ""},
		}
		for _, p := range posts {
			for _, m := range p.Media {
				w := want[0]
				want = want[1:]
				checkURL := func(got, filename string) bool {
					return (filename == "" && got == "") || (filename != "" && got == "/media/123/"+url.PathEscape(filename))
				}
				if m.Type != "video" || m.Filename != w.video || !checkURL(m.Poster, w.poster) || !checkURL(m.AnimatedCoverURL, w.motion) {
					t.Errorf("video media = %+v; want %+v", m, w)
				}
			}
		}
	}
	assertMedia(posts)
	posts, _, err = db.GetTimelinePosts(0, 20)
	if err != nil {
		t.Fatal(err)
	}
	assertMedia(posts)
}

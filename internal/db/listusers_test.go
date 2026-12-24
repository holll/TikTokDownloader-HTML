package db

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"TikTokDownloader-HTML/internal/models"
)

// legacyListUsersQuery is the pre-optimization query kept as a test oracle.
// It materializes and sorts every image media row with ROW_NUMBER().
const legacyListUsersQuery = `
	SELECT
		u.uid,
		u.nickname,
		COUNT(p.id) AS post_count,
		t.first_thumb
	FROM users u
	LEFT JOIN posts p ON p.uid = u.uid
	LEFT JOIN (
		SELECT uid, filename AS first_thumb
		FROM (
			SELECT p2.uid, m.filename,
				ROW_NUMBER() OVER (
					PARTITION BY p2.uid
					ORDER BY p2.create_time DESC, p2.id DESC, m.part ASC, m.id ASC
				) AS rn
			FROM posts p2
			JOIN media m ON m.post_id = p2.id
			WHERE m.type = 'image'
		)
		WHERE rn = 1
	) t ON t.uid = u.uid
	GROUP BY u.uid
	ORDER BY u.nickname, u.uid
	`

// legacyListUsers runs legacyListUsersQuery and scans the same response shape
// as ListUsersContext. It is used only by tests and benchmarks.
func legacyListUsers(ctx context.Context) ([]models.UserSummary, error) {
	var out []models.UserSummary
	err := withReadTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, legacyListUsersQuery)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s models.UserSummary
			var thumb sql.NullString
			if err := rows.Scan(&s.UID, &s.Nickname, &s.PostCount, &thumb); err != nil {
				return err
			}
			if thumb.Valid && thumb.String != "" {
				s.FirstThumb = mediaURL(s.UID, thumb.String)
			}
			out = append(out, s)
		}
		return rows.Err()
	})
	return out, err
}

type listUsersSeed struct {
	uid       string
	nickname  string
	postTime  string // empty means no posts
	media     []listUsersMedia
	extraPost bool // add a second post with the same timestamp as postTime
}

type listUsersMedia struct {
	kind     string
	filename string
	part     int
}

// seedListUsers inserts a deliberately awkward fixture: users without posts,
// users with only videos, posts without media, newer video-only posts hiding
// older images, duplicate timestamps (post id tie-break), multiple image parts
// inserted out of order, empty filenames and characters that require URL
// escaping.
func seedListUsers(t *testing.T) {
	t.Helper()
	tx, err := DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()

	seeds := []listUsersSeed{
		{uid: "100", nickname: "甲"}, // no posts at all
		{
			uid: "200", nickname: "视频号", postTime: "2026-03-01T00:00:00",
			media: []listUsersMedia{{kind: "video", filename: "newest.mp4", part: 1}},
		},
		{
			uid: "300", nickname: "同名", postTime: "2026-01-01T00:00:00",
			media: []listUsersMedia{{kind: "image", filename: "old.png", part: 1}},
		},
		{
			uid: "400", nickname: "同名", postTime: "2026-02-01T00:00:00",
			media: []listUsersMedia{{kind: "image", filename: "图 1 # %.png", part: 1}},
		},
		{
			uid: "500", nickname: "空文件", postTime: "2026-02-01T00:00:00",
			media: []listUsersMedia{{kind: "image", filename: "", part: 1}},
		},
		{
			uid: "600", nickname: "无媒体", postTime: "2026-02-01T00:00:00",
		},
	}
	for _, s := range seeds {
		if err := ReplaceUser(tx, s.uid, s.nickname, "dir", "path"); err != nil {
			t.Fatal(err)
		}
		if s.postTime == "" {
			continue
		}
		p := &models.Post{
			AwemeID:           s.uid + "-post",
			CreateTime:        s.postTime,
			CreateTimeDisplay: s.postTime,
			MediaType:         "image",
			MediaTypeCN:       "图集",
		}
		pid, err := InsertPost(tx, s.uid, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range s.media {
			if err := InsertMedia(tx, pid, &models.Media{Type: m.kind, Filename: m.filename, Part: m.part}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// User 200 has an older image that must remain its thumbnail even though
	// its newest post is a video.
	older := &models.Post{
		AwemeID: "200-older", CreateTime: "2026-01-01T00:00:00",
		CreateTimeDisplay: "2026-01-01 00:00:00", MediaType: "image", MediaTypeCN: "图集",
	}
	pid, err := InsertPost(tx, "200", older)
	if err != nil {
		t.Fatal(err)
	}
	if err := InsertMedia(tx, pid, &models.Media{Type: "image", Filename: "older-image.png", Part: 1}); err != nil {
		t.Fatal(err)
	}

	// User 300: two posts share the newest timestamp; the higher post id wins.
	// The winning post's image parts are inserted out of order so part ASC must
	// win over media id order. A still-newer video-only post must be skipped.
	tieLow := &models.Post{
		AwemeID: "300-tie-low", CreateTime: "2026-05-01T00:00:00",
		CreateTimeDisplay: "2026-05-01 00:00:00", MediaType: "image", MediaTypeCN: "图集",
	}
	pid, err = InsertPost(tx, "300", tieLow)
	if err != nil {
		t.Fatal(err)
	}
	if err := InsertMedia(tx, pid, &models.Media{Type: "image", Filename: "tie-low.png", Part: 1}); err != nil {
		t.Fatal(err)
	}
	tieHigh := &models.Post{
		AwemeID: "300-tie-high", CreateTime: "2026-05-01T00:00:00",
		CreateTimeDisplay: "2026-05-01 00:00:00", MediaType: "mixed", MediaTypeCN: "实况",
	}
	pid, err = InsertPost(tx, "300", tieHigh)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []models.Media{
		{Type: "video", Filename: "tie-high.mp4", Part: 1},
		{Type: "image", Filename: "tie-high-part2.png", Part: 2},
		{Type: "image", Filename: "tie-high-part1.png", Part: 1},
	} {
		if err := InsertMedia(tx, pid, &m); err != nil {
			t.Fatal(err)
		}
	}
	newestVideo := &models.Post{
		AwemeID: "300-newest-video", CreateTime: "2026-06-01T00:00:00",
		CreateTimeDisplay: "2026-06-01 00:00:00", MediaType: "video", MediaTypeCN: "视频",
	}
	pid, err = InsertPost(tx, "300", newestVideo)
	if err != nil {
		t.Fatal(err)
	}
	if err := InsertMedia(tx, pid, &models.Media{Type: "video", Filename: "newest.mp4", Part: 1}); err != nil {
		t.Fatal(err)
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestListUsersMatchesLegacyQuery(t *testing.T) {
	openTestDB(t)
	seedListUsers(t)
	ctx := context.Background()

	got, err := ListUsersContext(ctx)
	if err != nil {
		t.Fatalf("ListUsersContext: %v", err)
	}
	want, err := legacyListUsers(ctx)
	if err != nil {
		t.Fatalf("legacyListUsers: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListUsersContext result differs from legacy query:\n got: %+v\nwant: %+v", got, want)
	}

	byUID := make(map[string]models.UserSummary, len(got))
	for _, s := range got {
		byUID[s.UID] = s
	}
	if len(got) != 6 {
		t.Fatalf("got %d users, want 6", len(got))
	}
	if s := byUID["100"]; s.PostCount != 0 || s.FirstThumb != "" {
		t.Fatalf("user without posts = %+v", s)
	}
	if s := byUID["200"]; s.PostCount != 2 || s.FirstThumb != "/media/200/older-image.png" {
		t.Fatalf("video-only newest post user = %+v", s)
	}
	if s := byUID["300"]; s.PostCount != 4 || s.FirstThumb != "/media/300/tie-high-part1.png" {
		t.Fatalf("tie-break user = %+v", s)
	}
	if s := byUID["400"]; !strings.Contains(s.FirstThumb, "%23") || !strings.Contains(s.FirstThumb, "%25") {
		t.Fatalf("escaped thumbnail = %+v", s)
	}
	if s := byUID["500"]; s.FirstThumb != "" {
		t.Fatalf("empty filename thumbnail = %+v", s)
	}
	if s := byUID["600"]; s.PostCount != 1 || s.FirstThumb != "" {
		t.Fatalf("post without media user = %+v", s)
	}

	// Same nickname must be ordered by uid.
	var sameNick []string
	for _, s := range got {
		if s.Nickname == "同名" {
			sameNick = append(sameNick, s.UID)
		}
	}
	if !sort.StringsAreSorted(sameNick) || len(sameNick) != 2 {
		t.Fatalf("same-nickname order = %v, want sorted [300 400]", sameNick)
	}
}

func TestListUsersConcurrentReads(t *testing.T) {
	openTestDB(t)
	seedListUsers(t)
	ctx := context.Background()
	want, err := ListUsersContext(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// More workers than the pool's MaxOpenConns(10) exercises queuing without
	// requiring a larger connection pool for this read-only endpoint.
	const (
		workers = 12
		calls   = 8
	)
	var wg sync.WaitGroup
	errs := make(chan error, workers*calls)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < calls; j++ {
				got, err := ListUsersContext(ctx)
				if err != nil {
					errs <- err
					return
				}
				if !reflect.DeepEqual(got, want) {
					errs <- fmt.Errorf("concurrent result changed: got %+v want %+v", got, want)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

// planRow is one row of EXPLAIN QUERY PLAN.
type planRow struct {
	id     int
	parent int
	detail string
}

func explainQueryPlan(t *testing.T, query string) []planRow {
	t.Helper()
	rows, err := DB.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
	}
	defer rows.Close()
	var plan []planRow
	for rows.Next() {
		var r planRow
		var notUsed int
		if err := rows.Scan(&r.id, &r.parent, &notUsed, &r.detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		plan = append(plan, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("plan rows: %v", err)
	}
	return plan
}

func TestListUsersQueryPlanUsesIndexes(t *testing.T) {
	openTestDB(t)
	plan := explainQueryPlan(t, listUsersQuery)

	var details []string
	for _, r := range plan {
		details = append(details, r.detail)
		lower := strings.ToLower(r.detail)
		if strings.Contains(lower, "row_number") || strings.Contains(lower, "co-routine") || strings.Contains(lower, "materialize") {
			t.Fatalf("query plan still materializes a global window: %q\nplan: %v", r.detail, details)
		}
		// A global scan of media would mean the query still walks every image.
		if strings.HasPrefix(r.detail, "SCAN m") || strings.HasPrefix(r.detail, "SCAN media") {
			t.Fatalf("query plan globally scans media: %q\nplan: %v", r.detail, details)
		}
		// The only sort should be the outer ORDER BY users.nickname, uid. Any
		// sort inside a correlated subquery would re-introduce per-user work
		// proportional to all of that user's image media.
		if strings.Contains(r.detail, "USE TEMP B-TREE") && r.parent != 0 {
			t.Fatalf("correlated subquery still sorts rows: %q (parent=%d)\nplan: %v", r.detail, r.parent, details)
		}
	}
	wantDetails := []string{
		"SEARCH p USING COVERING INDEX idx_posts_uid",
		"SEARCH p2 USING COVERING INDEX idx_posts_uid_created_id",
		"SEARCH m USING INDEX idx_media_image",
	}
	for _, want := range wantDetails {
		found := false
		for _, d := range details {
			if strings.HasPrefix(d, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("query plan missing %q\nplan: %v", want, details)
		}
	}
}

func TestListUsersIndexesMigrateLegacyDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-indexes.db")
	createLegacyDB(t, path)
	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open legacy db: %v", err)
	}
	defer d.Close()

	for _, index := range []string{"idx_posts_uid_created_id", "idx_media_image"} {
		var name string
		if err := d.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, index).Scan(&name); err != nil {
			t.Fatalf("index %s missing after migration: %v", index, err)
		}
	}
	var sqlText string
	if err := d.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_media_image'`).Scan(&sqlText); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sqlText, "WHERE type = 'image'") {
		t.Fatalf("idx_media_image is not a partial image index: %s", sqlText)
	}
}

// seedListUsersBenchmark builds a database with many users, posts and image
// media so the legacy global window sort can be compared with the indexed
// per-user query. It uses the same public write helpers as production sync.
func seedListUsersBenchmark(b *testing.B, users, postsPerUser, imagesPerPost int) {
	b.Helper()
	if err := Init(filepath.Join(b.TempDir(), "bench.db")); err != nil {
		b.Fatalf("Init: %v", err)
	}
	b.Cleanup(Close)

	tx, err := DB.Begin()
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for u := 0; u < users; u++ {
		uid := fmt.Sprintf("uid-%04d", u)
		if err := ReplaceUser(tx, uid, fmt.Sprintf("user-%04d", u), "dir", "path"); err != nil {
			b.Fatal(err)
		}
		for p := 0; p < postsPerUser; p++ {
			post := &models.Post{
				AwemeID:           fmt.Sprintf("post-%04d-%04d", u, p),
				CreateTime:        fmt.Sprintf("2026-01-01T00:%02d:%02d", p/60, p%60),
				CreateTimeDisplay: "2026-01-01 00:00:00",
				MediaType:         "image",
				MediaTypeCN:       "图集",
			}
			pid, err := InsertPost(tx, uid, post)
			if err != nil {
				b.Fatal(err)
			}
			for i := 0; i < imagesPerPost; i++ {
				if err := InsertMedia(tx, pid, &models.Media{
					Type:     "image",
					Filename: fmt.Sprintf("image-%04d-%04d-%d # %%.png", u, p, i),
					Part:     i + 1,
				}); err != nil {
					b.Fatal(err)
				}
			}
			// Mix in video media so the partial image index has something to skip.
			if p%3 == 0 {
				if err := InsertMedia(tx, pid, &models.Media{
					Type:     "video",
					Filename: fmt.Sprintf("video-%04d-%04d.mp4", u, p),
					Part:     1,
				}); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkListUsers(b *testing.B) {
	const (
		users         = 143
		postsPerUser  = 120
		imagesPerPost = 4
	)
	seedListUsersBenchmark(b, users, postsPerUser, imagesPerPost)
	ctx := context.Background()

	b.Run("optimized", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := ListUsersContext(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("legacy-window", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := legacyListUsers(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})
}

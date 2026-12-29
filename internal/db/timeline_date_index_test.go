package db

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"TikTokDownloader-HTML/internal/models"
)

// timelineDateFixturePost describes one post inserted by the shared fixture.
type timelineDateFixturePost struct {
	uid        string
	awemeID    string
	createTime string
	id         int64
}

// seedTimelineDateFixture inserts two users, a handful of posts including
// cross-user and same-user create_time ties, and one media row per post.
func seedTimelineDateFixture(t *testing.T) []timelineDateFixturePost {
	t.Helper()
	tx, err := DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, u := range []struct{ uid, nick string }{{"1", "甲"}, {"2", "乙"}} {
		if err := ReplaceUser(tx, u.uid, u.nick, "dir-"+u.uid, "/legacy/"+u.uid); err != nil {
			t.Fatal(err)
		}
	}
	seeds := []struct{ uid, aweme, time string }{
		{"1", "u1-early", "2026-02-01T08:00:00"},
		{"2", "u2-late", "2026-03-02T09:00:00"},
		{"1", "u1-tie-a", "2026-03-01T10:00:00"},
		{"2", "u2-tie-b", "2026-03-01T10:00:00"},
		{"1", "u1-tie-c", "2026-03-01T10:00:00"},
		{"2", "u2-mid", "2026-02-15T00:00:00"},
	}
	out := make([]timelineDateFixturePost, 0, len(seeds))
	for _, s := range seeds {
		p := &models.Post{
			AwemeID:           s.aweme,
			CreateTime:        s.time,
			CreateTimeDisplay: strings.Replace(s.time, "T", " ", 1),
			Desc:              "desc-" + s.aweme,
			MediaType:         "image",
			MediaTypeCN:       "图集",
		}
		id, err := InsertPost(tx, s.uid, p)
		if err != nil {
			t.Fatal(err)
		}
		if err := InsertMedia(tx, id, &models.Media{
			Type:     "image",
			Filename: s.aweme + ".png",
			Part:     1,
		}); err != nil {
			t.Fatal(err)
		}
		out = append(out, timelineDateFixturePost{uid: s.uid, awemeID: s.aweme, createTime: s.time, id: id})
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return out
}

// expectedTimelineOrder computes the descending (create_time, id) order from
// the fixture in Go, independent of SQLite's planner.
func expectedTimelineOrder(fixture []timelineDateFixturePost) []timelineDateFixturePost {
	ordered := append([]timelineDateFixturePost(nil), fixture...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].createTime != ordered[j].createTime {
			return ordered[i].createTime > ordered[j].createTime
		}
		return ordered[i].id > ordered[j].id
	})
	return ordered
}

func TestTimelineOrderPaginationAndMediaMatchFixture(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()
	fixture := seedTimelineDateFixture(t)
	ordered := expectedTimelineOrder(fixture)

	// The expected order deliberately exercises the id tie-break: equal
	// create_time rows across users are ordered by descending post id.
	wantAll := []string{"u2-late", "u1-tie-c", "u2-tie-b", "u1-tie-a", "u2-mid", "u1-early"}
	gotAll := make([]string, len(ordered))
	for i, p := range ordered {
		gotAll[i] = p.awemeID
	}
	if strings.Join(gotAll, ",") != strings.Join(wantAll, ",") {
		t.Fatalf("fixture order = %v, want %v", gotAll, wantAll)
	}

	awemeIDs := func(posts []models.Post) []string {
		out := make([]string, len(posts))
		for i, p := range posts {
			out[i] = p.AwemeID
		}
		return out
	}

	for _, tc := range []struct {
		offset, limit int
		want          []string
	}{
		{0, 2, wantAll[:2]},
		{2, 2, wantAll[2:4]},
		{4, 2, wantAll[4:]},
		{5, 5, wantAll[5:]},
		{6, 2, nil},
		{100, 20, nil},
	} {
		posts, total, err := GetTimelinePostsContext(ctx, tc.offset, tc.limit)
		if err != nil {
			t.Fatalf("offset=%d limit=%d: %v", tc.offset, tc.limit, err)
		}
		if total != len(fixture) {
			t.Fatalf("offset=%d limit=%d total=%d, want %d", tc.offset, tc.limit, total, len(fixture))
		}
		if got := awemeIDs(posts); strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Fatalf("offset=%d limit=%d order = %v, want %v", tc.offset, tc.limit, got, tc.want)
		}
		for _, p := range posts {
			if len(p.Media) != 1 || p.MediaCount != 1 || p.UID == "" || p.Nickname == "" {
				t.Fatalf("post %s missing media/uid/nickname: %+v", p.AwemeID, p)
			}
			if wantFilename := p.AwemeID + ".png"; p.Media[0].Filename != wantFilename {
				t.Fatalf("post %s media filename = %q, want %q", p.AwemeID, p.Media[0].Filename, wantFilename)
			}
		}
	}
}

// TestTimelineJoinVisibilityExcludesOrphanPosts keeps the legacy obligation
// that total counts every posts row while only JOIN-visible rows are returned.
func TestTimelineJoinVisibilityExcludesOrphanPosts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orphan-timeline.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// Raw legacy connections do not enable foreign_keys, so this fixture can
	// create a legacy orphan post. Migration must not hide or invent rows.
	if _, err := raw.Exec(legacySchemaDDL); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO users (uid, nickname, dir_path) VALUES ('1', '甲', '/legacy/1')`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO posts
		(uid, aweme_id, create_time, create_time_display, desc, media_type, media_type_cn)
		VALUES
		('1', 'visible', '2026-03-01T10:00:00', '2026-03-01 10:00:00', '', 'image', '图集'),
		('ghost', 'orphan', '2026-03-02T10:00:00', '2026-03-02 10:00:00', '', 'image', '图集')`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open legacy orphan db: %v", err)
	}
	defer d.Close()
	oldDB := DB
	DB = d
	defer func() { DB = oldDB }()

	posts, total, err := GetTimelinePostsContext(context.Background(), 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Fatalf("timeline total = %d, want 2 (COUNT(*) includes orphan posts)", total)
	}
	if len(posts) != 1 || posts[0].AwemeID != "visible" {
		t.Fatalf("timeline visible posts = %+v, want only [visible]", posts)
	}
}

// expectedDateIndex computes counts/offsets from the fixture times in Go so
// the test does not merely re-run the production SQL.
func expectedDateIndex(fixture []timelineDateFixturePost, uid string, orderAsc bool) []models.DateIndexItem {
	type day struct {
		date  string
		count int
	}
	byDate := map[string]int{}
	for _, p := range fixture {
		if p.uid != uid {
			continue
		}
		byDate[p.createTime[:10]]++
	}
	days := make([]day, 0, len(byDate))
	for d, c := range byDate {
		days = append(days, day{d, c})
	}
	sort.Slice(days, func(i, j int) bool {
		if orderAsc {
			return days[i].date < days[j].date
		}
		return days[i].date > days[j].date
	})
	out := make([]models.DateIndexItem, 0, len(days))
	offset := 0
	for _, d := range days {
		out = append(out, models.DateIndexItem{
			Date:   d.date,
			Label:  d.date,
			Count:  d.count,
			Offset: offset,
		})
		offset += d.count
	}
	return out
}

func TestDateIndexMatchesFixtureInBothOrders(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()
	fixture := seedTimelineDateFixture(t)

	for _, uid := range []string{"1", "2"} {
		for _, orderAsc := range []bool{false, true} {
			got, err := GetDateIndexContext(ctx, uid, orderAsc)
			if err != nil {
				t.Fatalf("uid=%s asc=%v: %v", uid, orderAsc, err)
			}
			want := expectedDateIndex(fixture, uid, orderAsc)
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("uid=%s asc=%v date index = %+v, want %+v", uid, orderAsc, got, want)
			}
		}
	}

	// Unknown users keep returning an empty slice.
	for _, orderAsc := range []bool{false, true} {
		got, err := GetDateIndexContext(ctx, "missing", orderAsc)
		if err != nil || len(got) != 0 {
			t.Fatalf("unknown uid asc=%v = %+v, %v; want empty, nil", orderAsc, got, err)
		}
	}
}

func TestTimelineQueryPlanUsesCompositeTieBreakIndex(t *testing.T) {
	openTestDB(t)
	seedTimelineDateFixture(t)

	query := `SELECT p.id, p.uid, u.nickname, p.aweme_id, p.create_time,
		p.create_time_display, p.desc, p.media_type, p.media_type_cn ` + timelinePostsQuery
	for _, offset := range []int{0, 5000} {
		plan := explainQueryPlanArgs(t, query, 20, offset)
		var details []string
		usedComposite := false
		for _, r := range plan {
			details = append(details, r.detail)
			if strings.Contains(strings.ToLower(r.detail), "temp b-tree") {
				t.Fatalf("timeline offset=%d still sorts rows: %q\nplan: %v", offset, r.detail, details)
			}
			if strings.Contains(r.detail, "idx_posts_create_time_id") {
				usedComposite = true
			}
		}
		t.Logf("timeline offset=%d plan: %v", offset, details)
		if !usedComposite {
			t.Fatalf("timeline offset=%d does not use idx_posts_create_time_id\nplan: %v", offset, details)
		}
	}
}

func TestDateIndexQueryPlanUsesExpressionIndex(t *testing.T) {
	openTestDB(t)
	seedTimelineDateFixture(t)

	for _, orderDir := range []string{"DESC", "ASC"} {
		plan := explainQueryPlanArgs(t, dateIndexQuery(orderDir), "1")
		var details []string
		usedExpr := false
		for _, r := range plan {
			details = append(details, r.detail)
			lower := strings.ToLower(r.detail)
			if strings.Contains(lower, "temp b-tree for group by") {
				t.Fatalf("date-index %s still sorts for GROUP BY: %q\nplan: %v", orderDir, r.detail, details)
			}
			if strings.HasPrefix(r.detail, "SCAN posts") {
				t.Fatalf("date-index %s scans the posts table: %q\nplan: %v", orderDir, r.detail, details)
			}
			if strings.Contains(r.detail, "idx_posts_uid_date") {
				usedExpr = true
			}
		}
		t.Logf("date-index %s plan: %v", orderDir, details)
		if !usedExpr {
			t.Fatalf("date-index %s does not use idx_posts_uid_date\nplan: %v", orderDir, details)
		}
	}
}

// createPriorIndexSchemaDB creates a database matching the schema immediately
// before this change: all pre-existing indexes are present, but the two new
// timeline/date-index indexes are absent.
func createPriorIndexSchemaDB(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	priorDDL := legacySchemaDDL + `
	CREATE INDEX idx_posts_uid ON posts(uid);
	CREATE INDEX idx_posts_time ON posts(uid, create_time DESC);
	CREATE INDEX idx_posts_uid_created_id ON posts(uid, create_time DESC, id DESC);
	CREATE INDEX idx_posts_create_time ON posts(create_time DESC);
	CREATE INDEX idx_media_post_id ON media(post_id);
	CREATE INDEX idx_media_filename_post_id ON media(filename, post_id);
	CREATE INDEX idx_media_image ON media(post_id, part, id) WHERE type = 'image';
	`
	if _, err := raw.Exec(priorDDL); err != nil {
		t.Fatalf("create prior schema: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO users (uid, nickname, dir_path) VALUES ('12345', '北辰', '/legacy/12345')`); err != nil {
		t.Fatal(err)
	}
	res, err := raw.Exec(`INSERT INTO posts
		(uid, aweme_id, create_time, create_time_display, desc, media_type, media_type_cn)
		VALUES ('12345', 'prior-post', '2026-11-05T12:00:35', '2026-11-05 12:00:35', '旧数据', 'image', '图集')`)
	if err != nil {
		t.Fatal(err)
	}
	postID, _ := res.LastInsertId()
	if _, err := raw.Exec(`INSERT INTO media (post_id, type, filename, part)
		VALUES (?, 'image', 'prior.png', 1)`, postID); err != nil {
		t.Fatal(err)
	}
}

func assertRedundantPostIndexesAbsent(t *testing.T, d *sql.DB) {
	t.Helper()
	var count int
	if err := d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index'
		AND name IN ('idx_posts_time', 'idx_posts_create_time')`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("redundant post index count = %d, err = %v; want 0", count, err)
	}
}

func TestTimelineAndDateIndexesMigrateLegacyDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prior-index-schema.db")
	createPriorIndexSchemaDB(t, path)

	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open prior schema db: %v", err)
	}
	checkIndexes := func(stage string, db *sql.DB) {
		t.Helper()
		wantSQL := map[string]string{
			"idx_posts_create_time_id": "(create_time desc, id desc)",
			"idx_posts_uid_date":       "substr(create_time, 1, 10)",
		}
		for name, fragment := range wantSQL {
			var sqlText string
			if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&sqlText); err != nil {
				t.Fatalf("%s: index %s missing: %v", stage, name, err)
			}
			normalized := strings.ToLower(strings.Join(strings.Fields(sqlText), " "))
			if !strings.Contains(normalized, fragment) {
				t.Fatalf("%s: index %s SQL = %q, want %q", stage, name, sqlText, fragment)
			}
		}
		assertRedundantPostIndexesAbsent(t, db)
		// The remaining indexes and legacy data must survive the migration.
		for _, name := range []string{
			"idx_posts_uid", "idx_posts_uid_created_id", "idx_media_post_id",
			"idx_media_filename_post_id", "idx_media_image",
		} {
			var found string
			if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&found); err != nil {
				t.Fatalf("%s: pre-existing index %s missing: %v", stage, name, err)
			}
		}
		var posts, media int
		if err := db.QueryRow(`SELECT COUNT(*) FROM posts`).Scan(&posts); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT COUNT(*) FROM media`).Scan(&media); err != nil {
			t.Fatal(err)
		}
		if posts != 1 || media != 1 {
			t.Fatalf("%s: legacy data changed: posts=%d media=%d, want 1/1", stage, posts, media)
		}
	}
	checkIndexes("after migration", d)
	var totalIndexes int
	if err := d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index'`).Scan(&totalIndexes); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-opening twice must be a no-op for index count and rows.
	for i := 0; i < 2; i++ {
		d2, err := Open(path)
		if err != nil {
			t.Fatalf("re-open %d: %v", i+1, err)
		}
		checkIndexes(fmt.Sprintf("after re-open %d", i+1), d2)
		var count int
		if err := d2.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index'`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != totalIndexes {
			t.Fatalf("after re-open %d index count = %d, want %d", i+1, count, totalIndexes)
		}
		var integrity string
		if err := d2.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil {
			t.Fatal(err)
		}
		if integrity != "ok" {
			t.Fatalf("after re-open %d integrity_check = %q", i+1, integrity)
		}
		if err := d2.Close(); err != nil {
			t.Fatal(err)
		}
	}

	// The migrated legacy rows remain queryable through the public APIs.
	d3, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d3.Close()
	oldDB := DB
	DB = d3
	defer func() { DB = oldDB }()
	posts, total, err := GetTimelinePostsContext(context.Background(), 0, 10)
	if err != nil || total != 1 || len(posts) != 1 || posts[0].AwemeID != "prior-post" {
		t.Fatalf("migrated timeline = (%+v, %d, %v), want prior-post/1/nil", posts, total, err)
	}
	nickname, userPosts, total, err := GetUserPostsContext(t.Context(), "12345", 0, 10, false)
	if err != nil || nickname != "北辰" || total != 1 || len(userPosts) != 1 || userPosts[0].AwemeID != "prior-post" ||
		len(userPosts[0].Media) != 1 || userPosts[0].Media[0].Filename != "prior.png" {
		t.Fatalf("migrated user posts = (%q, %+v, %d, %v)", nickname, userPosts, total, err)
	}
	dates, err := GetDateIndexContext(context.Background(), "12345", false)
	if err != nil || len(dates) != 1 || dates[0].Date != "2026-11-05" || dates[0].Count != 1 || dates[0].Offset != 0 {
		t.Fatalf("migrated date index = (%+v, %v)", dates, err)
	}
}

// seedBenchmarkPosts creates a users/posts fixture without media to isolate
// the timeline and date-index query plans under benchmark.
func seedBenchmarkPosts(b *testing.B, users, postsPerUser int) {
	b.Helper()
	tx, err := DB.Begin()
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	postStmt, err := tx.Prepare(`INSERT INTO posts
		(uid, aweme_id, create_time, create_time_display, desc, media_type, media_type_cn)
		VALUES (?, ?, ?, ?, '', 'image', '图集')`)
	if err != nil {
		b.Fatal(err)
	}
	defer postStmt.Close()
	for u := 0; u < users; u++ {
		uid := fmt.Sprintf("uid-%04d", u)
		if err := ReplaceUser(tx, uid, fmt.Sprintf("user-%04d", u), "dir", "path"); err != nil {
			b.Fatal(err)
		}
		for p := 0; p < postsPerUser; p++ {
			ts := fmt.Sprintf("2026-%02d-%02dT%02d:%02d:%02d",
				1+(p/28)%12, 1+p%28, (p/60)%24, p%60, p%60)
			if _, err := postStmt.Exec(uid, fmt.Sprintf("post-%04d-%04d", u, p), ts, ts); err != nil {
				b.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkTimelineDeepOffset(b *testing.B) {
	variants := []struct {
		name string
		drop bool
	}{
		{"composite-create-time-id", false},
		{"legacy-create-time-only", true},
	}
	for _, v := range variants {
		b.Run(v.name, func(b *testing.B) {
			if err := Init(filepath.Join(b.TempDir(), "timeline-bench.db")); err != nil {
				b.Fatalf("Init: %v", err)
			}
			defer Close()
			const (
				users        = 143
				postsPerUser = 120
			)
			seedBenchmarkPosts(b, users, postsPerUser)
			if v.drop {
				if _, err := DB.Exec(`DROP INDEX idx_posts_create_time_id`); err != nil {
					b.Fatalf("drop composite index: %v", err)
				}
			}
			ctx := context.Background()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				posts, total, err := GetTimelinePostsContext(ctx, 10000, 20)
				if err != nil {
					b.Fatal(err)
				}
				if len(posts) != 20 || total != users*postsPerUser {
					b.Fatalf("timeline deep offset = len %d total %d", len(posts), total)
				}
			}
		})
	}
}

func BenchmarkDateIndexHeavyUser(b *testing.B) {
	variants := []struct {
		name string
		drop bool
	}{
		{"expression-index", false},
		{"legacy-uid-created-id", true},
	}
	for _, v := range variants {
		b.Run(v.name, func(b *testing.B) {
			if err := Init(filepath.Join(b.TempDir(), "date-index-bench.db")); err != nil {
				b.Fatalf("Init: %v", err)
			}
			defer Close()
			const (
				uid           = "heavy"
				heavyPosts    = 20000
				otherUsers    = 20
				postsPerOther = 100
			)
			tx, err := DB.Begin()
			if err != nil {
				b.Fatal(err)
			}
			if err := ReplaceUser(tx, uid, "heavy", "dir", "path"); err != nil {
				b.Fatal(err)
			}
			stmt, err := tx.Prepare(`INSERT INTO posts
				(uid, aweme_id, create_time, create_time_display, desc, media_type, media_type_cn)
				VALUES (?, ?, ?, ?, '', 'image', '图集')`)
			if err != nil {
				b.Fatal(err)
			}
			for i := 0; i < heavyPosts; i++ {
				ts := fmt.Sprintf("2025-%02d-%02dT%02d:%02d:%02d",
					1+i%12, 1+i%28, (i/60)%24, i%60, (i*7)%60)
				if _, err := stmt.Exec(uid, fmt.Sprintf("heavy-%05d", i), ts, ts); err != nil {
					b.Fatal(err)
				}
			}
			for u := 0; u < otherUsers; u++ {
				other := fmt.Sprintf("other-%02d", u)
				if err := ReplaceUser(tx, other, other, "dir", "path"); err != nil {
					b.Fatal(err)
				}
				for p := 0; p < postsPerOther; p++ {
					ts := fmt.Sprintf("2024-%02d-%02dT00:00:00", 1+p%12, 1+p%28)
					if _, err := stmt.Exec(other, fmt.Sprintf("%s-%03d", other, p), ts, ts); err != nil {
						b.Fatal(err)
					}
				}
			}
			if err := stmt.Close(); err != nil {
				b.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				b.Fatal(err)
			}
			if v.drop {
				if _, err := DB.Exec(`DROP INDEX idx_posts_uid_date`); err != nil {
					b.Fatalf("drop expression index: %v", err)
				}
			}
			ctx := context.Background()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				items, err := GetDateIndexContext(ctx, uid, false)
				if err != nil {
					b.Fatal(err)
				}
				if len(items) == 0 || items[0].Date != "2025-12-28" {
					b.Fatalf("date index unexpected: first=%+v len=%d", items[0], len(items))
				}
			}
		})
	}
}

// TestUserPostsQueriesUseExistingCompositeIndexes ensures that a fresh
// database serves the author count and both page orders without the old indexes.
func TestUserPostsQueriesUseExistingCompositeIndexes(t *testing.T) {
	openTestDB(t)
	assertRedundantPostIndexesAbsent(t, DB)
	seedTimelineDateFixture(t)

	const countQuery = `SELECT COUNT(*) FROM posts WHERE uid = ?`
	countPlan := explainQueryPlanArgs(t, countQuery, "1")
	var countDetails []string
	countUsesCovering := false
	for _, r := range countPlan {
		countDetails = append(countDetails, r.detail)
		if strings.Contains(r.detail, "USING COVERING INDEX idx_posts_uid (") {
			countUsesCovering = true
		}
		if strings.HasPrefix(r.detail, "SCAN posts") || strings.Contains(strings.ToLower(r.detail), "temp b-tree") {
			t.Fatalf("user post COUNT scans or sorts: %q\nplan: %v", r.detail, countDetails)
		}
	}
	if !countUsesCovering {
		t.Fatalf("user post COUNT does not use idx_posts_uid\nplan: %v", countDetails)
	}

	for _, orderDir := range []string{"DESC", "ASC"} {
		query := `SELECT id, aweme_id, create_time, create_time_display,
			desc, media_type, media_type_cn
			FROM posts
			WHERE uid = ?
			ORDER BY create_time ` + orderDir + `, id ` + orderDir + `
			LIMIT ? OFFSET ?`
		plan := explainQueryPlanArgs(t, query, "1", 20, 0)
		var details []string
		usedComposite := false
		for _, r := range plan {
			details = append(details, r.detail)
			if strings.Contains(strings.ToLower(r.detail), "temp b-tree") {
				t.Fatalf("user posts %s still sorts: %q\nplan: %v", orderDir, r.detail, details)
			}
			if strings.Contains(r.detail, "idx_posts_uid_created_id") {
				usedComposite = true
			}
		}
		if !usedComposite {
			t.Fatalf("user posts %s does not use idx_posts_uid_created_id\nplan: %v", orderDir, details)
		}
	}
}

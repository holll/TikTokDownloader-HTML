package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"TikTokDownloader-HTML/internal/models"
)

// seedRandomPostFixture inserts posts with explicit, possibly sparse ids.
// Every post has one image media row so the returned FeedResponse content and
// media enrichment can be verified as well.
func seedRandomPostFixture(t *testing.T, ids []int64) {
	t.Helper()
	tx, err := DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, u := range []struct{ uid, nick, dir string }{
		{"100", "甲", "UID100_甲_发布作品"},
		{"200", "乙", "UID200_乙_发布作品"},
	} {
		if err := ReplaceUser(tx, u.uid, u.nick, u.dir, "/legacy/ignored"); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range ids {
		uid := "100"
		if i%2 == 1 {
			uid = "200"
		}
		aweme := fmt.Sprintf("aweme-%d", id)
		if _, err := tx.Exec(`
			INSERT INTO posts (id, uid, aweme_id, create_time, create_time_display,
			                   desc, media_type, media_type_cn)
			VALUES (?, ?, ?, '2026-03-01T12:00:00', '2026-03-01 12:00:00', '', 'image', '图集')
		`, id, uid, aweme); err != nil {
			t.Fatalf("insert post %d: %v", id, err)
		}
		if _, err := tx.Exec(`
			INSERT INTO media (post_id, type, filename, part)
			VALUES (?, 'image', ?, 1)
		`, id, fmt.Sprintf("file-%d.png", id)); err != nil {
			t.Fatalf("insert media %d: %v", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func assertRandomResultShape(t *testing.T, posts []models.Post, ids []int64) {
	t.Helper()
	valid := make(map[string]int, len(ids))
	for _, id := range ids {
		valid[fmt.Sprintf("aweme-%d", id)] = 1
	}
	seen := make(map[string]struct{}, len(posts))
	for _, p := range posts {
		if _, ok := valid[p.AwemeID]; !ok {
			t.Fatalf("unexpected post %q", p.AwemeID)
		}
		if _, dup := seen[p.AwemeID]; dup {
			t.Fatalf("duplicate post %q in one random sample", p.AwemeID)
		}
		seen[p.AwemeID] = struct{}{}
		if p.UID == "" || p.Nickname == "" {
			t.Fatalf("post %q missing uid/nickname: %+v", p.AwemeID, p)
		}
		var id int64
		if _, err := fmt.Sscanf(p.AwemeID, "aweme-%d", &id); err != nil {
			t.Fatalf("aweme id %q: %v", p.AwemeID, err)
		}
		filename := fmt.Sprintf("file-%d.png", id)
		if len(p.Media) != 1 || p.MediaCount != 1 || p.Media[0].Filename != filename {
			t.Fatalf("post %q media = %+v count=%d, want %q", p.AwemeID, p.Media, p.MediaCount, filename)
		}
		wantURL := "/media/" + p.UID + "/" + url.PathEscape(filename)
		if p.Media[0].URL != wantURL {
			t.Fatalf("post %q media url = %q, want %q", p.AwemeID, p.Media[0].URL, wantURL)
		}
	}
}

func sampleSignature(posts []models.Post) string {
	ids := make([]string, len(posts))
	for i, p := range posts {
		ids[i] = p.AwemeID
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// seededRandomSource returns an isolated deterministic source for tests that
// need reproducible sampling across runs without touching package-level state.
func seededRandomSource(seed1, seed2 uint64) randomSource {
	r := rand.New(rand.NewPCG(seed1, seed2))
	return randomSource{intN: r.IntN, uint64N: r.Uint64N, shuffle: r.Shuffle}
}

func TestRandomSamplingEmptyDatabase(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()

	for _, limit := range []int{0, 1, 20} {
		posts, total, err := GetRandomPostsContext(ctx, limit)
		if err != nil {
			t.Fatalf("limit %d: %v", limit, err)
		}
		if total != 0 || len(posts) != 0 {
			t.Fatalf("limit %d: total=%d len=%d, want 0/0", limit, total, len(posts))
		}
	}
	if _, _, err := GetRandomPostsContext(ctx, -1); !errors.Is(err, ErrInvalidPagination) {
		t.Fatalf("negative limit error = %v, want ErrInvalidPagination", err)
	}
}

func TestRandomSamplingSmallTableCoversAllPosts(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()
	ids := []int64{5, 900, 100000}
	seedRandomPostFixture(t, ids)

	seen := make(map[string]struct{})
	signatures := make(map[string]struct{})
	for i := 0; i < 120; i++ {
		posts, total, err := GetRandomPostsContext(ctx, 2)
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if total != len(ids) || len(posts) != 2 {
			t.Fatalf("call %d: total=%d len=%d, want %d/2", i, total, len(posts), len(ids))
		}
		assertRandomResultShape(t, posts, ids)
		for _, p := range posts {
			seen[p.AwemeID] = struct{}{}
		}
		signatures[sampleSignature(posts)] = struct{}{}
	}
	if len(seen) != len(ids) {
		t.Fatalf("120 samples covered %d of %d posts; randomness is too narrow", len(seen), len(ids))
	}
	if len(signatures) < 2 {
		t.Fatalf("120 samples returned only %d distinct result sets", len(signatures))
	}

	// A limit larger than the table returns every post once, shuffled.
	all, total, err := GetRandomPostsContext(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != len(ids) || len(all) != len(ids) {
		t.Fatalf("large limit: total=%d len=%d, want %d/%d", total, len(all), len(ids), len(ids))
	}
	assertRandomResultShape(t, all, ids)
}

func TestRandomSamplingDenseContiguousIDs(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()
	ids := make([]int64, 24)
	for i := range ids {
		ids[i] = int64(101 + i)
	}
	seedRandomPostFixture(t, ids)

	seen := make(map[string]struct{})
	for call := 0; call < 300; call++ {
		posts, total, err := GetRandomPostsContext(ctx, 5)
		if err != nil {
			t.Fatalf("call %d: %v", call, err)
		}
		if total != len(ids) || len(posts) != 5 {
			t.Fatalf("call %d: total=%d len=%d, want %d/5", call, total, len(posts), len(ids))
		}
		assertRandomResultShape(t, posts, ids)
		for _, p := range posts {
			seen[p.AwemeID] = struct{}{}
		}
	}
	if len(seen) != len(ids) {
		t.Fatalf("300 dense samples covered %d of %d posts", len(seen), len(ids))
	}
}

func TestRandomSamplingSparseIDsAndLimitBoundaries(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()
	// Large gaps force the sampling path away from a dense rowid assumption.
	ids := make([]int64, 24)
	for i := range ids {
		ids[i] = int64(1+i)*1_000_003 + 7
	}
	seedRandomPostFixture(t, ids)

	seen := make(map[string]struct{})
	for call := 0; call < 300; call++ {
		posts, total, err := GetRandomPostsContext(ctx, 5)
		if err != nil {
			t.Fatalf("call %d: %v", call, err)
		}
		if total != len(ids) || len(posts) != 5 {
			t.Fatalf("call %d: total=%d len=%d, want %d/5", call, total, len(posts), len(ids))
		}
		assertRandomResultShape(t, posts, ids)
		for _, p := range posts {
			seen[p.AwemeID] = struct{}{}
		}
	}
	if len(seen) != len(ids) {
		t.Fatalf("300 sparse samples covered %d of %d posts", len(seen), len(ids))
	}

	// limit=0 keeps the old DB-layer behavior: total is still reported, no
	// posts are selected (the HTTP layer maps limit=0 to its default limit).
	posts, total, err := GetRandomPostsContext(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != len(ids) || len(posts) != 0 {
		t.Fatalf("limit=0: total=%d len=%d, want %d/0", total, len(posts), len(ids))
	}

	posts, total, err = GetRandomPostsContext(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if total != len(ids) || len(posts) != len(ids) {
		t.Fatalf("large limit: total=%d len=%d, want %d/%d", total, len(posts), len(ids), len(ids))
	}
	assertRandomResultShape(t, posts, ids)

	if _, _, err := GetRandomPostsContext(ctx, -3); !errors.Is(err, ErrInvalidPagination) {
		t.Fatalf("negative limit error = %v, want ErrInvalidPagination", err)
	}
}

// explainQueryPlanArgs is explainQueryPlan with bound placeholders.
func explainQueryPlanArgs(t *testing.T, query string, args ...interface{}) []planRow {
	t.Helper()
	rows, err := DB.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query, args...)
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

func TestRandomSamplingQueryPlansAvoidFullSort(t *testing.T) {
	openTestDB(t)
	seedRandomPostFixture(t, []int64{1, 2, 3, 100, 5000})

	// Every statement used by the sampled path is either a primary-key lookup
	// or the explicit visible-id scan for reservoir sampling. None sorts.
	cases := []struct {
		name  string
		query string
		args  []interface{}
	}{
		{
			name:  "count",
			query: "SELECT COUNT(*) FROM posts",
		},
		{
			name:  "min/max scalar seeks",
			query: randomMinMaxQuery,
		},
		{
			name: "rejection candidates",
			query: "SELECT p.id, p.uid, u.nickname, p.aweme_id, p.create_time, " +
				"p.create_time_display, p.desc, p.media_type, p.media_type_cn " +
				randomPostsByIDsQuery(3),
			args: []interface{}{1, 2, 3},
		},
		{
			name:  "reservoir visible ids",
			query: randomVisibleIDsQuery,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainQueryPlanArgs(t, tc.query, tc.args...)
			var details []string
			for _, r := range plan {
				details = append(details, r.detail)
				lower := strings.ToLower(r.detail)
				if strings.Contains(lower, "temp b-tree") || strings.Contains(lower, "order by random") || strings.Contains(lower, "random()") {
					t.Fatalf("plan still sorts/materializes random values: %q\nplan: %v", r.detail, details)
				}
			}
			if len(details) == 0 {
				t.Fatalf("empty plan for %s", tc.name)
			}
		})
	}

	// MIN/MAX must use independent primary-key seeks, not another table scan.
	plan := explainQueryPlanArgs(t, randomMinMaxQuery)
	var details []string
	searches := 0
	for _, r := range plan {
		details = append(details, r.detail)
		if strings.Contains(r.detail, "SEARCH posts") {
			searches++
		}
	}
	if searches < 2 {
		t.Fatalf("MIN/MAX did not use two primary-key searches: %v", details)
	}

	// The production sampling SQL never contains ORDER BY RANDOM; the legacy
	// query remains only as the benchmark oracle below.
	for _, q := range []string{
		randomPostsJoin,
		randomVisibleIDsQuery,
		randomMinMaxQuery,
		randomPostsByIDsQuery(4),
		"SELECT COUNT(*) FROM posts",
	} {
		upper := strings.ToUpper(q)
		if strings.Contains(upper, "ORDER BY RANDOM") || strings.Contains(upper, "RANDOM()") {
			t.Fatalf("production query still uses ORDER BY RANDOM(): %s", q)
		}
	}
}

// TestRandomSamplingUnevenHoleIsUniformWithSeededRNG builds two dense id
// clusters separated by a huge gap. A random-id window or rank fallback tied
// to the id span would overwhelmingly pick the first row after the gap; a
// uniform sampler must reach every post over repeated deterministic seeds.
func TestRandomSamplingUnevenHoleIsUniformWithSeededRNG(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()
	ids := []int64{
		1, 2, 3, 4, 5, 6, 7, 8,
		1_000_000_000, 1_000_000_001, 1_000_000_002, 1_000_000_003,
		1_000_000_004, 1_000_000_005, 1_000_000_006, 1_000_000_007,
	}
	seedRandomPostFixture(t, ids)

	seen := make(map[string]int, len(ids))
	for seed := uint64(0); seed < 400; seed++ {
		posts, total, err := getRandomPostsContext(ctx, 1, seededRandomSource(seed+1, seed+1001))
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if total != len(ids) || len(posts) != 1 {
			t.Fatalf("seed %d: total=%d len=%d, want %d/1", seed, total, len(posts), len(ids))
		}
		assertRandomResultShape(t, posts, ids)
		seen[posts[0].AwemeID]++
	}
	for _, id := range ids {
		if seen[fmt.Sprintf("aweme-%d", id)] == 0 {
			t.Fatalf("uneven id gap never sampled aweme-%d; counts=%v", id, seen)
		}
	}
}

// TestRandomSamplingRejectionBudgetFallsBackToReservoir forces every
// rejection draw to hit the last visible id (24). The bounded budget then
// runs out with only that partial row. The partial sample must be discarded
// before reservoir sampling: with intN returning n-1 the reservoir replaces
// nothing and keeps its first five enumerated rows, which cannot include the
// last id in ascending scan order.
func TestRandomSamplingRejectionBudgetFallsBackToReservoir(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()
	ids := make([]int64, 24)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	seedRandomPostFixture(t, ids)

	rng := randomSource{
		intN:    func(n int) int { return n - 1 },
		uint64N: func(n uint64) uint64 { return n - 1 },
		shuffle: func(int, func(int, int)) {},
	}
	posts, total, err := getRandomPostsContext(ctx, 5, rng)
	if err != nil {
		t.Fatal(err)
	}
	if total != len(ids) || len(posts) != 5 {
		t.Fatalf("total=%d len=%d, want %d/5", total, len(posts), len(ids))
	}
	assertRandomResultShape(t, posts, ids)
	for _, p := range posts {
		if p.AwemeID == "aweme-24" {
			t.Fatalf("partial rejection row aweme-24 leaked into reservoir result %s", sampleSignature(posts))
		}
	}
}

// insertOrphanPost creates a posts row whose uid has no matching users row.
// Legacy databases can contain such rows because foreign_keys is only enforced
// on connections opened with the pragma enabled. The posts row is counted by
// COUNT(*) but excluded by the JOIN used for feed visibility.
func insertOrphanPost(t *testing.T, id int64, awemeID string) {
	t.Helper()
	ctx := context.Background()
	conn, err := DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
			t.Errorf("restore foreign_keys: %v", err)
		}
	}()
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO posts (id, uid, aweme_id, create_time, create_time_display,
		                   desc, media_type, media_type_cn)
		VALUES (?, 'ghost-user', ?, '2026-03-01T12:00:00', '2026-03-01 12:00:00',
		        '', 'image', '图集')
	`, id, awemeID); err != nil {
		t.Fatalf("insert orphan post %d: %v", id, err)
	}
}

func TestRandomSamplingCountsOrphansButReturnsVisibleRowsOnly(t *testing.T) {
	openTestDB(t)
	ctx := context.Background()
	visibleIDs := make([]int64, 0, 24)
	for id := int64(1); id <= 25; id++ {
		if id == 13 {
			continue
		}
		visibleIDs = append(visibleIDs, id)
	}
	seedRandomPostFixture(t, visibleIDs)
	// One orphan inside the dense id range (rejection candidate) and one at
	// the end (changes MIN/MAX and total without becoming visible).
	insertOrphanPost(t, 13, "orphan-13")
	insertOrphanPost(t, 26, "orphan-26")

	for seed := uint64(0); seed < 200; seed++ {
		posts, total, err := getRandomPostsContext(ctx, 5, seededRandomSource(seed+1, seed+77))
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if total != len(visibleIDs)+2 || len(posts) != 5 {
			t.Fatalf("seed %d: total=%d len=%d, want %d/5", seed, total, len(posts), len(visibleIDs)+2)
		}
		assertRandomResultShape(t, posts, visibleIDs)
	}

	all, total, err := getRandomPostsContext(ctx, 100, seededRandomSource(3, 99))
	if err != nil {
		t.Fatal(err)
	}
	if total != len(visibleIDs)+2 || len(all) != len(visibleIDs) {
		t.Fatalf("large limit: total=%d len=%d, want %d/%d", total, len(all), len(visibleIDs)+2, len(visibleIDs))
	}
	assertRandomResultShape(t, all, visibleIDs)
}

// legacyRandomPosts uses the pre-optimization full-table random sort as the
// benchmark oracle. It is test-only and is not used by the server.
const legacyRandomPostsQuery = `FROM posts p
	JOIN users u ON u.uid = p.uid
	ORDER BY RANDOM()
	LIMIT ?`

func legacyRandomPosts(ctx context.Context, limit int) ([]models.Post, int, error) {
	var total int
	var posts []models.Post
	err := withReadTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM posts").Scan(&total); err != nil {
			return err
		}
		metas, err := fetchPostsCore(ctx, tx, legacyRandomPostsQuery, limit)
		if err != nil {
			return err
		}
		posts, err = metasToPosts(ctx, tx, metas)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return posts, total, nil
}

func seedRandomBenchmark(b *testing.B, users, postsPerUser int) {
	b.Helper()
	if err := Init(filepath.Join(b.TempDir(), "random-bench.db")); err != nil {
		b.Fatalf("Init: %v", err)
	}
	b.Cleanup(Close)

	tx, err := DB.Begin()
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	userStmt, err := tx.Prepare(`INSERT INTO users (uid, nickname, dir_name, dir_path) VALUES (?, ?, ?, ?)`)
	if err != nil {
		b.Fatal(err)
	}
	defer userStmt.Close()
	postStmt, err := tx.Prepare(`
		INSERT INTO posts (id, uid, aweme_id, create_time, create_time_display,
		                   desc, media_type, media_type_cn)
		VALUES (?, ?, ?, ?, ?, '', 'image', '图集')`)
	if err != nil {
		b.Fatal(err)
	}
	defer postStmt.Close()
	mediaStmt, err := tx.Prepare(`INSERT INTO media (post_id, type, filename, part) VALUES (?, 'image', ?, 1)`)
	if err != nil {
		b.Fatal(err)
	}
	defer mediaStmt.Close()

	var postID int64
	for u := 0; u < users; u++ {
		uid := fmt.Sprintf("uid-%04d", u)
		if _, err := userStmt.Exec(uid, fmt.Sprintf("user-%04d", u),
			fmt.Sprintf("UID%s_发布作品", uid), "/legacy/path"); err != nil {
			b.Fatal(err)
		}
		for p := 0; p < postsPerUser; p++ {
			postID++
			if _, err := postStmt.Exec(postID, uid, fmt.Sprintf("aweme-%d", postID),
				"2026-01-01T00:00:00", "2026-01-01 00:00:00"); err != nil {
				b.Fatal(err)
			}
			if _, err := mediaStmt.Exec(postID, fmt.Sprintf("image-%d.png", postID)); err != nil {
				b.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkRandomPosts(b *testing.B) {
	const (
		users        = 100
		postsPerUser = 1000
	)
	seedRandomBenchmark(b, users, postsPerUser)
	ctx := context.Background()

	b.Run("sampled", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, _, err := GetRandomPostsContext(ctx, 20); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("legacy-order-random", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, _, err := legacyRandomPosts(ctx, 20); err != nil {
				b.Fatal(err)
			}
		}
	})
}

package db

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"TikTokDownloader-HTML/internal/models"
)

func seedReadCacheData(t *testing.T) {
	t.Helper()
	tx, err := DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, u := range []struct{ uid, nick string }{{"42", "用户42"}, {"43", "用户43"}} {
		if err := ReplaceUser(tx, u.uid, u.nick, "UID"+u.uid+"_发布作品", "/legacy/"+u.uid); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 3; i++ {
		p := &models.Post{
			AwemeID:           fmt.Sprintf("a%d", i),
			CreateTime:        fmt.Sprintf("2026-01-%02dT00:00:00", i),
			CreateTimeDisplay: fmt.Sprintf("2026-01-%02d 00:00:00", i),
			Desc:              fmt.Sprintf("desc-%d", i),
			MediaType:         "image",
			MediaTypeCN:       "图集",
		}
		postID, err := InsertPost(tx, "42", p)
		if err != nil {
			t.Fatal(err)
		}
		if err := InsertMedia(tx, postID, &models.Media{
			Type: "image", Filename: fmt.Sprintf("f%d.png", i), Part: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	p := &models.Post{
		AwemeID:           "b1",
		CreateTime:        "2026-02-01T00:00:00",
		CreateTimeDisplay: "2026-02-01 00:00:00",
		Desc:              "desc-b1",
		MediaType:         "video",
		MediaTypeCN:       "视频",
	}
	postID, err := InsertPost(tx, "43", p)
	if err != nil {
		t.Fatal(err)
	}
	if err := InsertMedia(tx, postID, &models.Media{Type: "video", Filename: "v.mp4", Part: 1}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func insertCachedUser(t *testing.T, uid string) {
	t.Helper()
	tx, err := DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := ReplaceUser(tx, uid, "用户"+uid, "UID"+uid+"_发布作品", "/legacy/"+uid); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestReadCacheHitMissAndMutationIsolation(t *testing.T) {
	openTestDB(t)
	seedReadCacheData(t)
	ctx := context.Background()

	base := GetReadCacheStats()

	// First read of a user page is a miss.
	_, posts, total, err := GetUserPostsContext(ctx, "42", 0, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(posts) != 2 || posts[0].AwemeID != "a3" || posts[1].AwemeID != "a2" {
		t.Fatalf("first page: total=%d posts=%+v", total, posts)
	}
	if len(posts[0].Media) != 1 {
		t.Fatalf("first page post media missing: %+v", posts[0])
	}
	first := GetReadCacheStats()
	if first.Misses != base.Misses+1 || first.Hits != base.Hits {
		t.Fatalf("first read stats = %+v, base = %+v; want one miss", first, base)
	}

	// Mutating the returned slice must not modify the cached value.
	posts[0].Desc = "mutated"
	posts[0].Media[0].Filename = "mutated.png"
	posts[0].Media[0].URL = "/mutated"

	_, again, totalAgain, err := GetUserPostsContext(ctx, "42", 0, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if totalAgain != 3 || again[0].AwemeID != "a3" || again[0].Desc != "desc-3" ||
		again[0].Media[0].Filename != "f3.png" || again[0].Media[0].URL != "/media/42/f3.png" {
		t.Fatalf("cached value was mutated through the returned slice: %+v", again[0])
	}
	second := GetReadCacheStats()
	if second.Hits != first.Hits+1 || second.Misses != first.Misses {
		t.Fatalf("second read stats = %+v, first = %+v; want one hit", second, first)
	}

	// Every parameter that affects the query must isolate its own cache key.
	paramCases := []struct {
		name      string
		uid       string
		offset    int
		limit     int
		orderAsc  bool
		wantFirst string
	}{
		{"offset", "42", 2, 2, false, "a1"},
		{"limit", "42", 0, 1, false, "a3"},
		{"order", "42", 0, 2, true, "a1"},
		{"uid", "43", 0, 2, false, "b1"},
	}
	for _, tc := range paramCases {
		before := GetReadCacheStats()
		_, got, _, err := GetUserPostsContext(ctx, tc.uid, tc.offset, tc.limit, tc.orderAsc)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(got) == 0 || got[0].AwemeID != tc.wantFirst {
			t.Fatalf("%s: first post = %+v, want %s", tc.name, got, tc.wantFirst)
		}
		after := GetReadCacheStats()
		if after.Misses != before.Misses+1 || after.Hits != before.Hits {
			t.Fatalf("%s: stats = %+v, before = %+v; want one miss", tc.name, after, before)
		}
	}

	// ListUsers.
	before := GetReadCacheStats()
	users, err := ListUsersContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 {
		t.Fatalf("ListUsers len = %d, want 2", len(users))
	}
	users[0].Nickname = "mutated"
	usersAgain, err := ListUsersContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if usersAgain[0].Nickname == "mutated" {
		t.Fatal("ListUsers cache value was mutated through the returned slice")
	}
	after := GetReadCacheStats()
	if after.Misses != before.Misses+1 || after.Hits != before.Hits+1 {
		t.Fatalf("ListUsers stats = %+v, before = %+v; want one miss and one hit", after, before)
	}

	// Date index, both orders.
	for _, orderAsc := range []bool{false, true} {
		before := GetReadCacheStats()
		items, err := GetDateIndexContext(ctx, "42", orderAsc)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 3 {
			t.Fatalf("date index (asc=%t) len = %d, want 3", orderAsc, len(items))
		}
		if _, err := GetDateIndexContext(ctx, "42", orderAsc); err != nil {
			t.Fatal(err)
		}
		after := GetReadCacheStats()
		if after.Misses != before.Misses+1 || after.Hits != before.Hits+1 {
			t.Fatalf("date index (asc=%t) stats = %+v, before = %+v; want one miss and one hit", orderAsc, after, before)
		}
	}
	// A different uid is isolated from the date-index entries above.
	before = GetReadCacheStats()
	if _, err := GetDateIndexContext(ctx, "43", false); err != nil {
		t.Fatal(err)
	}
	if after = GetReadCacheStats(); after.Misses != before.Misses+1 {
		t.Fatalf("date index uid isolation stats = %+v, before = %+v", after, before)
	}

	// Timeline, different offset/limit pairs are separate keys.
	for _, page := range []struct{ offset, limit int }{{0, 2}, {2, 2}} {
		before := GetReadCacheStats()
		got, total, err := GetTimelinePostsContext(ctx, page.offset, page.limit)
		if err != nil {
			t.Fatal(err)
		}
		if total != 4 || len(got) != 2 {
			t.Fatalf("timeline(%d,%d) total=%d len=%d", page.offset, page.limit, total, len(got))
		}
		if _, _, err := GetTimelinePostsContext(ctx, page.offset, page.limit); err != nil {
			t.Fatal(err)
		}
		after := GetReadCacheStats()
		if after.Misses != before.Misses+1 || after.Hits != before.Hits+1 {
			t.Fatalf("timeline(%d,%d) stats = %+v, before = %+v; want one miss and one hit",
				page.offset, page.limit, after, before)
		}
	}

	// Invalid pagination and canceled contexts must not touch or populate the
	// cache.
	before = GetReadCacheStats()
	if _, _, _, err := GetUserPostsContext(ctx, "42", -1, 2, false); !errors.Is(err, ErrInvalidPagination) {
		t.Fatalf("negative offset error = %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := GetUserPostsContext(canceled, "42", 0, 2, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context error = %v", err)
	}
	if after = GetReadCacheStats(); after.Hits != before.Hits || after.Misses != before.Misses {
		t.Fatalf("error/canceled reads touched cache: after=%+v before=%+v", after, before)
	}

	// /api/random is intentionally never cached.
	before = GetReadCacheStats()
	for i := 0; i < 2; i++ {
		if _, _, err := GetRandomPostsContext(ctx, 2); err != nil {
			t.Fatal(err)
		}
	}
	if after = GetReadCacheStats(); after.Hits != before.Hits || after.Misses != before.Misses {
		t.Fatalf("random reads touched the cache: after=%+v before=%+v", after, before)
	}
}

func TestReadCacheDoesNotCacheQueryErrors(t *testing.T) {
	openTestDB(t)
	seedReadCacheData(t)
	ctx := context.Background()

	// Close only the underlying handle: the package-level DB stays non-nil so
	// reads reach the driver and fail, without invalidating the cache.
	if err := DB.Close(); err != nil {
		t.Fatal(err)
	}
	before := GetReadCacheStats()
	for i := 0; i < 2; i++ {
		if _, err := ListUsersContext(ctx); err == nil {
			t.Fatal("ListUsersContext succeeded on a closed database")
		}
	}
	after := GetReadCacheStats()
	if after.Misses != before.Misses+2 || after.Hits != before.Hits {
		t.Fatalf("failed reads stats = %+v, before = %+v; errors must not be cached", after, before)
	}
	if after.Entries != before.Entries {
		t.Fatalf("failed reads added cache entries: final=%d before=%d", after.Entries, before.Entries)
	}
}

func TestReadCacheClearedAcrossInitAndClose(t *testing.T) {
	root := t.TempDir()
	pathA := filepath.Join(root, "a.db")
	pathB := filepath.Join(root, "b.db")
	ctx := context.Background()

	if err := Init(pathA); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(Close)

	insertCachedUser(t, "1")
	users, err := ListUsersContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].UID != "1" {
		t.Fatalf("database A users = %+v", users)
	}
	if _, err := ListUsersContext(ctx); err != nil {
		t.Fatal(err)
	}

	// Switching to another database instance must clear cached results.
	if err := Init(pathB); err != nil {
		t.Fatal(err)
	}
	if stats := GetReadCacheStats(); stats.Entries != 0 {
		t.Fatalf("Init left %d cached entries behind", stats.Entries)
	}
	insertCachedUser(t, "2")
	users, err = ListUsersContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].UID != "2" {
		t.Fatalf("database B users = %+v, stale data from A must not be served", users)
	}
	if _, err := ListUsersContext(ctx); err != nil {
		t.Fatal(err)
	}

	// Close must drop cache entries as well.
	Close()
	if stats := GetReadCacheStats(); stats.Entries != 0 {
		t.Fatalf("Close left %d cached entries behind", stats.Entries)
	}

	// Reopening A must serve A's rows, not B's cached rows.
	if err := Init(pathA); err != nil {
		t.Fatal(err)
	}
	users, err = ListUsersContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].UID != "1" {
		t.Fatalf("reopened database A users = %+v", users)
	}
}

func readCacheSnapshot(c *readCacheState) (entries, bytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries), c.bytes
}

func waitForReadCacheMisses(t *testing.T, c *readCacheState, want uint64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		c.mu.Lock()
		got := c.misses
		c.mu.Unlock()
		if got >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d cache misses, got %d", want, got)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestReadCacheTTLExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	c := newReadCache(time.Minute, 4, 1<<20)
	c.now = func() time.Time { return now }
	ctx := context.Background()

	calls := 0
	load := func(context.Context) ([]byte, error) {
		calls++
		return []byte("value"), nil
	}
	get := func() string {
		t.Helper()
		data, err := c.getOrCompute(ctx, "k", load)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	if got := get(); got != "value" || calls != 1 {
		t.Fatalf("first read = %q, calls=%d", got, calls)
	}
	if got := get(); got != "value" || calls != 1 {
		t.Fatalf("hit recomputed: calls=%d", calls)
	}
	now = now.Add(30 * time.Second)
	if got := get(); got != "value" || calls != 1 {
		t.Fatalf("hit within TTL recomputed: calls=%d", calls)
	}
	now = now.Add(31 * time.Second)
	if got := get(); got != "value" || calls != 2 {
		t.Fatalf("expired entry was not recomputed: calls=%d", calls)
	}
	c.mu.Lock()
	hits, misses := c.hits, c.misses
	c.mu.Unlock()
	if hits != 2 || misses != 2 {
		t.Fatalf("TTL stats hits=%d misses=%d, want 2/2", hits, misses)
	}
}

func TestReadCacheLRUAndByteCapacity(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	c := newReadCache(time.Minute, 2, 1<<20)
	c.now = func() time.Time { return now }
	ctx := context.Background()
	loads := map[string]int{}
	load := func(key string) func(context.Context) ([]byte, error) {
		return func(context.Context) ([]byte, error) {
			loads[key]++
			return []byte(key), nil
		}
	}
	get := func(key string) {
		t.Helper()
		data, err := c.getOrCompute(ctx, key, load(key))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != key {
			t.Fatalf("get(%q) = %q", key, data)
		}
	}

	get("a")
	get("b")
	get("a") // touch a so b becomes least recently used
	get("c") // evicts b, not a
	if entries, _ := readCacheSnapshot(c); entries != 2 {
		t.Fatalf("LRU entries = %d, want 2", entries)
	}
	get("a") // still cached
	if loads["a"] != 1 {
		t.Fatalf("a was incorrectly evicted: loads=%d", loads["a"])
	}
	get("b") // had to be recomputed
	if loads["b"] != 2 {
		t.Fatalf("b was not evicted: loads=%d", loads["b"])
	}

	// The byte budget is key+payload bytes and skips oversized values.
	small := newReadCache(time.Minute, 10, 12)
	small.now = c.now
	smallLoads := 0
	smallLoad := func(context.Context) ([]byte, error) {
		smallLoads++
		return []byte("123456789"), nil // 9 payload bytes + 1 key byte = 10
	}
	if _, err := small.getOrCompute(ctx, "a", smallLoad); err != nil {
		t.Fatal(err)
	}
	if _, err := small.getOrCompute(ctx, "b", smallLoad); err != nil {
		t.Fatal(err)
	}
	if entries, bytes := readCacheSnapshot(small); entries != 1 || bytes != 10 {
		t.Fatalf("byte-limited cache entries=%d bytes=%d, want 1/10", entries, bytes)
	}
	if smallLoads != 2 {
		t.Fatalf("small loads = %d, want 2", smallLoads)
	}
	// A single value larger than the whole budget is returned but not cached.
	if _, err := small.getOrCompute(ctx, "oversized", smallLoad); err != nil {
		t.Fatal(err)
	}
	if _, err := small.getOrCompute(ctx, "oversized", smallLoad); err != nil {
		t.Fatal(err)
	}
	if smallLoads != 4 {
		t.Fatalf("oversized value was cached: loads=%d, want 4", smallLoads)
	}
	if entries, bytes := readCacheSnapshot(small); entries != 1 || bytes != 10 {
		t.Fatalf("oversized value changed cache: entries=%d bytes=%d", entries, bytes)
	}
}

func TestReadCacheSingleFlight(t *testing.T) {
	c := newReadCache(time.Minute, 4, 1<<20)
	ctx := context.Background()

	const n = 8
	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce sync.Once
	var calls atomic.Int32
	results := make(chan []byte, n)
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, err := c.getOrCompute(ctx, "k", func(context.Context) ([]byte, error) {
				calls.Add(1)
				startOnce.Do(func() { close(started) })
				<-release
				return []byte("value"), nil
			})
			results <- data
			errs <- err
		}()
	}
	<-started
	// All callers have registered a miss while the leader is still computing.
	waitForReadCacheMisses(t, c, n)
	close(release)
	wg.Wait()
	close(results)
	close(errs)

	if calls.Load() != 1 {
		t.Fatalf("singleflight computed %d times, want 1", calls.Load())
	}
	for data := range results {
		if string(data) != "value" {
			t.Fatalf("singleflight result = %q", data)
		}
	}
	for err := range errs {
		if err != nil {
			t.Fatalf("singleflight error = %v", err)
		}
	}
}

func TestReadCacheCanceledLeaderDoesNotCancelWaiter(t *testing.T) {
	c := newReadCache(time.Minute, 4, 1<<20)
	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	defer cancelLeader()

	started := make(chan struct{})
	var calls atomic.Int32
	leaderErr := make(chan error, 1)
	go func() {
		_, err := c.getOrCompute(leaderCtx, "k", func(ctx context.Context) ([]byte, error) {
			if calls.Add(1) == 1 {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return []byte("fresh"), nil
		})
		leaderErr <- err
	}()
	<-started

	waiterData := make(chan []byte, 1)
	waiterErr := make(chan error, 1)
	go func() {
		data, err := c.getOrCompute(context.Background(), "k", func(context.Context) ([]byte, error) {
			calls.Add(1)
			return []byte("fresh"), nil
		})
		waiterData <- data
		waiterErr <- err
	}()
	waitForReadCacheMisses(t, c, 2)

	cancelLeader()
	if err := <-leaderErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("leader error = %v, want context.Canceled", err)
	}
	if err := <-waiterErr; err != nil {
		t.Fatalf("waiter error = %v", err)
	}
	if got := string(<-waiterData); got != "fresh" {
		t.Fatalf("waiter data = %q, want fresh", got)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want leader+retry = 2", calls.Load())
	}
}

func TestReadCacheInvalidationDropsInFlightResult(t *testing.T) {
	c := newReadCache(time.Minute, 4, 1<<20)
	ctx := context.Background()

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan []byte, 1)
	errs := make(chan error, 1)
	go func() {
		data, err := c.getOrCompute(ctx, "k", func(context.Context) ([]byte, error) {
			close(started)
			<-release
			return []byte("stale"), nil
		})
		done <- data
		errs <- err
	}()
	<-started

	c.reset()
	close(release)
	if data := <-done; string(data) != "stale" {
		t.Fatalf("in-flight caller data = %q", data)
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if entries, _ := readCacheSnapshot(c); entries != 0 {
		t.Fatalf("invalidated in-flight computation published an entry: entries=%d", entries)
	}

	calls := 0
	fresh, err := c.getOrCompute(ctx, "k", func(context.Context) ([]byte, error) {
		calls++
		return []byte("fresh"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(fresh) != "fresh" || calls != 1 {
		t.Fatalf("fresh read = %q calls=%d", fresh, calls)
	}
}

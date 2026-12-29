package handler

import (
	"errors"
	"log"
	"math"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/models"
)

// VolumeDir is the root directory containing user media folders.
var VolumeDir string

const (
	errInternalServer = "internal server error"
	errInvalidPage    = "invalid pagination"
)

func setPrivateNoStore(c *gin.Context) {
	c.Header("Cache-Control", CacheControlNoStore)
}

func writeDBError(c *gin.Context, err error) {
	setPrivateNoStore(c)
	if errors.Is(err, db.ErrInvalidPagination) {
		c.JSON(http.StatusBadRequest, gin.H{"error": errInvalidPage})
		return
	}
	log.Printf("[api] 数据库查询失败 %s %s: %v", c.Request.Method, c.Request.URL.Path, err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": errInternalServer})
}

// parseOffset validates a non-negative offset query parameter. Values that do
// not parse, are negative or overflow are rejected.
func parseOffset(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 0 || v > math.MaxInt32 {
		return 0, db.ErrInvalidPagination
	}
	return int(v), nil
}

// parseLimit parses a limit query parameter, rejecting malformed/overflowing
// input while preserving the historical clamping to [1, 100].
func parseLimit(raw string, def int) (int, error) {
	if raw == "" {
		return def, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 0 || v > math.MaxInt32 {
		return 0, db.ErrInvalidPagination
	}
	if v == 0 {
		// Historical behavior: limit=0 falls back to the default limit.
		return def, nil
	}
	if v > 100 {
		return 100, nil
	}
	return int(v), nil
}

// ── GET /api/users ───────────────────────────────────────────

// ListUsers returns a summary of all users from the database.
func ListUsers(c *gin.Context) {
	setPrivateNoStore(c)
	summaries, err := db.ListUsersContext(c.Request.Context())
	if err != nil {
		writeDBError(c, err)
		return
	}
	if summaries == nil {
		summaries = []models.UserSummary{}
	}
	c.JSON(http.StatusOK, summaries)
}

// ── GET /api/users/:uid ──────────────────────────────────────

// GetUserPosts returns paginated posts for a single user from the database.
func GetUserPosts(c *gin.Context) {
	setPrivateNoStore(c)
	uid := c.Param("uid")
	offset, err := parseOffset(c.DefaultQuery("offset", "0"))
	if err != nil {
		writeDBError(c, err)
		return
	}
	limit, err := parseLimit(c.DefaultQuery("limit", "20"), 20)
	if err != nil {
		writeDBError(c, err)
		return
	}
	orderAsc := c.DefaultQuery("order", "desc") == "asc"

	nickname, posts, total, profile, err := db.GetUserPostsWithProfileContext(c.Request.Context(), uid, offset, limit, orderAsc)
	if err != nil {
		writeDBError(c, err)
		return
	}
	if posts == nil {
		posts = []models.Post{}
	}

	authorName := nickname
	var avatarURL string
	if profile != nil {
		if profile.Nickname != "" {
			authorName = profile.Nickname
		}
		avatarURL = profile.AvatarURL
	}
	// User reels need the same author identity as cross-user feeds.
	for i := range posts {
		posts[i].UID = uid
		posts[i].Nickname = authorName
		posts[i].AvatarURL = avatarURL
	}
	c.JSON(http.StatusOK, models.UserDetail{
		Profile:  profile,
		UID:      uid,
		Nickname: nickname,
		Posts:    posts,
		HasMore:  offset+len(posts) < total,
		Total:    total,
	})
}

// ── GET /api/random ──────────────────────────────────────────

// GetRandomPosts returns a random selection of posts across all users.
func GetRandomPosts(c *gin.Context) {
	setPrivateNoStore(c)
	limit, err := parseLimit(c.DefaultQuery("limit", "20"), 20)
	if err != nil {
		writeDBError(c, err)
		return
	}

	posts, total, err := db.GetRandomPostsContext(c.Request.Context(), limit)
	if err != nil {
		writeDBError(c, err)
		return
	}
	if posts == nil {
		posts = []models.Post{}
	}

	c.JSON(http.StatusOK, models.FeedResponse{
		Posts:   posts,
		HasMore: len(posts) == limit, // always more until empty
		Total:   total,
	})
}

// ── GET /api/users/:uid/date-index ────────────────────────────

// GetDateIndex returns per-date post counts and cumulative offsets for a user.
func GetDateIndex(c *gin.Context) {
	setPrivateNoStore(c)
	uid := c.Param("uid")
	orderAsc := c.DefaultQuery("order", "desc") == "asc"

	items, err := db.GetDateIndexContext(c.Request.Context(), uid, orderAsc)
	if err != nil {
		writeDBError(c, err)
		return
	}
	if items == nil {
		items = []models.DateIndexItem{}
	}
	c.JSON(http.StatusOK, items)
}

// ── GET /api/timeline ────────────────────────────────────────

// GetTimelinePosts returns video/mixed posts from all users ordered by time.
func GetTimelinePosts(c *gin.Context) {
	setPrivateNoStore(c)
	offset, err := parseOffset(c.DefaultQuery("offset", "0"))
	if err != nil {
		writeDBError(c, err)
		return
	}
	limit, err := parseLimit(c.DefaultQuery("limit", "20"), 20)
	if err != nil {
		writeDBError(c, err)
		return
	}

	posts, total, err := db.GetTimelinePostsContext(c.Request.Context(), offset, limit)
	if err != nil {
		writeDBError(c, err)
		return
	}
	if posts == nil {
		posts = []models.Post{}
	}

	c.JSON(http.StatusOK, models.FeedResponse{
		Posts:   posts,
		HasMore: offset+len(posts) < total,
		Total:   total,
	})
}

package models

import "time"

// ── Core data models (aligned with Python dataclasses) ────────

// MediaFile represents a single parsed media filename
type MediaFile struct {
	DateTime    time.Time
	DateTimeStr string
	DateTimeISO string
	TypeCN      string // "视频" | "图集" | "实况"
	TypeEN      string // "video" | "image" | "mixed"
	Nickname    string
	Desc        string
	Part        int
	Ext         string
	Filename    string
	CoverKind   string // "cover" or "motion" for video sidecars
}

// Media is one item (image or video) inside a Post
type Media struct {
	Type             string `json:"type"` // "video" | "image"
	Filename         string `json:"filename"`
	Part             int    `json:"part"`
	URL              string `json:"url"` // frontend-ready src path
	Poster           string `json:"poster,omitempty"`
	PosterURL        string `json:"poster_url,omitempty"`
	Thumbnail        string `json:"thumbnail,omitempty"`
	AnimatedCoverURL string `json:"animated_cover_url,omitempty"`
}

// Post is a single 作品 containing one or more Media
type Post struct {
	AwemeID           string  `json:"aweme_id"`
	CreateTime        string  `json:"create_time"`
	CreateTimeDisplay string  `json:"create_time_display"`
	Desc              string  `json:"desc"`
	MediaType         string  `json:"media_type"`    // "video" | "image" | "mixed"
	MediaTypeCN       string  `json:"media_type_cn"` // "视频" | "图集" | "实况"
	Media             []Media `json:"media"`
	MediaCount        int     `json:"media_count"`
	UID               string  `json:"uid,omitempty"`      // filled for cross-user feeds
	Nickname          string  `json:"nickname,omitempty"` // author identity for Reel feeds
	AvatarURL         string  `json:"avatar_url,omitempty"`
}

// UserSummary — returned by GET /api/users
type UserSummary struct {
	UID        string `json:"uid"`
	Nickname   string `json:"nickname"`
	PostCount  int    `json:"post_count"`
	FirstThumb string `json:"first_thumb,omitempty"`
	AvatarURL  string `json:"avatar_url,omitempty"`
}

// UserProfile holds display data from the downloader's optional profile.json.
type UserProfile struct {
	SchemaVersion  int    `json:"schema_version"`
	Platform       string `json:"platform"`
	UID            string `json:"uid"`
	SecUID         string `json:"sec_uid,omitempty"`
	Nickname       string `json:"nickname,omitempty"`
	ShortID        string `json:"short_id,omitempty"`
	Signature      string `json:"signature,omitempty"`
	AvatarURL      string `json:"avatar_url,omitempty"`
	FollowerCount  *int64 `json:"follower_count,omitempty"`
	FollowingCount *int64 `json:"following_count,omitempty"`
	AwemeCount     *int64 `json:"aweme_count,omitempty"`
	TotalFavorited *int64 `json:"total_favorited,omitempty"`
	ProfileURL     string `json:"profile_url,omitempty"`
	FetchedAt      int64  `json:"fetched_at,omitempty"`
}

// UserDetail — returned by GET /api/users/:uid
type UserDetail struct {
	Profile  *UserProfile `json:"profile,omitempty"`
	UID      string       `json:"uid"`
	Nickname string       `json:"nickname"`
	Posts    []Post       `json:"posts"`
	HasMore  bool         `json:"has_more"`
	Total    int          `json:"total"`
}

// FeedResponse — used by /api/random and /api/timeline (cross-user feeds)
type FeedResponse struct {
	Posts   []Post `json:"posts"`
	HasMore bool   `json:"has_more"`
	Total   int    `json:"total"`
}

// DateIndexItem — returned by GET /api/users/:uid/date-index
type DateIndexItem struct {
	Date   string `json:"date"`   // "2024-01-15"
	Label  string `json:"label"`  // "2024-01-15"
	Count  int    `json:"count"`  // 该日期作品数
	Offset int    `json:"offset"` // 该日期第一条作品在总列表中的位置
}

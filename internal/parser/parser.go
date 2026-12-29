package parser

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"TikTokDownloader-HTML/internal/models"
)

// ── Constants (mirrors Python's MEDIA_EXTENSIONS / TYPE_MAP) ──

var mediaExts = map[string]bool{
	".mp4": true, ".jpeg": true, ".jpg": true,
	".png": true, ".webp": true, ".gif": true, ".mov": true,
}

var typeEnMap = map[string]string{
	"视频": "video",
	"图集": "image",
	"实况": "mixed",
}

var partRe = regexp.MustCompile(`^(.+)_(\d+)$`)

// ── ParseFilename ────────────────────────────────────────────

// ParseFilename parses a downloaded media filename.
//
// Expected format: YYYY-MM-DD HH.MM.SS-TYPE-NICKNAME-DESC[_PART].ext
//
// Returns nil if the filename doesn't match the expected pattern.
func ParseFilename(filename string) *models.MediaFile {
	ext := strings.ToLower(filepath.Ext(filename))
	if !mediaExts[ext] {
		return nil
	}

	stem := strings.TrimSuffix(filename, filepath.Ext(filename))
	var coverKind string
	// The producer writes explicitly named sidecars only for video posts.
	if i := strings.Index(stem, "-视频-"); i == len("2006-01-02 15.04.05") {
		if strings.HasSuffix(stem, ".cover") && ext != ".mp4" && ext != ".mov" {
			stem, coverKind = strings.TrimSuffix(stem, ".cover"), "cover"
		} else if ext == ".webp" && strings.HasSuffix(stem, ".motion") {
			stem, coverKind = strings.TrimSuffix(stem, ".motion"), "motion"
		}
	}

	// Extract optional part number suffix: _N
	part := 1
	if m := partRe.FindStringSubmatch(stem); m != nil {
		stem = m[1]
		part, _ = strconv.Atoi(m[2])
	}

	parts := strings.Split(stem, "-")
	if len(parts) < 5 {
		return nil
	}

	year := parts[0]
	month := parts[1]
	dayTime := parts[2] // "DD HH.MM.SS"
	typeCN := parts[3]
	nickname := parts[4]
	desc := ""
	if len(parts) > 5 {
		desc = strings.Join(parts[5:], "-")
	}

	typeEN, ok := typeEnMap[typeCN]
	if !ok {
		return nil
	}

	dt, err := time.Parse("2006-01-02 15.04.05",
		fmt.Sprintf("%s-%s-%s", year, month, dayTime))
	if err != nil {
		return nil
	}

	return &models.MediaFile{
		DateTime:    dt,
		DateTimeStr: dt.Format("2006-01-02 15:04:05"),
		DateTimeISO: dt.Format("2006-01-02T15:04:05"),
		TypeCN:      typeCN,
		TypeEN:      typeEN,
		Nickname:    nickname,
		Desc:        desc,
		Part:        part,
		Ext:         ext,
		Filename:    filename,
		CoverKind:   coverKind,
	}
}

// ── GroupPosts ────────────────────────────────────────────────

// groupKey uniquely identifies a post.
type groupKey struct {
	dt       time.Time
	typeCN   string
	nickname string
	desc     string
}

// GroupPosts groups parsed MediaFiles into Posts.
//
// Files sharing the same (datetime, type_cn, nickname, desc) belong to
// one post.  Results are sorted reverse-chronologically.
func GroupPosts(files []*models.MediaFile) []models.Post {
	groups := make(map[groupKey][]*models.MediaFile)
	for _, f := range files {
		k := groupKey{f.DateTime, f.TypeCN, f.Nickname, f.Desc}
		groups[k] = append(groups[k], f)
	}

	posts := make([]models.Post, 0, len(groups))
	for _, group := range groups {
		// Sort files within a post by part number, then by filename so that
		// equal part numbers have a deterministic order.
		sort.Slice(group, func(i, j int) bool {
			if group[i].Part != group[j].Part {
				return group[i].Part < group[j].Part
			}
			return group[i].Filename < group[j].Filename
		})

		media := make([]models.Media, 0, len(group))
		var mainVideo, content bool
		for _, f := range group {
			mt := "image"
			switch {
			case f.CoverKind != "":
				mt = f.CoverKind
			case f.Ext == ".mp4" || f.Ext == ".mov":
				mt = "video"
				mainVideo, content = true, true
			default:
				content = true
			}
			media = append(media, models.Media{
				Type:     mt,
				Filename: f.Filename,
				Part:     f.Part,
			})
		}
		if !content {
			continue // a cover by itself is not a post
		}
		if !mainVideo {
			media = slices.DeleteFunc(media, func(m models.Media) bool { return m.Type == "cover" || m.Type == "motion" })
		}

		first := group[0]
		// Generate deterministic AwemeID from content key
		h := sha256.Sum256([]byte(first.DateTimeISO + "|" + first.TypeCN + "|" + first.Nickname + "|" + first.Desc))
		awemeID := first.Nickname + "_" + hex.EncodeToString(h[:8])
		posts = append(posts, models.Post{
			AwemeID:           awemeID,
			CreateTime:        first.DateTimeISO,
			CreateTimeDisplay: first.DateTimeStr,
			Desc:              first.Desc,
			MediaType:         typeEnMap[first.TypeCN],
			MediaTypeCN:       first.TypeCN,
			Media:             media,
			MediaCount:        len(media),
		})
	}

	// Sort reverse-chronological. Posts that share a timestamp (for example
	// photo and video groups) are ordered by their deterministic AwemeID and
	// media type so repeated scans produce the same sequence.
	sort.Slice(posts, func(i, j int) bool {
		if posts[i].CreateTime != posts[j].CreateTime {
			return posts[i].CreateTime > posts[j].CreateTime
		}
		if posts[i].AwemeID != posts[j].AwemeID {
			return posts[i].AwemeID < posts[j].AwemeID
		}
		if posts[i].MediaTypeCN != posts[j].MediaTypeCN {
			return posts[i].MediaTypeCN < posts[j].MediaTypeCN
		}
		return posts[i].Desc < posts[j].Desc
	})

	return posts
}

// ── Utility ──────────────────────────────────────────────────

// CollectMediaFiles reads all media files from a user directory,
// parses them, and returns the valid ones. Errors are ignored; callers that
// must roll back an index on read failure should use CollectMediaFilesChecked.
func CollectMediaFiles(dirPath string) []*models.MediaFile {
	files, _ := CollectMediaFilesChecked(dirPath)
	return files
}

// CollectMediaFilesChecked reads one directory and parses regular media filenames.
// Directory entries with a known type require no additional per-file stat;
// os.ReadDir handles filesystems that do not provide a type in the dirent.
func CollectMediaFilesChecked(dirPath string) ([]*models.MediaFile, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, err
	}
	return parseMediaEntries(entries), nil
}

// CollectMediaFilesFrom reads a user directory from the open archive volume.
func CollectMediaFilesFrom(volume fs.FS, dirName string) ([]*models.MediaFile, error) {
	entries, err := fs.ReadDir(volume, dirName)
	if err != nil {
		return nil, err
	}
	return parseMediaEntries(entries), nil
}

func parseMediaEntries(entries []fs.DirEntry) []*models.MediaFile {
	files := make([]*models.MediaFile, 0, len(entries))
	for _, e := range entries {
		if e.Type()&os.ModeType != 0 {
			continue
		}
		if mf := ParseFilename(e.Name()); mf != nil {
			files = append(files, mf)
		}
	}
	return files
}

// FindFirstImage returns the filename of the first image in posts
// (used for index thumbnails).
func FindFirstImage(posts []models.Post) string {
	for _, p := range posts {
		for _, m := range p.Media {
			if m.Type == "image" {
				return m.Filename
			}
		}
	}
	return ""
}

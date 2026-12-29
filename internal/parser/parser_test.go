package parser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"TikTokDownloader-HTML/internal/models"
)

func TestGroupPostsDeterministicSameTimeAndPart(t *testing.T) {
	dt := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	mk := func(typeCN, typeEN, desc, filename string, part int) *models.MediaFile {
		return &models.MediaFile{
			DateTime:    dt,
			DateTimeStr: "2026-03-01 10:00:00",
			DateTimeISO: "2026-03-01T10:00:00",
			TypeCN:      typeCN,
			TypeEN:      typeEN,
			Nickname:    "北辰",
			Desc:        desc,
			Part:        part,
			Ext:         filepath.Ext(filename),
			Filename:    filename,
		}
	}

	var wantOrder string
	for iter := 0; iter < 25; iter++ {
		files := []*models.MediaFile{
			mk("图集", "image", "同秒", "b.jpg", 1),
			mk("图集", "image", "同秒", "a.jpg", 1),
			mk("图集", "image", "同秒", "c.jpg", 2),
			mk("视频", "video", "同秒", "v.mp4", 1),
		}
		posts := GroupPosts(files)
		if len(posts) != 2 {
			t.Fatalf("len(posts) = %d, want 2", len(posts))
		}
		var order []string
		for _, p := range posts {
			order = append(order, p.AwemeID)
			if p.MediaType == "image" {
				var names []string
				for _, m := range p.Media {
					names = append(names, m.Filename)
				}
				if got := strings.Join(names, ","); got != "a.jpg,b.jpg,c.jpg" {
					t.Fatalf("media order = %q, want a.jpg,b.jpg,c.jpg", got)
				}
			}
		}
		got := strings.Join(order, ",")
		if iter == 0 {
			wantOrder = got
		} else if got != wantOrder {
			t.Fatalf("iteration %d post order = %q, want %q", iter, got, wantOrder)
		}
	}
}

func TestMotionSuffixOnlyMarksWebPCover(t *testing.T) {
	const prefix = "2026-03-01 10.00.00-视频-北辰-作品"
	var files []*models.MediaFile
	for _, tc := range []struct{ suffix, kind, desc string }{
		{".mp4", "", "作品"},
		{".motion.WEBP", "motion", "作品"},
		{".motion.mp4", "", "作品.motion"},
		{".motion.mov", "", "作品.motion"},
		{".motion.png", "", "作品.motion"},
	} {
		f := ParseFilename(prefix + tc.suffix)
		if f == nil || f.CoverKind != tc.kind || f.Desc != tc.desc {
			t.Fatalf("ParseFilename(%q) = %+v, want kind %q, desc %q", tc.suffix, f, tc.kind, tc.desc)
		}
		files = append(files, f)
	}
	posts := GroupPosts(files)
	if len(posts) != 2 {
		t.Fatalf("got %d posts, want 2", len(posts))
	}
	for _, p := range posts {
		if p.Desc != "作品.motion" {
			continue
		}
		if len(p.Media) != 3 || p.Media[0].Type != "video" || p.Media[1].Type != "video" || p.Media[2].Type != "image" {
			t.Fatalf("legacy motion suffix content not preserved: %+v", p.Media)
		}
	}
}

func TestCollectMediaFilesCheckedSkipsNonRegular(t *testing.T) {
	dir := t.TempDir()
	valid := "2026-01-01 00.00.00-图集-甲-一.png"
	if err := os.WriteFile(filepath.Join(dir, valid), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A directory and a symlink with media-looking names must not be indexed.
	if err := os.Mkdir(filepath.Join(dir, "2026-01-01 00.00.01-图集-甲-目录.png"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkName := "2026-01-01 00.00.02-图集-甲-链接.png"
	if err := os.Symlink(filepath.Join(dir, valid), filepath.Join(dir, linkName)); err != nil {
		t.Logf("symlink unavailable: %v", err)
	}

	files, err := CollectMediaFilesChecked(dir)
	if err != nil {
		t.Fatalf("CollectMediaFilesChecked: %v", err)
	}
	if len(files) != 1 || files[0].Filename != valid {
		t.Fatalf("files = %+v, want only %q", files, valid)
	}
}

func TestCollectMediaFilesCheckedReportsReadError(t *testing.T) {
	if _, err := CollectMediaFilesChecked(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected error for missing directory")
	}
}

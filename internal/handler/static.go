package handler

import (
	"log"
	"net/http"
	"os"
	"runtime"
	"strings"

	"github.com/gin-gonic/gin"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/scanner"
)

// mediaContentType restricts responses to media MIME types so a registered
// filename with an active extension cannot execute as HTML/JS in the origin.
func mediaContentType(filename string) string {
	dot := strings.LastIndexByte(filename, '.')
	if dot < 0 {
		return "application/octet-stream"
	}
	switch strings.ToLower(filename[dot:]) {
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".jpeg", ".jpg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	default:
		return "application/octet-stream"
	}
}

func isNumericUID(uid string) bool {
	if uid == "" {
		return false
	}
	for i := 0; i < len(uid); i++ {
		if uid[i] < '0' || uid[i] > '9' {
			return false
		}
	}
	return true
}

func isSingleFilename(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return false
	}
	if runtime.GOOS == "windows" && strings.ContainsRune(name, ':') {
		return false
	}
	return true
}

// mediaCacheWriter applies the media cache policy to the final HTTP status.
// Successful responses (200/206/304) become long-lived immutable; errors,
// including invalid Range (416), stay private/no-store.
type mediaCacheWriter struct {
	gin.ResponseWriter
}

func (w *mediaCacheWriter) setCacheForStatus(code int) {
	if code >= http.StatusBadRequest {
		w.Header().Set("Cache-Control", CacheControlNoStore)
	} else {
		w.Header().Set("Cache-Control", CacheControlMedia)
	}
}

func (w *mediaCacheWriter) WriteHeader(code int) {
	w.setCacheForStatus(code)
	// Gin's WriteHeader only records the status; the underlying header is
	// flushed by Write/WriteHeaderNow. Keep that ordering intact.
	w.ResponseWriter.WriteHeader(code)
}

func (w *mediaCacheWriter) Write(p []byte) (int, error) {
	if !w.ResponseWriter.Written() {
		w.setCacheForStatus(w.ResponseWriter.Status())
	}
	return w.ResponseWriter.Write(p)
}

// ServeMedia streams a media file that is registered in the database for the
// requested numeric UID. It never falls back to directory globbing or the
// legacy dir_path column: the database's dir_name is validated and opened
// beneath VolumeDir with os.Root, keeping path resolution inside the root.
func ServeMedia(c *gin.Context) {
	c.Header("X-Content-Type-Options", "nosniff")
	// Default all outcomes (including 404/500/416) to private, no-store so an
	// intermediary cache cannot retain error responses. Successful ServeContent
	// responses override this through mediaCacheWriter.
	c.Header("Cache-Control", CacheControlNoStore)
	uid := c.Param("uid")
	filename := c.Param("file")

	// Reject malformed identifiers with a uniform 404 so callers cannot probe
	// whether a user directory or file exists.
	if !isNumericUID(uid) || !isSingleFilename(filename) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	dirName, ok, err := db.GetMediaDirName(c.Request.Context(), uid, filename)
	if err != nil {
		log.Printf("[media] 查询媒体登记失败 uid=%s file=%q: %v", uid, filename, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": errInternalServer})
		return
	}
	if !ok || !scanner.UserDirMatchesUID(uid, dirName) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	root, err := os.OpenRoot(VolumeDir)
	if err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	defer root.Close()

	dirInfo, err := root.Lstat(dirName)
	if err != nil || dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	userRoot, err := root.OpenRoot(dirName)
	if err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	defer userRoot.Close()

	openedDirInfo, err := userRoot.Stat(".")
	if err != nil || !openedDirInfo.IsDir() || !os.SameFile(dirInfo, openedDirInfo) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	// Check metadata before opening so symlinks, FIFOs, sockets and devices are
	// rejected rather than opened (opening a FIFO could block a handler).
	info, err := userRoot.Lstat(filename)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	f, err := userRoot.Open(filename)
	if err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || !os.SameFile(info, fi) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	c.Header("Content-Type", mediaContentType(filename))
	// ServeContent supports Range and HEAD and handles conditional requests.
	// The wrapper sets public immutable for successful statuses and no-store
	// for errors such as invalid Range.
	http.ServeContent(&mediaCacheWriter{ResponseWriter: c.Writer}, c.Request, filename, fi.ModTime(), f)
}

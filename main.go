package main

import (
	"embed"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/handler"
	"TikTokDownloader-HTML/internal/sync"
)

//go:embed web
var webFS embed.FS

// resolveHost applies CLI > HOST env > loopback default precedence.
func resolveHost(cliHost string) string {
	host := cliHost
	if host == "" {
		host = os.Getenv("HOST")
	}
	if host == "" {
		host = "127.0.0.1"
	}
	// Accept bracketed IPv6 literals from users; net.JoinHostPort adds its own
	// brackets around IPv6 addresses.
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	return host
}

// resolvePort applies CLI > PORT env > 8080 precedence.
func resolvePort(cliPort string) string {
	port := cliPort
	if port == "" {
		port = os.Getenv("PORT")
	}
	if port == "" {
		port = "8080"
	}
	return port
}

// buildRouter registers all routes. Security headers and the default no-store
// cache policy are applied by newHTTPHandler so they also cover Gin's 404/405
// and CrossOriginProtection's 403 responses.
func buildRouter(volumeDir string) *gin.Engine {
	r := gin.Default()
	r.HandleMethodNotAllowed = true
	assets := buildAssetManifest()
	// Do not trust X-Forwarded-* headers from arbitrary clients. If the app is
	// placed behind a reverse proxy, only expose it on a trusted network or
	// behind an authenticating proxy.
	if err := r.SetTrustedProxies(nil); err != nil {
		log.Fatalf("禁用 Gin 信任代理失败: %v", err)
	}

	// API (reads from SQLite). All API handlers set private, no-store on every
	// success/error path; the outer middleware defaults unknown routes too.
	r.GET("/api/users", handler.ListUsers)
	r.GET("/api/users/:uid/date-index", handler.GetDateIndex)
	r.GET("/api/users/:uid", handler.GetUserPosts)
	r.GET("/api/random", handler.GetRandomPosts)
	r.GET("/api/timeline", handler.GetTimelinePosts)

	// Manual re-sync endpoint. Cache-Control is private/no-store everywhere so
	// a shared CDN cannot serve stale or user-specific data by default.
	r.POST("/api/sync", func(c *gin.Context) {
		log.Println("[api] 收到手动同步请求...")
		scan := sync.FullScanContext
		if c.Query("full") == "1" {
			scan = sync.RebuildContext
		}
		if err := scan(c.Request.Context(), volumeDir); err != nil {
			c.Header("Cache-Control", handler.CacheControlNoStore)
			if errors.Is(err, sync.ErrBusy) {
				log.Printf("[api] 手动同步被拒绝: %v", err)
				c.JSON(http.StatusConflict, gin.H{"error": "sync already in progress"})
				return
			}
			log.Printf("[api] 手动同步失败: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "sync failed"})
			return
		}
		c.Header("Cache-Control", handler.CacheControlNoStore)
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// Media files (served directly from Volume, only when registered in DB)
	r.GET("/media/:uid/:file", handler.ServeMedia)
	r.HEAD("/media/:uid/:file", handler.ServeMedia)

	// SPA pages - from embedded FS. HTML is short-lived because it contains
	// the current content-hashed asset URLs.
	r.GET("/", func(c *gin.Context) {
		data, err := renderEmbeddedPage("home.html", assets)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", handler.CacheControlHTML)
		c.Data(http.StatusOK, "text/html; charset=utf-8", data)
	})
	r.GET("/following", func(c *gin.Context) {
		data, err := renderEmbeddedPage("index.html", assets)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", handler.CacheControlHTML)
		c.Data(http.StatusOK, "text/html; charset=utf-8", data)
	})
	r.GET("/user/:uid", func(c *gin.Context) {
		data, err := renderEmbeddedPage("user.html", assets)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", handler.CacheControlHTML)
		c.Data(http.StatusOK, "text/html; charset=utf-8", data)
	})
	r.GET("/random", func(c *gin.Context) {
		data, err := renderEmbeddedPage("random.html", assets)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", handler.CacheControlHTML)
		c.Data(http.StatusOK, "text/html; charset=utf-8", data)
	})
	r.GET("/timeline", func(c *gin.Context) {
		data, err := renderEmbeddedPage("timeline.html", assets)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", handler.CacheControlHTML)
		c.Data(http.StatusOK, "text/html; charset=utf-8", data)
	})

	// Static assets - from embedded FS. Hashed URLs are immutable; legacy
	// unversioned URLs remain available with the conservative cache policy for
	// old clients and bookmarked pages.
	r.GET("/favicon.png", func(c *gin.Context) {
		data, err := fs.ReadFile(webFS, "web/favicon.png")
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", handler.CacheControlStatic)
		c.Data(http.StatusOK, "image/png", data)
	})
	serveAsset := func(c *gin.Context, dir string) {
		subPath := strings.TrimPrefix(c.Param("filepath"), "/")
		sourceKey := dir + "/" + subPath
		asset, hashed := assets.byHashed[sourceKey]
		if !hashed {
			var ok bool
			asset, ok = assets.bySource[sourceKey]
			if !ok {
				c.Status(http.StatusNotFound)
				return
			}
		}
		if hashed {
			c.Header("Cache-Control", handler.CacheControlHashedStatic)
		} else {
			c.Header("Cache-Control", handler.CacheControlStatic)
		}
		c.Data(http.StatusOK, asset.contentType, asset.data)
	}
	r.GET("/css/*filepath", func(c *gin.Context) { serveAsset(c, "css") })
	r.GET("/js/*filepath", func(c *gin.Context) { serveAsset(c, "js") })

	return r
}

// newHTTPHandler wires SecurityHeaders outside CrossOriginProtection so that
// cross-site POST rejections (including POST /api/sync) also carry the security
// and no-store headers.
func newHTTPHandler(volumeDir string) http.Handler {
	crossOrigin := http.NewCrossOriginProtection()
	return handler.SecurityHeaders(crossOrigin.Handler(buildRouter(volumeDir)))
}

func main() {
	cliVolumeDir := flag.String("volume-dir", "", "Volume directory path (overrides VOLUME_DIR env)")
	cliPort := flag.String("port", "", "HTTP server port (overrides PORT env)")
	cliHost := flag.String("host", "", "HTTP bind host (overrides HOST env; default 127.0.0.1)")
	cliScanIntv := flag.Duration("scan-interval", 30*time.Minute, "Periodic full-scan interval (0 to disable)")
	flag.Parse()

	// ── Configuration ──────────────────────────────────────────
	volumeDir := *cliVolumeDir
	if volumeDir == "" {
		volumeDir = os.Getenv("VOLUME_DIR")
	}
	if volumeDir == "" {
		log.Fatal("错误: 未指定 VOLUME_DIR，请通过 --volume-dir 或 VOLUME_DIR 环境变量设置")
	}

	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "data.db"
	}

	handler.VolumeDir = volumeDir

	// ── Database ───────────────────────────────────────────────
	if err := db.Init(dbPath); err != nil {
		log.Fatalf("数据库初始化失败: %v", err)
	}
	defer db.Close()

	// Run initial sync in background (logs whether DB is empty, then always scans)
	go sync.RunInitialSync(volumeDir)

	// Periodic automatic scan
	if *cliScanIntv > 0 {
		intv := *cliScanIntv
		log.Printf("[sync] 定时扫描已启用，间隔 %v", intv)
		go func() {
			ticker := time.NewTicker(intv)
			defer ticker.Stop()
			for range ticker.C {
				log.Printf("[sync] 开始定时扫描...")
				if err := sync.FullScan(volumeDir); err != nil {
					log.Printf("[sync] 定时扫描失败: %v", err)
				}
			}
		}()
	} else {
		log.Println("[sync] 定时扫描已禁用")
	}

	// ── Start ──────────────────────────────────────────────────
	host := resolveHost(*cliHost)
	port := resolvePort(*cliPort)
	addr := net.JoinHostPort(host, port)

	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		log.Printf("[warn] 正在监听非回环地址 %s；仅应部署于可信网络或认证反向代理之后", host)
	}
	log.Printf("TikTokDownloader server starting on %s", addr)
	log.Printf("  Volume dir: %s", volumeDir)
	log.Printf("  Web files:  embedded")
	log.Printf("  DB path:    %s", dbPath)

	// SecurityHeaders wraps CrossOriginProtection (which rejects cross-site
	// browser POSTs/Csrf) so even its 403 carries security and no-store headers.
	// No WriteTimeout is set so legitimate large media downloads are not cut
	// off; request header/body reads and idle keep-alives remain bounded.
	srv := &http.Server{
		Addr:              addr,
		Handler:           newHTTPHandler(volumeDir),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

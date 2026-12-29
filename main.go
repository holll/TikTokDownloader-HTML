package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	gosync "sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"TikTokDownloader-HTML/internal/admin"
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
func buildRouter(volumeDir string, console *admin.Console) *gin.Engine {
	r := gin.Default()
	r.HandleMethodNotAllowed = true
	assets := buildAssetManifest()
	// Do not trust X-Forwarded-* headers from arbitrary clients. If the app is
	// placed behind a reverse proxy, only expose it on a trusted network or
	// behind an authenticating proxy.
	if err := r.SetTrustedProxies(nil); err != nil {
		log.Fatalf("禁用 Gin 信任代理失败: %v", err)
	}

	// Build diagnostics are independent of the archive and SQLite.
	build := currentBuildMetadata()
	r.GET("/api/version", func(c *gin.Context) {
		c.Header("Cache-Control", handler.CacheControlNoStore)
		c.JSON(http.StatusOK, build)
	})

	// API (reads from SQLite). All API handlers set private, no-store on every
	// success/error path; the outer middleware defaults unknown routes too.
	r.GET("/api/users", handler.ListUsers)
	r.GET("/api/users/:uid/date-index", handler.GetDateIndex)
	r.GET("/api/users/:uid", handler.GetUserPosts)
	r.GET("/api/random", handler.GetRandomPosts)
	r.GET("/api/timeline", handler.GetTimelinePosts)

	// The old CLI path remains usable with admin credentials; the public
	// frontend has no link or unauthenticated route that can start a scan.
	if console != nil {
		r.GET(console.Path, gin.WrapH(console))
		r.POST(console.Path, gin.WrapH(console))
		r.GET(console.Path+"style.css", gin.WrapH(console))
	}
	r.POST("/api/sync", func(c *gin.Context) {
		if !console.Authorize(c.Writer, c.Request) {
			return
		}
		// A custom header cannot be set by a cross-site HTML form, even in
		// old browsers that omit fetch metadata. The console uses a CSRF token.
		if c.GetHeader("X-Archive-CLI") != "1" {
			c.JSON(http.StatusForbidden, gin.H{"error": "missing X-Archive-CLI header"})
			return
		}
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
			if errors.Is(err, sync.ErrVolumeUnavailable) {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "media volume unavailable; existing index preserved"})
				return
			}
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
	// Read the deployment switch once. The URL parameter by itself cannot
	// enable the diagnostics, and ordinary pages never load the script.
	reelDebugEnabled := strings.TrimSpace(os.Getenv("REEL_DEBUG")) == "1"
	servePage := func(name string, hasReel bool) gin.HandlerFunc {
		return func(c *gin.Context) {
			debug := hasReel && reelDebugEnabled && c.Query("reel_debug") == "1"
			data, err := renderEmbeddedPage(name, assets)
			if err != nil {
				c.Status(http.StatusNotFound)
				return
			}
			cache := handler.CacheControlHTML
			if debug {
				data = addReelDebugScript(data, assets)
				cache = handler.CacheControlNoStore
			}
			c.Header("Cache-Control", cache)
			c.Data(http.StatusOK, "text/html; charset=utf-8", data)
		}
	}
	r.GET("/", servePage("home.html", true))
	r.GET("/following", servePage("index.html", false))
	r.GET("/user/:uid", servePage("user.html", true))
	r.GET("/random", servePage("random.html", true))
	r.GET("/timeline", servePage("timeline.html", true))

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
func newHTTPHandler(volumeDir string, console *admin.Console) http.Handler {
	crossOrigin := http.NewCrossOriginProtection()
	return handler.SecurityHeaders(crossOrigin.Handler(buildRouter(volumeDir, console)))
}

func resolveScanInterval(cliValue string) (time.Duration, error) {
	raw := strings.TrimSpace(cliValue)
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("SCAN_INTERVAL"))
	}
	if raw == "" {
		return 30 * time.Minute, nil
	}
	if raw == "0" {
		return 0, nil
	}
	interval, err := time.ParseDuration(raw)
	if err != nil || interval < 0 {
		if err == nil {
			err = errors.New("must not be negative")
		}
		return 0, fmt.Errorf("invalid scan interval %q: %w", raw, err)
	}
	return interval, nil
}

func main() {
	cliVolumeDir := flag.String("volume-dir", "", "Volume directory path (overrides VOLUME_DIR env)")
	cliPort := flag.String("port", "", "HTTP server port (overrides PORT env)")
	cliHost := flag.String("host", "", "HTTP bind host (overrides HOST env; default 127.0.0.1)")
	cliScanIntv := flag.String("scan-interval", "", "Periodic full-scan interval (duration, 0 to disable; overrides SCAN_INTERVAL)")
	flag.Parse()

	scanInterval, err := resolveScanInterval(*cliScanIntv)
	if err != nil {
		log.Fatal(err)
	}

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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	console, err := admin.New(ctx, db.DB, volumeDir, webFS, admin.Config{
		Path: os.Getenv("ADMIN_PATH"), Password: os.Getenv("ADMIN_PASSWORD"), Token: os.Getenv("ADMIN_TOKEN"),
		CDNOrigin: os.Getenv("ADMIN_CDN_ORIGIN"), InitialScanInterval: scanInterval,
	})
	if err != nil {
		log.Fatalf("管理后台初始化失败: %v", err)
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
		Handler:           newHTTPHandler(volumeDir, console),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	background := func() { runArchiveJobs(ctx, volumeDir, scanInterval, console) }
	if err := serveArchive(ctx, stop, srv, listener, background, 10*time.Second); err != nil {
		// An unfinished handler or filesystem operation must not race db.Close.
		// On the shutdown deadline, let the OS close the remaining resources.
		log.Fatalf("[server] 服务退出: %v", err)
	}
}

func runArchiveJobs(ctx context.Context, volumeDir string, scanInterval time.Duration, console *admin.Console) {
	if console != nil {
		log.Println("[admin] 专用管理路由已启用，请通过 HTTPS 或本机回环访问")
		console.Run()
		return
	}
	var workers gosync.WaitGroup
	workers.Go(func() { sync.RunInitialSync(ctx, volumeDir) })
	defer workers.Wait()
	if scanInterval == 0 {
		log.Println("[sync] 定时扫描已禁用")
		return
	}
	log.Printf("[sync] 定时扫描已启用，间隔 %v", scanInterval)
	ticker := time.NewTicker(scanInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := sync.FullScanContext(ctx, volumeDir); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("[sync] 定时扫描失败: %v", err)
			}
		}
	}
}

// serveArchive stops accepting requests, drains HTTP and waits for background
// jobs within one deadline. Callers can close SQLite only after a clean stop.
func serveArchive(ctx context.Context, stop context.CancelFunc, srv *http.Server, listener net.Listener, background func(), grace time.Duration) error {
	serverErr := make(chan error, 1)
	go func() { serverErr <- srv.Serve(listener) }()
	backgroundDone := make(chan struct{})
	go func() {
		defer close(backgroundDone)
		background()
	}()

	var serveErr error
	serving := true
	select {
	case serveErr = <-serverErr:
		serving = false
	case <-ctx.Done():
	}
	stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("等待 HTTP 请求结束: %w", err)
	}
	select {
	case <-backgroundDone:
	case <-shutdownCtx.Done():
		return fmt.Errorf("等待后台任务结束: %w", shutdownCtx.Err())
	}
	if serving {
		serveErr = <-serverErr
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		return nil
	}
	return serveErr
}

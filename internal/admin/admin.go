package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"TikTokDownloader-HTML/internal/db"
	archsync "TikTokDownloader-HTML/internal/sync"
)

const (
	maxMinutes = 7 * 24 * 60
	maxBatch   = 2000
)

var privatePath = regexp.MustCompile(`^/_[a-zA-Z0-9_-]{3,80}$`)

// Config is supplied by the operator, not editable from an HTTP request. In
// particular the outbound CDN host never comes from an admin form.
type Config struct {
	Path, Token, Password, CDNOrigin string
	InitialScanInterval              time.Duration
}

type Console struct {
	Path        string
	volume      string
	origin      string
	d           *sql.DB
	client      *http.Client
	tmpl        *template.Template
	style       []byte
	passwordSum [sha256.Size]byte
	csrf        string
	sessions    map[string]time.Time
	sessionTTL  time.Duration
	ctx         context.Context
	changed     chan struct{}

	mu       sync.Mutex
	jobs     sync.WaitGroup // registrations are guarded by mu
	stopping bool
	settings db.AdminSettings
	scanJob  job
	warmJob  job
}

type job struct {
	Running bool
	Name    string
	Status  string
	Detail  string
	At      string
}

func New(ctx context.Context, d *sql.DB, volume string, files fs.FS, cfg Config) (*Console, error) {
	if cfg.Path == "" && cfg.Token == "" && cfg.Password == "" && cfg.CDNOrigin == "" {
		return nil, nil
	}
	if !privatePath.MatchString(cfg.Path) {
		return nil, errors.New("ADMIN_PATH 须为单段路径，例如 /_archive-ops")
	}
	password := cfg.Password
	if password == "" {
		// Keep ADMIN_TOKEN as a one-release compatibility alias while moving
		// operators to the explicit password-only configuration.
		password = cfg.Token
	}
	if len(password) < 8 || len(password) > 256 || strings.ContainsAny(password, string([]byte{13, 10, 0})) {
		return nil, errors.New("ADMIN_PASSWORD 须为 8–256 字节且不能包含换行或空字节")
	}
	origin, err := cdnOrigin(cfg.CDNOrigin)
	if err != nil {
		return nil, err
	}
	minutes := cfg.InitialScanInterval / time.Minute
	if cfg.InitialScanInterval > 0 && cfg.InitialScanInterval%time.Minute != 0 {
		minutes++
	}
	defaults := db.AdminSettings{ScanMinutes: int(max(0, min(maxMinutes, minutes))), WarmBatch: 250}
	settings, err := db.LoadAdminSettings(ctx, d, defaults)
	if err != nil {
		return nil, fmt.Errorf("读取管理配置: %w", err)
	}
	if !validSettings(settings) {
		return nil, errors.New("数据库中的管理配置超出有效范围")
	}
	tmpl, err := template.ParseFS(files, "web/admin/console.html")
	if err != nil {
		return nil, err
	}
	style, err := fs.ReadFile(files, "web/admin/console.css")
	if err != nil {
		return nil, err
	}
	return &Console{
		Path: cfg.Path + "/", volume: volume, origin: origin, d: d, client: newWarmClient(), tmpl: tmpl, style: style,
		passwordSum: sha256.Sum256([]byte(password)), csrf: rand.Text(),
		sessions: make(map[string]time.Time), sessionTTL: 12 * time.Hour, ctx: ctx,
		changed: make(chan struct{}, 1), settings: settings,
	}, nil
}

func validSettings(s db.AdminSettings) bool {
	return s.ScanMinutes >= 0 && s.ScanMinutes <= maxMinutes && s.WarmMinutes >= 0 && s.WarmMinutes <= maxMinutes &&
		s.WarmBatch >= 1 && s.WarmBatch <= maxBatch
}

// Authorize accepts the browser session cookie or the explicit bearer token used
// by the CLI. It never emits WWW-Authenticate, so browsers show our HTML form
// instead of their native Basic-auth prompt.
func (a *Console) Authorize(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	if a == nil {
		http.NotFound(w, r)
		return false
	}
	if a.authenticated(r) {
		return true
	}
	http.Error(w, "需要管理员登录", http.StatusUnauthorized)
	return false
}

func (a *Console) authenticated(r *http.Request) bool {
	if cookie, err := r.Cookie("archive_admin_session"); err == nil && a.validSession(cookie.Value) {
		return true
	}
	if r.Header.Get("X-Archive-CLI") == "1" {
		const prefix = "Bearer "
		raw := strings.TrimPrefix(r.Header.Get("Authorization"), prefix)
		got := sha256.Sum256([]byte(raw))
		return raw != r.Header.Get("Authorization") && subtle.ConstantTimeCompare(got[:], a.passwordSum[:]) == 1
	}
	return false
}

func (a *Console) validSession(id string) bool {
	if id == "" {
		return false
	}
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, expiry := range a.sessions {
		if !now.Before(expiry) {
			delete(a.sessions, key)
		}
	}
	expiry, ok := a.sessions[id]
	return ok && now.Before(expiry)
}

func (a *Console) issueSession(w http.ResponseWriter) {
	id := rand.Text()
	a.mu.Lock()
	a.sessions[id] = time.Now().Add(a.sessionTTL)
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: "archive_admin_session", Value: id, Path: a.Path, MaxAge: int(a.sessionTTL / time.Second),
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func (a *Console) clearSession(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie("archive_admin_session"); err == nil {
		a.mu.Lock()
		delete(a.sessions, cookie.Value)
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name: "archive_admin_session", Value: "", Path: a.Path, MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func (a *Console) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		a.renderLogin(w, http.StatusBadRequest, "请求格式无效。")
		return
	}
	password := r.PostForm.Get("password")
	passwordSum := sha256.Sum256([]byte(password))
	if len(password) < 8 || subtle.ConstantTimeCompare(passwordSum[:], a.passwordSum[:]) != 1 {
		a.renderLogin(w, http.StatusUnauthorized, "用户名或密码错误。")
		return
	}
	a.issueSession(w)
	http.Redirect(w, r, a.Path, http.StatusSeeOther)
}

func (a *Console) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == a.Path+"style.css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(a.style)
	case r.Method == http.MethodGet && r.URL.Path == a.Path:
		if !a.authenticated(r) {
			a.renderLogin(w, http.StatusOK, "")
			return
		}
		a.render(r.Context(), w, http.StatusOK, notices[r.URL.Query().Get("notice")])
	case r.Method == http.MethodPost && r.URL.Path == a.Path && !a.authenticated(r):
		a.login(w, r)
	case r.Method == http.MethodPost && r.URL.Path == a.Path:
		a.submit(w, r)
	default:
		http.NotFound(w, r)
	}
}

var notices = map[string]string{
	"saved": "运行配置已保存，下次定时任务将使用新配置。",
	"scan":  "扫描已在后台启动。可刷新查看进度，不必一直打开此页。",
	"warm":  "本批预热已在后台启动。可刷新查看进度，不必一直打开此页。",
}

func (a *Console) renderLogin(w http.ResponseWriter, status int, notice string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := a.tmpl.ExecuteTemplate(w, "login.html", struct{ Path, Notice string }{a.Path, notice}); err != nil {
		log.Printf("[admin] 渲染登录页失败: %v", err)
	}
}

func (a *Console) render(ctx context.Context, w http.ResponseWriter, status int, notice string) {
	statsCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	archive, archiveErr := db.LoadArchiveCounts(statsCtx, a.d)
	if archiveErr != nil {
		log.Printf("[admin] 读取归档数量失败: %v", archiveErr)
	}
	var warmStats *db.WarmStats
	if a.origin != "" {
		if stats, err := db.LoadWarmStats(statsCtx, a.d, a.origin, time.Now(), warmCycle); err == nil {
			warmStats = &stats
		} else {
			log.Printf("[admin] 读取 CDN 预热统计失败: %v", err)
		}
	}
	a.mu.Lock()
	view := struct {
		Path, CSRF, Origin, Notice string
		Error, ArchiveOK           bool
		Archive                    db.ArchiveCounts
		Settings                   db.AdminSettings
		Scan, Warm                 job
		WarmStats                  *db.WarmStats
		MaxMinutes, MaxBatch       int
	}{a.Path, a.csrf, a.origin, notice, status >= 400, archiveErr == nil, archive, a.settings, a.scanJob, a.warmJob, warmStats, maxMinutes, maxBatch}
	a.mu.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := a.tmpl.ExecuteTemplate(w, "console.html", view); err != nil {
		log.Printf("[admin] 渲染管理页失败: %v", err)
	}
}

func (a *Console) submit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		a.render(r.Context(), w, http.StatusBadRequest, "请求格式无效。")
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(a.csrf)) != 1 {
		a.render(r.Context(), w, http.StatusForbidden, "安全校验失败，请刷新页面后重试。")
		return
	}
	redirect := func(notice string) { http.Redirect(w, r, a.Path+"?notice="+notice, http.StatusSeeOther) }
	switch r.PostForm.Get("action") {
	case "logout":
		a.clearSession(w, r)
		http.Redirect(w, r, a.Path, http.StatusSeeOther)
	case "settings":
		scan, e1 := strconv.Atoi(r.PostForm.Get("scan_minutes"))
		warm, e2 := strconv.Atoi(r.PostForm.Get("warm_minutes"))
		batch, e3 := strconv.Atoi(r.PostForm.Get("warm_batch"))
		s := db.AdminSettings{ScanMinutes: scan, WarmMinutes: warm, WarmBatch: batch}
		if e1 != nil || e2 != nil || e3 != nil || !validSettings(s) {
			a.render(r.Context(), w, http.StatusBadRequest, fmt.Sprintf("时间间隔须为 0–%d 分钟；批量须为 1–%d。", maxMinutes, maxBatch))
			return
		}
		if err := a.save(r.Context(), s); err != nil {
			log.Printf("[admin] 保存配置失败: %v", err)
			a.render(r.Context(), w, http.StatusServiceUnavailable, "无法保存配置，请在扫描结束后重试。")
			return
		}
		redirect("saved")
	case "scan", "rebuild":
		full := r.PostForm.Get("action") == "rebuild"
		name := "增量扫描"
		if full {
			name = "全量重建"
		}
		if !a.startScan(name, full) {
			a.render(r.Context(), w, http.StatusConflict, "已有管理后台扫描任务正在执行。")
			return
		}
		redirect("scan")
	case "warm":
		if a.origin == "" {
			a.render(r.Context(), w, http.StatusConflict, "请先在服务端设置 ADMIN_CDN_ORIGIN 并重启。")
			return
		}
		if !a.startWarm() {
			a.render(r.Context(), w, http.StatusConflict, "已有一批预热正在执行。")
			return
		}
		redirect("warm")
	default:
		a.render(r.Context(), w, http.StatusBadRequest, "未知操作。")
	}
}

func (a *Console) save(ctx context.Context, s db.AdminSettings) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := db.SaveAdminSettings(ctx, a.d, s); err != nil {
		return err
	}
	a.settings = s
	select {
	case a.changed <- struct{}{}:
	default:
	}
	return nil
}

func (a *Console) startScan(name string, full bool) bool {
	scan := archsync.FullScanContext
	if full {
		scan = archsync.RebuildContext
	}
	return a.start(&a.scanJob, name, func() (string, string) {
		if err := scan(a.ctx, a.volume); err != nil {
			if errors.Is(err, archsync.ErrBusy) {
				return "未执行", "另一次扫描正在运行，请稍后重试。"
			}
			log.Printf("[admin] %s失败: %v", name, err)
			if errors.Is(err, archsync.ErrVolumeUnavailable) {
				return "已阻止", "媒体卷不可用或标记不匹配，原索引已保留。请检查挂载和 VOLUME_MARKER 后重试。"
			}
			return "失败", "扫描未完成，请查看服务日志。"
		}
		return "已完成", "媒体索引已更新。"
	})
}

func (a *Console) startWarm() bool {
	if a.origin == "" {
		return false
	}
	a.mu.Lock()
	limit := a.settings.WarmBatch
	a.mu.Unlock()
	return a.start(&a.warmJob, "CDN 分批预热", func() (string, string) {
		ctx, cancel := context.WithTimeout(a.ctx, 45*time.Minute)
		defer cancel()
		result, err := runWarmBatch(ctx, a.d, a.client, a.origin, limit, time.Now)
		detail := fmt.Sprintf("选中 %d，成功 %d，失败 %d，未处理 %d；已下载 %.2f MiB。", result.Selected, result.OK, result.Failed, result.Selected-result.OK-result.Failed, float64(result.Bytes)/(1<<20))
		if err != nil {
			log.Printf("[admin] CDN 预热中断: %v (%s)", err, detail)
			return "已中断", detail + "请查看服务日志。"
		}
		if result.FirstError != "" {
			return "有失败", detail + "首个错误：" + result.FirstError + "。"
		}
		if result.Selected == 0 {
			return "无待处理", "没有到期可预热的媒体 URL。"
		}
		return "已完成", detail
	})
}

func (a *Console) start(j *job, name string, run func() (string, string)) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopping || j.Running || a.ctx.Err() != nil {
		return false
	}
	*j = job{Running: true, Name: name, Status: "运行中", At: time.Now().Format("2006-01-02 15:04:05 MST")}
	a.jobs.Go(func() {
		status, detail := run()
		a.mu.Lock()
		*j = job{Name: name, Status: status, Detail: detail, At: time.Now().Format("2006-01-02 15:04:05 MST")}
		a.mu.Unlock()
		log.Printf("[admin] %s %s: %s", name, status, detail)
	})
	return true
}

// Run starts the initial scan, schedules recurring jobs, and joins in-flight
// jobs on shutdown. Startup, manual and scheduled scans share the same gate.
func (a *Console) Run() {
	defer func() {
		a.mu.Lock()
		a.stopping = true
		a.mu.Unlock()
		a.jobs.Wait()
	}()
	scan, warm := schedulerTimer{}, schedulerTimer{}
	defer scan.stop()
	defer warm.stop()
	update := func() {
		a.mu.Lock()
		s := a.settings
		a.mu.Unlock()
		scan.update(s.ScanMinutes)
		if a.origin != "" {
			warm.update(s.WarmMinutes)
		}
	}
	a.startScan("启动扫描", false)
	update()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.changed:
			update()
		case <-scan.tick:
			a.startScan("定时扫描", false)
			scan.reset()
		case <-warm.tick:
			a.startWarm()
			warm.reset()
		}
	}
}

type schedulerTimer struct {
	minutes int
	timer   *time.Timer
	tick    <-chan time.Time
}

func (s *schedulerTimer) stop() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
		s.tick = nil
	}
}

func (s *schedulerTimer) update(minutes int) {
	if minutes == s.minutes {
		return
	}
	s.stop()
	s.minutes = minutes
	if minutes > 0 {
		s.timer = time.NewTimer(time.Duration(minutes) * time.Minute)
		s.tick = s.timer.C
	}
}

func (s *schedulerTimer) reset() { s.timer.Reset(time.Duration(s.minutes) * time.Minute) }

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"TikTokDownloader-HTML/internal/admin"
	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/handler"
)

func TestAdminConsoleProtectionAndScan(t *testing.T) {
	const password = "test-only-password"
	const path = "/_local-archive"
	t.Setenv("VOLUME_MARKER", "")
	public := newTestHTTPHandler(t)
	request := func(h http.Handler, method, target string, cookie *http.Cookie, data url.Values, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, target, strings.NewReader(data.Encode()))
		if data != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, route := range []string{path + "/", path + "/style.css", "/api/sync"} {
		method := http.MethodGet
		if route == "/api/sync" {
			method = http.MethodPost
		}
		if w := request(public, method, route, nil, nil, nil); w.Code != http.StatusNotFound {
			t.Fatalf("disabled %s status=%d", route, w.Code)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, err := admin.New(ctx, db.DB, handler.VolumeDir, webFS, admin.Config{
		Path: path, Password: password, InitialScanInterval: 30 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := newHTTPHandler(handler.VolumeDir, c)
	for _, route := range []string{"/", "/random", "/following", "/timeline", "/user/42"} {
		w := request(h, http.MethodGet, route, nil, nil, nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), path) || strings.Contains(w.Body.String(), "/api/sync") {
			t.Fatalf("public %s exposes an admin entry or failed: %d", route, w.Code)
		}
	}
	login := request(h, http.MethodGet, c.Path, nil, nil, nil)
	if login.Code != http.StatusOK || !strings.Contains(login.Body.String(), "管理员登录") || strings.Contains(login.Header().Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("login page response=%d, headers=%v", login.Code, login.Header())
	}
	wrong := request(h, http.MethodPost, c.Path, nil, url.Values{"action": {"login"}, "password": {"wrongpass"}}, nil)
	if wrong.Code != http.StatusUnauthorized || strings.Contains(wrong.Header().Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("wrong login status=%d", wrong.Code)
	}
	logged := request(h, http.MethodPost, c.Path, nil, url.Values{"action": {"login"}, "password": {password}}, nil)
	if logged.Code != http.StatusSeeOther {
		t.Fatalf("login status=%d body=%s", logged.Code, logged.Body.String())
	}
	setCookie := logged.Result().Cookies()
	if len(setCookie) != 1 || setCookie[0].Name != "archive_admin_session" || setCookie[0].Path != c.Path || setCookie[0].SameSite != http.SameSiteStrictMode || !setCookie[0].HttpOnly {
		t.Fatalf("login cookies=%v", setCookie)
	}
	cookie := setCookie[0]
	p := request(h, http.MethodGet, c.Path, cookie, nil, nil)
	if p.Code != 200 || !strings.Contains(p.Body.String(), "归档管理") || strings.Contains(p.Body.String(), password) ||
		!strings.Contains(p.Header().Get("Content-Security-Policy"), "form-action 'self'") || p.Header().Get("X-Robots-Tag") == "" {
		t.Fatalf("console response=%d, %v", p.Code, p.Header())
	}
	csrf := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(p.Body.String())
	if len(csrf) != 2 {
		t.Fatal("console did not render a CSRF token")
	}
	style := request(h, http.MethodGet, c.Path+"style.css", nil, nil, nil)
	if style.Code != 200 || !strings.HasPrefix(style.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("console style response=%d", style.Code)
	}
	settings := url.Values{"action": {"settings"}, "scan_minutes": {"0"}, "warm_minutes": {"5"}, "warm_batch": {"81"}}
	if w := request(h, http.MethodPost, c.Path, cookie, settings, nil); w.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status=%d", w.Code)
	}
	settings.Set("csrf", csrf[1])
	if w := request(h, http.MethodPost, c.Path, cookie, settings, map[string]string{"Origin": "https://other.example", "Sec-Fetch-Site": "cross-site"}); w.Code != http.StatusForbidden {
		t.Fatalf("cross-site form status=%d", w.Code)
	}
	settings.Set("warm_batch", "9999")
	if w := request(h, http.MethodPost, c.Path, cookie, settings, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid settings status=%d", w.Code)
	}
	settings.Set("warm_batch", "81")
	if w := request(h, http.MethodPost, c.Path, cookie, settings, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("settings status=%d: %s", w.Code, w.Body.String())
	}
	loaded, err := db.LoadAdminSettings(t.Context(), db.DB, db.AdminSettings{})
	if err != nil || loaded != (db.AdminSettings{ScanMinutes: 0, WarmMinutes: 5, WarmBatch: 81}) {
		t.Fatalf("persisted settings=%+v, %v", loaded, err)
	}
	if w := request(h, http.MethodPost, c.Path, cookie, url.Values{"action": {"warm"}, "csrf": {csrf[1]}}, nil); w.Code != http.StatusConflict {
		t.Fatalf("warm without origin status=%d", w.Code)
	}
	if w := request(h, http.MethodPost, "/api/sync", cookie, nil, nil); w.Code != http.StatusForbidden {
		t.Fatalf("CLI without explicit header status=%d", w.Code)
	}
	if w := request(h, http.MethodPost, "/api/sync", nil, nil, map[string]string{"X-Archive-CLI": "1", "Authorization": "Bearer " + password}); w.Code != http.StatusOK {
		t.Fatalf("authenticated CLI status=%d: %s", w.Code, w.Body.String())
	}
	userDir := filepath.Join(handler.VolumeDir, "UID42_Test_发布作品")
	if err := os.Mkdir(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "2024-01-15 20.30.45-视频-Test-作品.mp4"), []byte("sample"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := request(h, http.MethodPost, c.Path, cookie, url.Values{"action": {"scan"}, "csrf": {csrf[1]}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("start scan status=%d", w.Code)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		p = request(h, http.MethodGet, c.Path, cookie, nil, nil)
		if strings.Contains(p.Body.String(), "增量扫描 · 已完成") {
			break
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("scan did not finish: %s", p.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	var posts int
	if err := db.DB.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM posts WHERE uid='42'").Scan(&posts); err != nil || posts != 1 {
		t.Fatalf("posts after admin scan=%d, %v", posts, err)
	}
	t.Setenv("VOLUME_MARKER", "protected-volume")
	cliHeaders := map[string]string{"X-Archive-CLI": "1", "Authorization": "Bearer " + password}
	if w := request(h, http.MethodPost, "/api/sync?full=1", nil, nil, cliHeaders); w.Code != http.StatusServiceUnavailable ||
		!strings.Contains(w.Body.String(), "existing index preserved") || w.Header().Get("Cache-Control") != handler.CacheControlNoStore {
		t.Fatalf("offline CLI scan status=%d body=%s headers=%v", w.Code, w.Body.String(), w.Header())
	}
	if w := request(h, http.MethodGet, "/api/users", nil, nil, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"uid":"42"`) {
		t.Fatalf("offline archive did not serve previous index: %d %s", w.Code, w.Body.String())
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run()
	}()
	defer func() { cancel(); <-done }()
	deadline = time.Now().Add(3 * time.Second)
	for {
		p = request(h, http.MethodGet, c.Path, cookie, nil, nil)
		if strings.Contains(p.Body.String(), "启动扫描 · 已阻止") && strings.Contains(p.Body.String(), "原索引已保留") {
			break
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("startup guard was not visible in the admin console: %s", p.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	if w := request(h, http.MethodPost, c.Path, cookie, url.Values{"action": {"logout"}}, nil); w.Code != http.StatusForbidden || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("logout without CSRF: status=%d", w.Code)
	}
	logout := request(h, http.MethodPost, c.Path, cookie, url.Values{"action": {"logout"}, "csrf": {csrf[1]}}, nil)
	cleared := logout.Result().Cookies()
	if logout.Code != http.StatusSeeOther || len(cleared) != 1 || cleared[0].Name != cookie.Name || cleared[0].Path != cookie.Path || cleared[0].MaxAge >= 0 {
		t.Fatalf("logout response=%d headers=%v", logout.Code, logout.Header())
	}
	if loggedOut := request(h, http.MethodGet, c.Path, cookie, nil, nil); loggedOut.Code != http.StatusOK || !strings.Contains(loggedOut.Body.String(), "管理员登录") {
		t.Fatalf("logout did not revoke session: status=%d", loggedOut.Code)
	}
}

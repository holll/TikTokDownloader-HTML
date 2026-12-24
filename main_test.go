package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"TikTokDownloader-HTML/internal/db"
	"TikTokDownloader-HTML/internal/handler"
)

func TestResolveHostPrecedence(t *testing.T) {
	t.Setenv("HOST", "env.example")
	if got := resolveHost("cli.example"); got != "cli.example" {
		t.Errorf("CLI host = %q, want cli.example", got)
	}
	if got := resolveHost(""); got != "env.example" {
		t.Errorf("env host = %q, want env.example", got)
	}
	t.Setenv("HOST", "")
	if got := resolveHost(""); got != "127.0.0.1" {
		t.Errorf("default host = %q, want 127.0.0.1", got)
	}
	if got := net.JoinHostPort(resolveHost("[::1]"), "8080"); got != "[::1]:8080" {
		t.Errorf("IPv6 addr = %q, want [::1]:8080", got)
	}
}

func TestResolvePortPrecedence(t *testing.T) {
	t.Setenv("PORT", "9090")
	if got := resolvePort("7070"); got != "7070" {
		t.Errorf("CLI port = %q, want 7070", got)
	}
	if got := resolvePort(""); got != "9090" {
		t.Errorf("env port = %q, want 9090", got)
	}
	t.Setenv("PORT", "")
	if got := resolvePort(""); got != "8080" {
		t.Errorf("default port = %q, want 8080", got)
	}
}

func newTestHTTPHandler(t *testing.T) http.Handler {
	t.Helper()
	gin.SetMode(gin.TestMode)
	root := t.TempDir()
	if err := db.Init(filepath.Join(root, "data.db")); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	t.Cleanup(db.Close)

	volumeDir := filepath.Join(root, "volume")
	if err := os.MkdirAll(volumeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldRoot := handler.VolumeDir
	handler.VolumeDir = volumeDir
	t.Cleanup(func() { handler.VolumeDir = oldRoot })
	return newHTTPHandler(volumeDir)
}

func assertMainSecurityHeaders(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	want := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "frame-ancestors 'none'",
		"Permissions-Policy":      "camera=(), microphone=(), geolocation=(), payment=(), usb=()",
	}
	for name, value := range want {
		if got := w.Header().Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
	if got := w.Header().Get("Server"); got != "" {
		t.Errorf("Server = %q, want header absent", got)
	}
}

func TestHTTPResponseHeadersAndCacheContract(t *testing.T) {
	h := newTestHTTPHandler(t)
	cases := []struct {
		name        string
		method      string
		path        string
		headers     map[string]string
		wantStatus  int
		wantCache   string
		contentType string
	}{
		{name: "index HTML", method: http.MethodGet, path: "/", wantStatus: http.StatusOK, wantCache: handler.CacheControlHTML, contentType: "text/html"},
		{name: "user HTML", method: http.MethodGet, path: "/user/12345", wantStatus: http.StatusOK, wantCache: handler.CacheControlHTML, contentType: "text/html"},
		{name: "random HTML", method: http.MethodGet, path: "/random", wantStatus: http.StatusOK, wantCache: handler.CacheControlHTML, contentType: "text/html"},
		{name: "timeline HTML", method: http.MethodGet, path: "/timeline", wantStatus: http.StatusOK, wantCache: handler.CacheControlHTML, contentType: "text/html"},
		{name: "css asset", method: http.MethodGet, path: "/css/style.css", wantStatus: http.StatusOK, wantCache: handler.CacheControlStatic, contentType: "text/css"},
		{name: "js asset", method: http.MethodGet, path: "/js/app.js", wantStatus: http.StatusOK, wantCache: handler.CacheControlStatic, contentType: "application/javascript"},
		{name: "favicon", method: http.MethodGet, path: "/favicon.png", wantStatus: http.StatusOK, wantCache: handler.CacheControlStatic, contentType: "image/png"},
		{name: "api users", method: http.MethodGet, path: "/api/users", wantStatus: http.StatusOK, wantCache: handler.CacheControlNoStore, contentType: "application/json"},
		{name: "api invalid pagination", method: http.MethodGet, path: "/api/users/12345?limit=-1", wantStatus: http.StatusBadRequest, wantCache: handler.CacheControlNoStore, contentType: "application/json"},
		{name: "unknown route 404", method: http.MethodGet, path: "/missing", wantStatus: http.StatusNotFound, wantCache: handler.CacheControlNoStore},
		{name: "missing css 404", method: http.MethodGet, path: "/css/missing.css", wantStatus: http.StatusNotFound, wantCache: handler.CacheControlNoStore},
		{name: "method not allowed 405", method: http.MethodPost, path: "/api/users", wantStatus: http.StatusMethodNotAllowed, wantCache: handler.CacheControlNoStore},
		{
			name:       "cross-origin sync 403",
			method:     http.MethodPost,
			path:       "/api/sync",
			headers:    map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"},
			wantStatus: http.StatusForbidden,
			wantCache:  handler.CacheControlNoStore,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body *strings.Reader
			if tc.method == http.MethodPost {
				body = strings.NewReader("")
			}
			var req *http.Request
			if body != nil {
				req = httptest.NewRequest(tc.method, tc.path, body)
			} else {
				req = httptest.NewRequest(tc.method, tc.path, nil)
			}
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d body=%q", w.Code, tc.wantStatus, w.Body.String())
			}
			if got := w.Header().Get("Cache-Control"); got != tc.wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, tc.wantCache)
			}
			if tc.contentType != "" {
				if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, tc.contentType) {
					t.Errorf("Content-Type = %q, want prefix %q", got, tc.contentType)
				}
			}
			assertMainSecurityHeaders(t, w)
		})
	}
}

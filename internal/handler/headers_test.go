package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
)

func assertSecurityHeaders(t *testing.T, w *httptest.ResponseRecorder) {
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

func TestSecurityHeadersAndDefaultNoStoreCoverAllOutcomes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.HandleMethodNotAllowed = true
	r.Use(func(c *gin.Context) {
		defer func() {
			if recover() != nil {
				c.AbortWithStatus(http.StatusInternalServerError)
			}
		}()
		c.Next()
	})
	r.GET("/ok", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	r.GET("/panic", func(c *gin.Context) { panic("boom") })

	h := SecurityHeaders(r)
	cases := []struct {
		method, path string
		wantStatus   int
	}{
		{http.MethodGet, "/ok", http.StatusOK},
		{http.MethodGet, "/missing", http.StatusNotFound},
		{http.MethodPost, "/ok", http.StatusMethodNotAllowed},
		{http.MethodGet, "/panic", http.StatusInternalServerError},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.wantStatus {
			t.Errorf("%s %s status = %d, want %d", tc.method, tc.path, w.Code, tc.wantStatus)
		}
		if got := w.Header().Get("Cache-Control"); got != CacheControlNoStore {
			t.Errorf("%s %s Cache-Control = %q, want %q", tc.method, tc.path, got, CacheControlNoStore)
		}
		assertSecurityHeaders(t, w)
	}
}

func TestMediaHeadersCacheOnSuccessAndError(t *testing.T) {
	f := newMediaFixture(t, "2026-11-05 12.00.35-图集-北辰-样例.png", []byte("0123456789abcdef"))
	h := SecurityHeaders(f.router())

	// Successful GET and HEAD are publicly cacheable for a year.
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, f.mediaURL(f.uid, f.filename), nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%q", method, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Cache-Control"); got != CacheControlMedia {
			t.Errorf("%s Cache-Control = %q, want %q", method, got, CacheControlMedia)
		}
		if got := w.Header().Get("Content-Type"); got != "image/png" {
			t.Errorf("%s Content-Type = %q, want image/png", method, got)
		}
		if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s X-Content-Type-Options = %q, want nosniff", method, got)
		}
		assertSecurityHeaders(t, w)
	}

	// Valid Range (206) stays publicly cacheable.
	req := httptest.NewRequest(http.MethodGet, f.mediaURL(f.uid, f.filename), nil)
	req.Header.Set("Range", "bytes=2-5")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusPartialContent {
		t.Fatalf("valid Range status = %d, want 206", w.Code)
	}
	if got := w.Header().Get("Cache-Control"); got != CacheControlMedia {
		t.Errorf("valid Range Cache-Control = %q, want %q", got, CacheControlMedia)
	}

	// Invalid Range (416), unregistered files (404), and malformed paths are
	// errors and must never be publicly cached.
	req = httptest.NewRequest(http.MethodGet, f.mediaURL(f.uid, f.filename), nil)
	req.Header.Set("Range", "bytes=999-")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("invalid Range status = %d, want 416", w.Code)
	}
	if got := w.Header().Get("Cache-Control"); got != CacheControlNoStore {
		t.Errorf("invalid Range Cache-Control = %q, want %q", got, CacheControlNoStore)
	}
	assertSecurityHeaders(t, w)

	for _, path := range []string{
		f.mediaURL(f.uid, "2026-11-05%2012.00.36-%E5%9B%BE%E9%9B%86-%E5%8C%97%E8%BE%B0-%E6%9C%AA%E7%99%BB%E8%AE%B0.png"),
		"/media/notnumeric/" + url.PathEscape(f.filename),
	} {
		req = httptest.NewRequest(http.MethodGet, path, nil)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", path, w.Code)
		}
		if got := w.Header().Get("Cache-Control"); got != CacheControlNoStore {
			t.Errorf("GET %s Cache-Control = %q, want %q", path, got, CacheControlNoStore)
		}
		assertSecurityHeaders(t, w)
	}
}

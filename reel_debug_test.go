package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"TikTokDownloader-HTML/internal/handler"
)

func TestReelDebugPages(t *testing.T) {
	gin.SetMode(gin.TestMode)
	asset := buildAssetManifest().bySource["js/reel-debug.js"]
	if asset.url == "" {
		t.Fatal("Reel debug script is not in the embedded asset manifest")
	}
	for _, tc := range []struct {
		name, config, path string
		wantDebug          bool
	}{
		{"default off", "", "/?reel_debug=1", false},
		{"explicit off", "0", "/?reel_debug=1", false},
		{"enabled but not requested", "1", "/", false},
		{"disabled by query", "1", "/?reel_debug=0", false},
		{"home", "1", "/?reel_debug=1", true},
		{"user", "1", "/user/123?view=reel&reel_debug=1", true},
		{"random", "1", "/random?reel_debug=1", true},
		{"timeline", "1", "/timeline?reel_debug=1", true},
		{"following has no Reel", "1", "/following?reel_debug=1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("REEL_DEBUG", tc.config)
			h := newHTTPHandler(t.TempDir(), nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", w.Code)
			}
			if got := strings.Contains(w.Body.String(), `<script defer src="`+asset.url+`"></script>`); got != tc.wantDebug {
				t.Errorf("debug script present = %t, want %t", got, tc.wantDebug)
			}
			cache := handler.CacheControlHTML
			if tc.wantDebug {
				cache = handler.CacheControlNoStore
			}
			if got := w.Header().Get("Cache-Control"); got != cache {
				t.Errorf("Cache-Control = %q, want %q", got, cache)
			}
		})
	}
}

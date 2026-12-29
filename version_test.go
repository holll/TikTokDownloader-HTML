package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime/debug"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"TikTokDownloader-HTML/internal/handler"
)

func TestVersionEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := newHTTPHandler(t.TempDir(), nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/version", nil))
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != handler.CacheControlNoStore {
		t.Fatalf("GET /api/version: status=%d cache=%q", w.Code, w.Header().Get("Cache-Control"))
	}
	assertMainSecurityHeaders(t, w)
	var got buildMetadata
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if want := currentBuildMetadata(); !reflect.DeepEqual(got, want) {
		t.Errorf("body = %s, want %+v", w.Body, want)
	}
}

func TestBuildMetadataTimestampAndVCS(t *testing.T) {
	settings := []debug.BuildSetting{
		{Key: "vcs.time", Value: "2024-10-01T00:00:00Z"},
		{Key: "vcs.revision", Value: "abc123"},
		{Key: "vcs.modified", Value: "false"},
	}
	got := newBuildMetadata("v1.2.3", "2026-12-27T12:00:00+08:00", settings)
	if got.Version != "v1.2.3" || got.Commit != "abc123" || got.Dirty == nil || *got.Dirty {
		t.Fatalf("version/commit/dirty = %+v", got)
	}
	if got.BuildTime == nil || got.BuildTime.Format(time.RFC3339) != "2026-12-27T04:00:00Z" {
		t.Errorf("build_time = %v, want UTC build timestamp", got.BuildTime)
	}
	for _, timestamp := range []string{"", "invalid"} {
		if got := newBuildMetadata("dev", timestamp, settings); got.BuildTime != nil {
			t.Errorf("build_time = %v without a valid build timestamp", got.BuildTime)
		}
	}
}

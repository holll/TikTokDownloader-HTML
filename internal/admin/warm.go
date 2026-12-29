package admin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"TikTokDownloader-HTML/internal/db"
)

const (
	warmCycle = 7 * 24 * time.Hour
	warmRetry = time.Hour
)

func cdnOrigin(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.EscapedPath() != "" && u.EscapedPath() != "/") ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || u.Opaque != "" {
		return "", errors.New("ADMIN_CDN_ORIGIN 必须为 HTTPS 源地址，不可包含路径、查询参数或凭据")
	}
	host := strings.ToLower(u.Host)
	if u.Port() == "443" {
		host = strings.TrimSuffix(host, ":443")
	}
	return "https://" + host, nil
}

func newWarmClient() *http.Client {
	return &http.Client{
		Timeout: 90 * time.Second,
		// The configured CDN is the only destination. An upstream response
		// cannot redirect the worker to the LAN or to a different host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type warmResult struct {
	Selected, OK, Failed int
	Bytes                int64
	FirstError           string
}

func runWarmBatch(ctx context.Context, d *sql.DB, client *http.Client, origin string, limit int, now func() time.Time) (result warmResult, err error) {
	candidates, err := db.DueWarmCandidates(ctx, d, origin, now(), warmCycle, limit)
	if err != nil {
		return result, err
	}
	result.Selected = len(candidates)
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		status, n, requestErr := warmGet(ctx, client, origin+candidate.Path())
		result.Bytes += n
		if err := ctx.Err(); err != nil {
			return result, err
		}
		var success, retry time.Time
		if requestErr == nil {
			success = now()
		} else {
			retry = now().Add(warmRetry)
			if result.FirstError == "" {
				result.FirstError = requestErr.Error()
			}
		}
		// A concurrent full scan can hold SQLite's single writer for a
		// while. Retry the checkpoint, not the CDN request, before advancing.
		if err := storeWarmResult(ctx, d, origin, candidate, success, retry); err != nil {
			return result, fmt.Errorf("保存预热记录: %w", err)
		}
		if requestErr == nil {
			result.OK++
		} else {
			result.Failed++
		}
		if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
			break
		}
	}
	return result, nil
}

func storeWarmResult(ctx context.Context, d *sql.DB, origin string, candidate db.WarmCandidate, success, retry time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for attempt := 0; ; attempt++ {
		err := db.RecordWarmResult(ctx, d, origin, candidate, success, retry)
		if err == nil || ctx.Err() != nil || !db.IsBusy(err) {
			return err
		}
		if attempt == 0 {
			log.Print("[admin] 等待扫描释放 SQLite 写锁，暂缓保存 CDN 预热结果")
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func warmGet(ctx context.Context, client *http.Client, target string) (int, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, 0, errors.New("无效的媒体地址")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, 0, errors.New("CDN 连接失败或超时")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, 0, fmt.Errorf("CDN 返回 HTTP %d", resp.StatusCode)
	}
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !strings.HasPrefix(kind, "video/") && !strings.HasPrefix(kind, "image/") {
		return resp.StatusCode, 0, errors.New("CDN 响应不是图片或视频")
	}
	public := false
	for _, value := range resp.Header.Values("Cache-Control") {
		for directive := range strings.SplitSeq(value, ",") {
			key, _, _ := strings.Cut(directive, "=")
			switch strings.ToLower(strings.TrimSpace(key)) {
			case "private", "no-store":
				return resp.StatusCode, 0, errors.New("CDN 响应不允许公开缓存")
			case "public":
				public = true
			}
		}
	}
	if !public {
		return resp.StatusCode, 0, errors.New("CDN 响应缺少 Cache-Control: public")
	}
	n, err := io.Copy(io.Discard, resp.Body)
	if err != nil || n == 0 {
		return resp.StatusCode, n, errors.New("媒体下载未完成或内容为空")
	}
	return resp.StatusCode, n, nil
}

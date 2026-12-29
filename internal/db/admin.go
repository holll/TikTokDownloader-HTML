package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// IsBusy reports a retryable SQLite writer conflict.
func IsBusy(err error) bool { return isSQLiteBusy(err) }

type AdminSettings struct {
	ScanMinutes int
	WarmMinutes int
	WarmBatch   int
}

func LoadAdminSettings(ctx context.Context, d *sql.DB, defaults AdminSettings) (AdminSettings, error) {
	var settings AdminSettings
	err := d.QueryRowContext(ctx, `SELECT scan_minutes, warm_minutes, warm_batch FROM admin_settings WHERE id = 1`).Scan(
		&settings.ScanMinutes, &settings.WarmMinutes, &settings.WarmBatch)
	if errors.Is(err, sql.ErrNoRows) {
		return defaults, nil
	}
	return settings, err
}

func SaveAdminSettings(ctx context.Context, d *sql.DB, settings AdminSettings) error {
	_, err := d.ExecContext(ctx, `INSERT INTO admin_settings (id, scan_minutes, warm_minutes, warm_batch) VALUES (1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET scan_minutes = excluded.scan_minutes, warm_minutes = excluded.warm_minutes, warm_batch = excluded.warm_batch`,
		settings.ScanMinutes, settings.WarmMinutes, settings.WarmBatch)
	return err
}

type ArchiveCounts struct {
	Users, Posts, Media int
}

// LoadArchiveCounts is independent of CDN configuration and its URL aggregation.
func LoadArchiveCounts(ctx context.Context, d *sql.DB) (ArchiveCounts, error) {
	var counts ArchiveCounts
	err := d.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM users), (SELECT COUNT(*) FROM posts), (SELECT COUNT(*) FROM media)`).Scan(&counts.Users, &counts.Posts, &counts.Media)
	return counts, err
}

type WarmStats struct {
	Total, Cached, Uncached int
	Expired                 int
	CoveragePercent         int
	LastSuccessAt           time.Time
	LastSuccessText         string
}

// LoadWarmStats reports distinct registered media URLs for one CDN origin.
// Cached means the worker recorded a successful public-cache response within
// the seven-day warm cycle; it is an operational estimate, not every EdgeOne
// node's instantaneous cache state.
func LoadWarmStats(ctx context.Context, d *sql.DB, origin string, now time.Time, cycle time.Duration) (WarmStats, error) {
	var stats WarmStats
	cutoff := now.Add(-cycle).Unix()
	var last sql.NullInt64
	err := d.QueryRowContext(ctx, `WITH resources AS (
		SELECT p.uid, m.filename
		FROM media m JOIN posts p ON p.id = m.post_id
		WHERE p.uid <> '' AND p.uid NOT GLOB '*[^0-9]*'
			AND m.filename NOT IN ('', '.', '..') AND instr(m.filename, '/') = 0
			AND instr(m.filename, char(92)) = 0 AND instr(m.filename, char(0)) = 0
		GROUP BY p.uid, m.filename
	)
	SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN s.succeeded_at >= ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN s.succeeded_at > 0 AND s.succeeded_at < ? THEN 1 ELSE 0 END), 0),
		MAX(s.succeeded_at)
	FROM resources r
	LEFT JOIN cdn_warm_state s ON s.origin = ? AND s.uid = r.uid AND s.filename = r.filename`,
		cutoff, cutoff, origin).Scan(&stats.Total, &stats.Cached, &stats.Expired, &last)
	if err != nil {
		return WarmStats{}, err
	}
	stats.Uncached = stats.Total - stats.Cached
	if stats.Total > 0 {
		stats.CoveragePercent = stats.Cached * 100 / stats.Total
	}
	if last.Valid && last.Int64 > 0 {
		stats.LastSuccessAt = time.Unix(last.Int64, 0)
		stats.LastSuccessText = stats.LastSuccessAt.Format("2006-01-02 15:04:05 MST")
	}
	return stats, nil
}

type WarmCandidate struct {
	UID      string
	Filename string
}

func (c WarmCandidate) Path() string { return mediaURL(c.UID, c.Filename) }

// DueWarmCandidates takes a bounded snapshot and releases SQLite resources
// before any network I/O. Files that appear in multiple posts share one URL.
func DueWarmCandidates(ctx context.Context, d *sql.DB, origin string, now time.Time, cycle time.Duration, limit int) ([]WarmCandidate, error) {
	rows, err := d.QueryContext(ctx, `SELECT p.uid, m.filename
		FROM media m JOIN posts p ON p.id = m.post_id
		LEFT JOIN cdn_warm_state s ON s.origin = ? AND s.uid = p.uid AND s.filename = m.filename
		WHERE (s.succeeded_at IS NULL OR s.succeeded_at <= ?) AND (s.retry_after IS NULL OR s.retry_after <= ?)
			AND p.uid <> '' AND p.uid NOT GLOB '*[^0-9]*'
			AND m.filename NOT IN ('', '.', '..') AND instr(m.filename, '/') = 0
			AND instr(m.filename, char(92)) = 0 AND instr(m.filename, char(0)) = 0
		GROUP BY p.uid, m.filename, s.succeeded_at
		ORDER BY COALESCE(s.succeeded_at, 0) ASC, p.uid ASC, m.filename ASC LIMIT ?`,
		origin, now.Add(-cycle).Unix(), now.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	candidates := make([]WarmCandidate, 0, limit)
	for rows.Next() {
		var c WarmCandidate
		if err := rows.Scan(&c.UID, &c.Filename); err != nil {
			return nil, err
		}
		candidates = append(candidates, c)
	}
	return candidates, rows.Err()
}

// RecordWarmResult retains the last successful time on failure and pushes the
// next retry out, so permanently broken URLs don't monopolize the front of the queue.
func RecordWarmResult(ctx context.Context, d *sql.DB, origin string, candidate WarmCandidate, success, retry time.Time) error {
	var succeededAt, retryAfter int64
	if !success.IsZero() {
		succeededAt = success.Unix()
	}
	if !retry.IsZero() {
		retryAfter = retry.Unix()
	}
	_, err := d.ExecContext(ctx, `INSERT INTO cdn_warm_state (origin, uid, filename, succeeded_at, retry_after) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(origin, uid, filename) DO UPDATE SET
			succeeded_at = MAX(cdn_warm_state.succeeded_at, excluded.succeeded_at), retry_after = excluded.retry_after`,
		origin, candidate.UID, candidate.Filename, succeededAt, retryAfter)
	return err
}

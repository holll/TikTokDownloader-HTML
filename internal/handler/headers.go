package handler

import (
	"net/http"
)

// Cache-Control policies. Keep them in one place so handlers, tests and docs
// describe the same contract. EdgeOne/CDN is expected to follow these origin
// response headers; API and error responses must never be publicly cached.
const (
	// CacheControlNoStore is the default for every response until a handler
	// knows the response succeeded, and for all API/error outcomes.
	CacheControlNoStore = "private, no-store"
	// CacheControlHTML keeps the shell revalidated while retaining browser
	// back-forward-cache eligibility; the HTML contains current hashed asset URLs.
	CacheControlHTML = "public, max-age=0, must-revalidate"
	// CacheControlStatic is conservative for legacy, unversioned asset URLs.
	CacheControlStatic = "public, max-age=300, stale-while-revalidate=86400"
	// CacheControlHashedStatic is safe because the URL changes whenever the
	// embedded asset bytes change.
	CacheControlHashedStatic = "public, max-age=31536000, immutable"
	// CacheControlMedia is justified because media URLs contain the original
	// timestamped filename. Overwriting a registered file at the same URL
	// requires an explicit CDN purge (or a renamed file).
	CacheControlMedia = "public, max-age=31536000, immutable"
)

// SecurityHeaders applies the baseline security and cache headers to every
// response. It must wrap the complete handler, including
// http.CrossOriginProtection, so its 403 rejections and Gin's 404/405/500
// responses are covered as well. Handlers opt in to public caching only after
// they have determined the response is a successful representation.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		// frame-ancestors only restricts embedding; it does not restrict
		// scripts/styles, so the existing inline page scripts keep working.
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		h.Set("Cache-Control", CacheControlNoStore)
		// Do not leak server software/version information.
		h.Del("Server")
		next.ServeHTTP(w, r)
	})
}

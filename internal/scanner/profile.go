package scanner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"

	"TikTokDownloader-HTML/internal/models"
)

const maxProfileBytes = 64 * 1024

// ErrInvalidProfile identifies sidecars that were read but cannot be accepted.
// Other errors are filesystem failures that a later scan may be able to retry.
var ErrInvalidProfile = errors.New("invalid profile")

var secUIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)

// ReadProfile reads the optional v1 sidecar produced by the downloader.
// Paths and raw JSON fields never come from an HTTP request.
func ReadProfile(volume *os.Root, user UserInfo) (*models.UserProfile, error) {
	info, err := volume.Lstat(user.DirName)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("profile directory is not a regular directory")
	}
	dir, err := volume.OpenRoot(user.DirName)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	opened, err := dir.Stat(".")
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("profile directory changed while opening")
	}
	const name = "profile.json"
	info, err = dir.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxProfileBytes {
		return nil, fmt.Errorf("%w: must be a regular file of at most 64 KiB", ErrInvalidProfile)
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.New("profile changed while opening")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxProfileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxProfileBytes {
		return nil, fmt.Errorf("%w: exceeds 64 KiB", ErrInvalidProfile)
	}
	var profile models.UserProfile
	if err := json.Unmarshal(raw, &profile); err != nil {
		return nil, fmt.Errorf("%w: invalid JSON", ErrInvalidProfile)
	}
	if profile.SchemaVersion != 1 || profile.Platform != "douyin" || profile.UID != user.UID {
		return nil, fmt.Errorf("%w: version, platform or UID does not match", ErrInvalidProfile)
	}
	profile.ProfileURL = ""
	if secUIDPattern.MatchString(profile.SecUID) {
		profile.ProfileURL = "https://www.douyin.com/user/" + profile.SecUID
	}
	avatar, err := url.Parse(profile.AvatarURL)
	if err != nil || avatar.Scheme != "https" || avatar.Hostname() == "" || avatar.User != nil {
		profile.AvatarURL = ""
	}
	return &profile, nil
}

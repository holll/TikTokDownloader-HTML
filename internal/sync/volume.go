package sync

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// ErrVolumeUnavailable indicates that a protected scan could not verify its
// configured media volume. The caller should retain the previous index.
var ErrVolumeUnavailable = errors.New("media volume unavailable; existing index preserved")

const (
	volumeMarkerName = ".tikdownloader-volume"
	maxMarkerIDBytes = 128
	maxMarkerBytes   = 512
)

func verifyVolumeMarker(root *os.Root, expected string) error {
	info, err := root.Lstat(volumeMarkerName)
	if err != nil {
		return fmt.Errorf("%w: cannot find %s: %v", ErrVolumeUnavailable, volumeMarkerName, err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxMarkerBytes {
		return fmt.Errorf("%w: %s must be a small regular file", ErrVolumeUnavailable, volumeMarkerName)
	}
	f, err := root.Open(volumeMarkerName)
	if err != nil {
		return fmt.Errorf("%w: cannot open %s: %v", ErrVolumeUnavailable, volumeMarkerName, err)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return fmt.Errorf("%w: %s changed while opening", ErrVolumeUnavailable, volumeMarkerName)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxMarkerBytes+1))
	if err != nil {
		return fmt.Errorf("%w: cannot read %s: %v", ErrVolumeUnavailable, volumeMarkerName, err)
	}
	if len(data) > maxMarkerBytes || strings.TrimSpace(string(data)) != expected {
		return fmt.Errorf("%w: %s does not match VOLUME_MARKER", ErrVolumeUnavailable, volumeMarkerName)
	}
	return nil
}

// Re-open the configured path rather than checking only the pinned root: the
// old filesystem may remain readable through a handle after a lazy unmount.
func verifyCurrentVolume(path string, original os.FileInfo, expected string) error {
	current, err := os.OpenRoot(path)
	if err != nil {
		return fmt.Errorf("%w: cannot re-open archive root: %v", ErrVolumeUnavailable, err)
	}
	defer current.Close()
	info, err := current.Stat(".")
	if err != nil || !os.SameFile(original, info) {
		return fmt.Errorf("%w: archive root changed during scan", ErrVolumeUnavailable)
	}
	return verifyVolumeMarker(current, expected)
}

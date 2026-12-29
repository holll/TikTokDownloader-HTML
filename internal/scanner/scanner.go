package scanner

import (
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// UserInfo holds the minimal information about a scanned user directory.
type UserInfo struct {
	UID      string
	Nickname string
	DirName  string
	DirPath  string // full absolute path to the media directory
	ModTime  time.Time
}

// ParseUserDirName parses and validates a user media directory name.
// It rejects names containing path separators or NUL bytes so that the same
// rules can be applied to values loaded from the database.
var userDirRe = regexp.MustCompile(`^UID(\d+)_(.*?)_发布作品$`)

func ParseUserDirName(name string) (uid, nickname string, ok bool) {
	if name == "" || name == "." || name == ".." ||
		strings.ContainsAny(name, `/\\`) || strings.ContainsRune(name, 0) {
		return "", "", false
	}
	m := userDirRe.FindStringSubmatch(name)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// UserDirMatchesUID reports whether dirName is a valid user directory name for
// exactly the given numeric uid.
func UserDirMatchesUID(uid, dirName string) bool {
	dirUID, _, ok := ParseUserDirName(dirName)
	return ok && dirUID == uid
}

// ScanUsers walks volumeDir and returns all matching user directories sorted
// alphabetically by name. If multiple directories claim one UID, the directory
// with the newest filesystem modification time wins and a warning is logged.
// Equal timestamps keep the first alphabetically sorted directory so the
// choice remains deterministic.
func ScanUsers(volumeDir string) ([]UserInfo, error) {
	volumeDir, err := filepath.Abs(volumeDir)
	if err != nil {
		return nil, fmt.Errorf("resolve volume directory %q: %w", volumeDir, err)
	}
	volume, err := os.OpenRoot(volumeDir)
	if err != nil {
		return nil, err
	}
	defer volume.Close()
	return ScanUsersRoot(volume, volumeDir)
}

// ScanUsersRoot enumerates the open volume, using absDir only for stored paths.
func ScanUsersRoot(volume *os.Root, absDir string) ([]UserInfo, error) {
	entries, err := fs.ReadDir(volume.FS(), ".")
	if err != nil {
		return nil, err
	}

	// fs.ReadDir returns entries sorted by name for deterministic tie-breaking.

	var users []UserInfo
	seenUID := make(map[string]int)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		uid, nickname, ok := ParseUserDirName(name)
		if !ok {
			continue
		}
		info, err := volume.Lstat(name)
		if err != nil {
			return nil, fmt.Errorf("stat user directory %q: %w", name, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("user directory %q changed during enumeration", name)
		}
		candidateTime := info.ModTime()
		candidate := UserInfo{
			UID:      uid,
			Nickname: nickname,
			DirName:  name,
			DirPath:  filepath.Join(absDir, name),
			ModTime:  candidateTime,
		}
		previousIndex, duplicate := seenUID[uid]
		if !duplicate {
			seenUID[uid] = len(users)
			users = append(users, candidate)
			continue
		}

		previous := users[previousIndex]
		previousTime := previous.ModTime
		if candidateTime.After(previousTime) {
			users[previousIndex] = candidate
			log.Printf("[scanner] WARN duplicate UID %s: directories %q (%s) and %q (%s); selecting newer directory %q",
				uid, previous.DirName, previousTime.Format(time.RFC3339), name, candidateTime.Format(time.RFC3339), name)
		} else {
			log.Printf("[scanner] WARN duplicate UID %s: directories %q (%s) and %q (%s); keeping newer directory %q",
				uid, previous.DirName, previousTime.Format(time.RFC3339), name, candidateTime.Format(time.RFC3339), previous.DirName)
		}
	}
	sort.Slice(users, func(i, j int) bool {
		return users[i].DirName < users[j].DirName
	})
	return users, nil
}

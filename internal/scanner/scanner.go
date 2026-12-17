package scanner

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// UserInfo holds the minimal information about a scanned user directory.
type UserInfo struct {
	UID      string
	Nickname string
	DirName  string
	DirPath  string // full absolute path to the media directory
}

// userDirRe matches "UID{id}_{nickname}_发布作品"
var userDirRe = regexp.MustCompile(`^UID(\d+)_(.*?)_发布作品$`)

// ParseUserDirName parses and validates a user media directory name.
// It rejects names containing path separators or NUL bytes so that the same
// rules can be applied to values loaded from the database.
func ParseUserDirName(name string) (uid, nickname string, ok bool) {
	if name == "" || name == "." || name == ".." ||
		strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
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

// ScanUsers walks volumeDir and returns all matching user directories
// sorted alphabetically by name. Duplicate UIDs are rejected because the
// mapping from a UID to a single media directory would be ambiguous.
func ScanUsers(volumeDir string) ([]UserInfo, error) {
	entries, err := os.ReadDir(volumeDir)
	if err != nil {
		return nil, err
	}

	// Sort for deterministic output
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	var users []UserInfo
	seenUID := make(map[string]string)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		uid, nickname, ok := ParseUserDirName(name)
		if !ok {
			continue
		}
		if prev, dup := seenUID[uid]; dup {
			return nil, fmt.Errorf("duplicate UID %s: directories %q and %q both claim this UID; refusing to overwrite because the user directory mapping is ambiguous", uid, prev, name)
		}
		seenUID[uid] = name
		users = append(users, UserInfo{
			UID:      uid,
			Nickname: nickname,
			DirName:  name,
			DirPath:  filepath.Join(volumeDir, name),
		})
	}
	return users, nil
}

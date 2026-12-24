package scanner

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestParseUserDirNameRules(t *testing.T) {
	uid, nick, ok := ParseUserDirName("UID12345_北辰_发布作品")
	if !ok || uid != "12345" || nick != "北辰" {
		t.Fatalf("parse = (%q,%q,%v)", uid, nick, ok)
	}
	for _, bad := range []string{
		"", ".", "..", "UID123_x_发布作品/../y", `UID123_x\y_发布作品`, "UIDabc_x_发布作品", "UID123_x.png",
	} {
		if _, _, ok := ParseUserDirName(bad); ok {
			t.Errorf("ParseUserDirName(%q) accepted invalid name", bad)
		}
	}
	if !UserDirMatchesUID("12345", "UID12345_北辰_发布作品") {
		t.Error("expected matching uid to validate")
	}
	if UserDirMatchesUID("999", "UID12345_北辰_发布作品") {
		t.Error("expected mismatched uid to be rejected")
	}
}

func TestScanUsersKeepsAlphabeticalOrderAfterDuplicateSelection(t *testing.T) {
	root := t.TempDir()
	names := []string{
		"UID42_A_发布作品",
		"UID100_B_发布作品",
		"UID42_Z_发布作品",
	}
	for _, name := range names {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newTime := oldTime.Add(time.Hour)
	if err := os.Chtimes(filepath.Join(root, names[0]), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(root, names[2]), newTime, newTime); err != nil {
		t.Fatal(err)
	}

	users, err := ScanUsers(root)
	if err != nil {
		t.Fatalf("ScanUsers error = %v", err)
	}
	got := make([]string, len(users))
	for i := range users {
		got[i] = users[i].DirName
	}
	want := []string{"UID100_B_发布作品", "UID42_Z_发布作品"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ScanUsers order = %v, want %v", got, want)
	}
}

func TestScanUsersSelectsNewestDuplicateUID(t *testing.T) {
	root := t.TempDir()
	older := filepath.Join(root, "UID42_甲_发布作品")
	newer := filepath.Join(root, "UID42_乙_发布作品")
	for _, name := range []string{older, newer} {
		if err := os.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newTime := oldTime.Add(2 * time.Hour)
	if err := os.Chtimes(older, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(newer, newTime, newTime); err != nil {
		t.Fatal(err)
	}

	users, err := ScanUsers(root)
	if err != nil {
		t.Fatalf("ScanUsers error = %v", err)
	}
	if len(users) != 1 || users[0].DirName != filepath.Base(newer) {
		t.Fatalf("ScanUsers = %#v, want newest directory %q", users, filepath.Base(newer))
	}
}

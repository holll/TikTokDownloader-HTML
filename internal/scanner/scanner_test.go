package scanner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestScanUsersRejectsDuplicateUID(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"UID42_甲_发布作品", "UID42_乙_发布作品"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_, err := ScanUsers(root)
	if err == nil || !strings.Contains(err.Error(), "duplicate UID 42") {
		t.Fatalf("ScanUsers error = %v, want duplicate UID error", err)
	}
}

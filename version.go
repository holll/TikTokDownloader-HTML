package main

import (
	"runtime/debug"
	"strconv"
	"time"
)

// Set by scripts/build.sh via linker flags. Go does not record a build time
// by default; vcs.time, when present, describes the commit, not the build.
var (
	buildVersion = "dev"
	buildTime    string
)

type buildMetadata struct {
	Version   string     `json:"version"`
	BuildTime *time.Time `json:"build_time"`
	Commit    string     `json:"commit,omitempty"`
	Dirty     *bool      `json:"dirty,omitempty"`
}

func currentBuildMetadata() buildMetadata {
	var settings []debug.BuildSetting
	if info, ok := debug.ReadBuildInfo(); ok {
		settings = info.Settings
	}
	return newBuildMetadata(buildVersion, buildTime, settings)
}

func newBuildMetadata(version, timestamp string, settings []debug.BuildSetting) buildMetadata {
	metadata := buildMetadata{Version: version}
	if t, err := time.Parse(time.RFC3339, timestamp); err == nil {
		t = t.UTC()
		metadata.BuildTime = &t
	}
	for _, setting := range settings {
		switch setting.Key {
		case "vcs.revision":
			metadata.Commit = setting.Value
		case "vcs.modified":
			if dirty, err := strconv.ParseBool(setting.Value); err == nil {
				metadata.Dirty = &dirty
			}
		}
	}
	return metadata
}

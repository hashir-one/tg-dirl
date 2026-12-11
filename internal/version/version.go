package version

import (
	"os"
	"runtime/debug"
	"strings"
)

// Semantic release version for primary server and HTTP workers.
// Overridable at link time with -ldflags "-X tg-dirl/internal/version.Version=...".
var (
	Version   = "2.2.0"
	Commit    = ""
	BuildTime = ""
)

var commitEnvVars = []string{
	"APP_GIT_COMMIT",
	"KOYEB_GIT_SHA",
	"GIT_COMMIT",
	"SOURCE_VERSION",
	"RAILWAY_GIT_COMMIT_SHA",
	"RENDER_GIT_COMMIT",
	"GITHUB_SHA",
}

// Info describes the running binary version and revision metadata.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit,omitempty"`
	BuildTime string `json:"build_time,omitempty"`
	Label     string `json:"label"`
	Dirty     bool   `json:"dirty,omitempty"`
}

// Current resolves the active build metadata using link-time ldflags first,
// then platform environment variables (such as Koyeb's KOYEB_GIT_SHA), and
// finally Go's embedded VCS build info when present.
func Current() Info {
	bi, _ := debug.ReadBuildInfo()
	return resolveInfo(Version, Commit, BuildTime, os.Getenv, bi)
}

func resolveInfo(ver, commit, buildTime string, getenv func(string) string, bi *debug.BuildInfo) Info {
	ver = strings.TrimSpace(ver)
	if ver == "" {
		ver = "dev"
	}
	commit = strings.TrimSpace(commit)
	buildTime = strings.TrimSpace(buildTime)
	dirty := false

	if commit == "" && getenv != nil {
		for _, envName := range commitEnvVars {
			if candidate := strings.TrimSpace(getenv(envName)); candidate != "" {
				commit = candidate
				break
			}
		}
	}

	if bi != nil {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				if commit == "" && strings.TrimSpace(s.Value) != "" {
					commit = strings.TrimSpace(s.Value)
				}
			case "vcs.time":
				if buildTime == "" && strings.TrimSpace(s.Value) != "" {
					buildTime = strings.TrimSpace(s.Value)
				}
			case "vcs.modified":
				if s.Value == "true" {
					dirty = true
				}
			}
		}
	}

	short := ShortCommit(commit)
	if strings.EqualFold(short, "unknown") {
		short = ""
	}

	label := ver
	if label != "dev" && !strings.HasPrefix(strings.ToLower(label), "v") {
		label = "v" + label
	}
	if short != "" {
		if dirty {
			label = label + " (" + short + "*)"
		} else {
			label = label + " (" + short + ")"
		}
	} else if dirty {
		label = label + "*"
	}

	return Info{
		Version:   ver,
		Commit:    short,
		BuildTime: buildTime,
		Label:     label,
		Dirty:     dirty,
	}
}

// ShortCommit normalizes a commit hash or tag to a compact 7-character display form.
func ShortCommit(commit string) string {
	commit = strings.TrimSpace(commit)
	if commit == "" || strings.EqualFold(commit, "unknown") {
		return ""
	}
	if len(commit) > 7 {
		return strings.ToLower(commit[:7])
	}
	return strings.ToLower(commit)
}

// CommitMatches checks whether two commit references represent the same revision
// (supporting short vs full SHA prefix matching).
func CommitMatches(a, b string) bool {
	na := strings.TrimSpace(strings.ToLower(a))
	nb := strings.TrimSpace(strings.ToLower(b))
	if na == "" || nb == "" || na == "unknown" || nb == "unknown" {
		return false
	}
	if len(na) >= 7 && len(nb) >= 7 {
		return strings.HasPrefix(na, nb) || strings.HasPrefix(nb, na)
	}
	return na == nb
}

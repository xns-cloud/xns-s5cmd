package version

import (
	"runtime/debug"
	"strings"
)

const (
	// defaultVersion and defaultGitCommit are the values a build gets when no
	// -ldflags -X sets them.
	defaultVersion   = "v0.0.0"
	defaultGitCommit = "dev"

	// shortCommitLen is how many characters of the commit hash are shown.
	shortCommitLen = 7
)

var (
	// Version represents the git tag of a particular release.
	Version = defaultVersion

	// GitCommit represents git commit hash of a particular release.
	GitCommit = defaultGitCommit
)

func init() {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	Version, GitCommit = fromBuildInfo(Version, GitCommit, info)
}

// fromBuildInfo fills a version or commit still at its default from the
// module and VCS data Go stamps into the binary, so `go install` and plain
// `go build` report something better than v0.0.0-dev. A value set with
// -ldflags is never replaced.
func fromBuildInfo(version, commit string, info *debug.BuildInfo) (string, string) {
	if info == nil {
		return version, commit
	}
	if version == defaultVersion && info.Main.Version != "" && info.Main.Version != "(devel)" {
		version = info.Main.Version
	}
	if commit == defaultGitCommit {
		for _, s := range info.Settings {
			if s.Key != "vcs.revision" || s.Value == "" {
				continue
			}
			commit = s.Value
			if len(commit) > shortCommitLen {
				commit = commit[:shortCommitLen]
			}
			break
		}
	}
	return version, commit
}

// GetHumanVersion returns human readable version information.
func GetHumanVersion() string {
	version := Version
	if !strings.HasPrefix(version, "v") {
		version = "v" + Version
	}

	return version + "-" + GitCommit
}

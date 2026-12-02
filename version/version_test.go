package version

import (
	"runtime/debug"
	"testing"
)

func buildInfo(mainVersion, revision string) *debug.BuildInfo {
	info := &debug.BuildInfo{Main: debug.Module{Path: "gitlab.com/scpcorp/xns-cli", Version: mainVersion}}
	if revision != "" {
		info.Settings = []debug.BuildSetting{
			{Key: "vcs", Value: "git"},
			{Key: "vcs.revision", Value: revision},
		}
	}
	return info
}

func TestFromBuildInfo(t *testing.T) {
	const rev = "0123456789abcdef0123456789abcdef01234567"
	cases := []struct {
		name        string
		version     string
		commit      string
		info        *debug.BuildInfo
		wantVersion string
		wantCommit  string
	}{
		{"go install of a tag", defaultVersion, defaultGitCommit, buildInfo("v0.3.0", ""), "v0.3.0", defaultGitCommit},
		{"local build with vcs data", defaultVersion, defaultGitCommit, buildInfo("(devel)", rev), defaultVersion, "0123456"},
		{"module version and revision", defaultVersion, defaultGitCommit, buildInfo("v0.3.1-0.20261201000000-0123456789ab", rev), "v0.3.1-0.20261201000000-0123456789ab", "0123456"},
		{"empty module version", defaultVersion, defaultGitCommit, buildInfo("", ""), defaultVersion, defaultGitCommit},
		{"short revision kept whole", defaultVersion, defaultGitCommit, buildInfo("(devel)", "abc"), defaultVersion, "abc"},
		{"ldflags win", "v1.2.3", "fedcba9", buildInfo("v0.3.0", rev), "v1.2.3", "fedcba9"},
		{"ldflags version only", "v1.2.3", defaultGitCommit, buildInfo("v0.3.0", rev), "v1.2.3", "0123456"},
		{"no build info", defaultVersion, defaultGitCommit, nil, defaultVersion, defaultGitCommit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotVersion, gotCommit := fromBuildInfo(tc.version, tc.commit, tc.info)
			if gotVersion != tc.wantVersion || gotCommit != tc.wantCommit {
				t.Errorf("got (%q, %q), want (%q, %q)", gotVersion, gotCommit, tc.wantVersion, tc.wantCommit)
			}
		})
	}
}

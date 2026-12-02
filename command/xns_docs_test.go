package command

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// optionName matches a whole command-line option name, so an old secret
// option inside its -stdin switch is not counted.
var optionName = regexp.MustCompile(`--[a-z][a-z-]*`)

func TestReadmeSignInShowsNoSecretOptions(t *testing.T) {
	data, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(data)
	old := map[string]bool{"--secret-key": true, "--secret-key-id": true, "--muse-token": true, "--token": true, "--password": true}

	for i, line := range strings.Split(readme, "\n") {
		for _, opt := range optionName.FindAllString(line, -1) {
			if old[opt] {
				t.Errorf("README line %d names %s: %q", i+1, opt, line)
			}
		}
		if strings.Contains(line, "admin API") {
			t.Errorf("README line %d names the admin API: %q", i+1, line)
		}
	}
	for _, want := range []string{"--secret-key-stdin", "AWS_SECRET_ACCESS_KEY", "--password-stdin", "XNS_PASSWORD"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README does not name %s", want)
		}
	}
	checkPipedExamples(t, "README", readme)

	start := strings.Index(readme, "### 1. Configure credentials")
	end := strings.Index(readme, "### 2. ")
	if start < 0 || end < start {
		t.Fatal("Quick Start step 1 not found")
	}
	step1 := strings.Join(strings.Fields(readme[start:end]), " ")
	for _, want := range []string{"Identity & Access", "Users", "Create User", "AWS_ACCESS_KEY_ID"} {
		if !strings.Contains(step1, want) {
			t.Errorf("Quick Start step 1 does not name %q", want)
		}
	}
	// Storage commands skip the saved profile when AWS_ACCESS_KEY_ID alone
	// is set, unless --profile or --credentials-file is given.
	if !strings.Contains(step1, "skip the saved profile (and its endpoint) when `AWS_ACCESS_KEY_ID` is set, unless `--profile` or `--credentials-file` is given") {
		t.Error("Quick Start step 1 does not give the AWS_ACCESS_KEY_ID note as storage commands apply it")
	}
}

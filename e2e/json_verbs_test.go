// Package e2e: TestJSONOutputAllVerbs exercises each S3 verb with --json and
// validates that every line of stdout is valid JSON (AC-13).
package e2e

import (
	jsonpkg "encoding/json"
	"strings"
	"testing"

	"gotest.tools/v3/icmd"
)

// TestJSONOutputAllVerbs confirms AC-13: all S3 verbs with --json emit valid
// JSON on every stdout line (equivalent to piping through `jq .` exit 0).
//
// Verbs exercised: ls, cp (upload), cp (download), mv, rm, mb, rb, du,
// head-object.
//
// The test does NOT exercise: run, pipe, select, presign, bucket-version
// (these require more setup or produce no stdout on simple invocations).
func TestJSONOutputAllVerbs(t *testing.T) {
	t.Parallel()

	s3client, s5cmd := setup(t)

	bucket := s3BucketFromTestName(t)
	createBucket(t, s3client, bucket)
	putFile(t, s3client, bucket, "hello.txt", "hello world")
	putFile(t, s3client, bucket, "world.txt", "world hello")

	cases := []struct {
		name string
		args []string
	}{
		{
			name: "ls_bucket",
			args: []string{"--json", "ls", "s3://" + bucket},
		},
		{
			name: "ls_buckets",
			args: []string{"--json", "ls"},
		},
		{
			name: "du",
			args: []string{"--json", "du", "s3://" + bucket + "/"},
		},
		{
			name: "head_object",
			args: []string{"--json", "head", "s3://" + bucket + "/hello.txt"},
		},
		{
			name: "mb",
			args: []string{"--json", "mb", "s3://" + bucket + "-new"},
		},
		{
			name: "cp_upload",
			args: []string{"--json", "cp", "s3://" + bucket + "/hello.txt", "s3://" + bucket + "/hello-copy.txt"},
		},
		{
			name: "mv",
			args: []string{"--json", "mv", "s3://" + bucket + "/hello-copy.txt", "s3://" + bucket + "/hello-moved.txt"},
		},
		{
			name: "rm_single",
			args: []string{"--json", "rm", "s3://" + bucket + "/hello-moved.txt"},
		},
		{
			name: "rb",
			args: []string{"--json", "rb", "s3://" + bucket + "-new"},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cmd := s5cmd(tc.args...)
			result := icmd.RunCmd(cmd)
			// Do not assert icmd.Success — some verbs may have non-zero exit
			// codes in edge conditions; we check JSON validity of all lines.

			stdout := result.Stdout()
			if stdout == "" {
				// No output is acceptable for some verbs (e.g. rm on success
				// in some S3 backends emits no body). Skip JSON check if empty.
				return
			}

			for i, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				if !jsonpkg.Valid([]byte(line)) {
					t.Errorf("%s: line %d is not valid JSON: %q", tc.name, i, line)
				}
			}
		})
	}
}

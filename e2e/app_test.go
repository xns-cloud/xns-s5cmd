package e2e

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"gitlab.com/scpcorp/xns-s5cmd/command"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/icmd"
)

func TestAppRetryCount(t *testing.T) {
	t.Parallel()

	testcases := []struct {
		name             string
		retry            int
		expectedError    error
		expectedExitCode int
	}{
		{
			name:             "retry_count_negative",
			retry:            -1,
			expectedError:    fmt.Errorf(`ERROR retry count cannot be a negative value`),
			expectedExitCode: 1,
		},
		{
			name:             "retry_count_zero",
			retry:            0,
			expectedError:    nil,
			expectedExitCode: 0,
		},
		{
			name:             "retry_count_positive",
			retry:            20,
			expectedError:    nil,
			expectedExitCode: 0,
		},
	}

	for _, tc := range testcases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, s5cmd := setup(t)

			cmd := s5cmd("-r", strconv.Itoa(tc.retry))
			result := icmd.RunCmd(cmd)

			result.Assert(t, icmd.Expected{ExitCode: tc.expectedExitCode})

			if tc.expectedError == nil {
				if result.Stderr() != "" {
					t.Fatalf("expected no error, got: %q", result.Stderr())
				}
				return
			}

			if result.Stderr() == "" {
				t.Fatalf("expected error %q, got none", tc.expectedError)
			}
			assertLines(t, result.Stderr(), map[int]compareFunc{
				0: equals("%v", tc.expectedError),
			})
		})
	}
}

// Checks if the stats are written in necessary conditions.
// 1. Print with every log level when there is an operation
// 2. Do not print when used with help & version commands.
func TestAppDashStat(t *testing.T) {
	t.Parallel()

	const (
		fileContent             = "this is a file content"
		src                     = "file1.txt"
		expectedOutputIfPrinted = "Operation\tTotal\tError\tSuccess\t"
	)

	var testcases = []struct {
		command         string
		isPrintExpected bool
	}{
		{
			command:         fmt.Sprintf("--stat --log %v ls", "trace"),
			isPrintExpected: true,
		},
		{
			command:         fmt.Sprintf("--stat --log %v ls", "debug"),
			isPrintExpected: true,
		},
		{
			command:         fmt.Sprintf("--stat --log %v ls", "info"),
			isPrintExpected: true,
		},
		{
			command:         fmt.Sprintf("--stat --log %v ls", "error"),
			isPrintExpected: true,
		},
		// if level is an empty string, it ignores log levels and uses default.
		{
			command:         "--stat help",
			isPrintExpected: false,
		},
		{
			command:         "--stat version",
			isPrintExpected: false,
		},
	}
	for _, tc := range testcases {
		tc := tc
		t.Run(tc.command, func(t *testing.T) {
			t.Parallel()
			s3client, s5cmd := setup(t)

			bucket := s3BucketFromTestName(t)

			createBucket(t, s3client, bucket)
			putFile(t, s3client, bucket, src, fileContent)

			cmd := s5cmd(strings.Fields(tc.command)...)

			result := icmd.RunCmd(cmd)

			result.Assert(t, icmd.Success)
			out := result.Stdout()
			assert.Assert(t, tc.isPrintExpected == strings.Contains(out, expectedOutputIfPrinted))
		})
	}
}

func TestAppProxy(t *testing.T) {
	if os.Getenv("XNS_TEST_PROXY") != "1" {
		t.Skip("skipping proxy test: set XNS_TEST_PROXY=1 to run")
	}
	testcases := []struct {
		name string
		flag string
	}{
		{
			name: "without no-verify-ssl flag",
			flag: "",
		},
		{
			name: "with no-verify-ssl flag",
			flag: "--no-verify-ssl",
		},
	}
	for _, tc := range testcases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			const expectedReqs = 1

			proxy := httpProxy{}
			pxyURL := setupProxy(t, &proxy)

			// set endpoint scheme to 'http'
			if os.Getenv(s5cmdTestEndpointEnv) != "" {
				origEndpoint := os.Getenv(s5cmdTestEndpointEnv)
				endpoint, err := url.Parse(origEndpoint)
				if err != nil {
					t.Fatal(err)
				}
				endpoint.Scheme = "http"
				os.Setenv(s5cmdTestEndpointEnv, endpoint.String())

				defer func() {
					os.Setenv(s5cmdTestEndpointEnv, origEndpoint)
				}()
			}

			os.Setenv("http_proxy", pxyURL)

			_, s5cmd := setup(t, withProxy())

			var cmd icmd.Cmd
			if tc.flag != "" {
				cmd = s5cmd(tc.flag, "ls")
			} else {
				cmd = s5cmd("ls")
			}

			result := icmd.RunCmd(cmd)

			result.Assert(t, icmd.Success)
			assert.Assert(t, proxy.isSuccessful(expectedReqs))
		})
	}
}

func TestAppUnknownCommand(t *testing.T) {
	t.Parallel()

	_, s5cmd := setup(t)

	cmd := s5cmd("unknown-command")
	result := icmd.RunCmd(cmd)

	result.Assert(t, icmd.Expected{ExitCode: 1})

	assertLines(t, result.Stderr(), map[int]compareFunc{
		0: equals(`ERROR "unknown-command": command not found`),
	})
}

func TestAppSelectRemoved(t *testing.T) {
	t.Parallel()

	_, s5cmd := setup(t)

	cmd := s5cmd("select")
	result := icmd.RunCmd(cmd)

	result.Assert(t, icmd.Expected{ExitCode: 1})

	assertLines(t, result.Stdout(), map[int]compareFunc{})
	assertLines(t, result.Stderr(), map[int]compareFunc{
		0: equals(`ERROR "select": XNS storage does not support S3 Select.`),
	})
}

func TestAppSelectRemovedEveryForm(t *testing.T) {
	t.Parallel()

	testcases := []struct {
		name     string
		args     []string
		expected string
	}{
		{
			name:     "json with options and arguments",
			args:     []string{"--json", "select", "csv", "--query", "x", "s3://b/k"},
			expected: `{"command":"select","error":"XNS storage does not support S3 Select."}`,
		},
		{
			name:     "help",
			args:     []string{"select", "--help"},
			expected: `ERROR "select": XNS storage does not support S3 Select.`,
		},
		{
			name:     "help command",
			args:     []string{"help", "select"},
			expected: `ERROR "select": XNS storage does not support S3 Select.`,
		},
	}

	for _, tc := range testcases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			counter := newRequestCounter(t)
			_, s5cmd := setup(t, withEndpointURL(counter.URL))

			result := icmd.RunCmd(s5cmd(tc.args...))

			result.Assert(t, icmd.Expected{ExitCode: 1})

			assertLines(t, result.Stdout(), map[int]compareFunc{})
			assertLines(t, result.Stderr(), map[int]compareFunc{
				0: equals(tc.expected),
			})
			assert.Equal(t, counter.count(), int64(0))
		})
	}
}

func TestAppHelpUnknownCommand(t *testing.T) {
	t.Parallel()

	_, s5cmd := setup(t)

	result := icmd.RunCmd(s5cmd("help", "nosuch"))

	result.Assert(t, icmd.Expected{ExitCode: 1})
	assertLines(t, result.Stdout(), map[int]compareFunc{})
	assertLines(t, result.Stderr(), map[int]compareFunc{
		0: equals(`ERROR "nosuch": command not found`),
	})
}

func TestAppHelp(t *testing.T) {
	t.Parallel()

	_, s5cmd := setup(t)

	// without any specific command
	cmd := s5cmd("--help")
	result := icmd.RunCmd(cmd)

	result.Assert(t, icmd.Success)

	// with commands
	for _, command := range command.Commands() {
		cmd := s5cmd(command.Name, "--help")
		result = icmd.RunCmd(cmd)

		result.Assert(t, icmd.Success)
	}
}

func TestAppHelpListsKeptCommandsAndOptions(t *testing.T) {
	t.Parallel()

	_, s5cmd := setup(t)

	result := icmd.RunCmd(s5cmd("--help"))
	result.Assert(t, icmd.Success)

	// the command list runs from "COMMANDS:" to the next blank line; the
	// built-in help command is the last entry
	var listed []string
	inCommands := false
	for _, line := range strings.Split(result.Stdout(), "\n") {
		if strings.TrimSpace(line) == "COMMANDS:" {
			inCommands = true
			continue
		}
		if !inCommands {
			continue
		}
		if strings.TrimSpace(line) == "" {
			break
		}
		name := strings.Fields(line)[0]
		if name == "help," {
			continue
		}
		listed = append(listed, name)
	}

	expectedCommands := []string{
		"register", "auth", "mcp", "ls", "cp", "rm", "mv", "mb", "rb", "du",
		"cat", "pipe", "run", "sync", "version", "bucket-version", "presign", "head",
	}
	assert.DeepEqual(t, listed, expectedCommands)

	removedOptions := []string{
		"--request-payer", "--storage-class", "--sse-kms-key-id",
		"--force-glacier-transfer", "--ignore-glacier-warnings",
		"--source-region", "--destination-region",
	}

	const sseUsage = "--sse value server-side encryption for uploaded objects; the only value is AES256"

	helps := map[string]string{"": result.Stdout()}
	for _, command := range []string{"cp", "pipe"} {
		result := icmd.RunCmd(s5cmd(command, "--help"))
		result.Assert(t, icmd.Success)
		helps[command] = result.Stdout()

		collapsed := strings.Join(strings.Fields(result.Stdout()), " ")
		assert.Assert(t, strings.Contains(collapsed, sseUsage), "%v --help has no line %q", command, sseUsage)
	}

	for command, help := range helps {
		for _, option := range removedOptions {
			assert.Assert(t, !strings.Contains(help, option), "%q help names removed option %v", command, option)
		}
	}
}

func TestUsageError(t *testing.T) {
	t.Parallel()

	_, s5cmd := setup(t)

	cmd := s5cmd("--recursive", "ls")
	result := icmd.RunCmd(cmd)

	result.Assert(t, icmd.Expected{ExitCode: 1})

	assertLines(t, result.Stdout(), map[int]compareFunc{})
	assertLines(t, result.Stderr(), map[int]compareFunc{
		0: equals("Incorrect Usage: flag provided but not defined: -recursive"),
		1: equals("See 'xns --help' for usage"),
	})
}

func TestAppRemovedGlobalOptionIsUnknown(t *testing.T) {
	t.Parallel()

	counter := newRequestCounter(t)
	_, s5cmd := setup(t, withEndpointURL(counter.URL))

	result := icmd.RunCmd(s5cmd("--request-payer", "requester", "ls"))

	result.Assert(t, icmd.Expected{ExitCode: 1})

	assertLines(t, result.Stdout(), map[int]compareFunc{})
	assertLines(t, result.Stderr(), map[int]compareFunc{
		0: equals("Incorrect Usage: flag provided but not defined: -request-payer"),
		1: equals("See 'xns --help' for usage"),
	})
	assert.Equal(t, counter.count(), int64(0))
}

func TestInvalidLoglevel(t *testing.T) {
	t.Parallel()

	_, s5cmd := setup(t)

	cmd := s5cmd("--log", "notexist", "ls")
	result := icmd.RunCmd(cmd)

	result.Assert(t, icmd.Expected{ExitCode: 1})

	assertLines(t, result.Stderr(), map[int]compareFunc{
		0: equals(`Incorrect Usage: invalid value "notexist" for flag -log: allowed values: [trace, debug, info, error]`),
		1: equals("See 'xns --help' for usage"),
	})
}

func TestAppEndpointShouldHaveScheme(t *testing.T) {
	t.Parallel()

	testcases := []struct {
		name             string
		endpointURL      string
		expectedError    error
		expectedExitCode int
	}{
		{
			name:             "endpoint_with_http_scheme",
			endpointURL:      "http://storage.googleapis.com",
			expectedError:    nil,
			expectedExitCode: 0,
		},
		{
			name:             "endpoint_with_https_scheme",
			endpointURL:      "https://storage.googleapis.com",
			expectedError:    nil,
			expectedExitCode: 0,
		},
		{
			name:             "endpoint_with_no_scheme",
			endpointURL:      "storage.googleapis.com",
			expectedError:    fmt.Errorf(`ERROR bad value for --endpoint-url storage.googleapis.com: scheme is missing. Must be of the form http://<hostname>/ or https://<hostname>/`),
			expectedExitCode: 1,
		},
	}

	for _, tc := range testcases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, s5cmd := setup(t)

			cmd := s5cmd("--endpoint-url", tc.endpointURL)
			result := icmd.RunCmd(cmd)

			result.Assert(t, icmd.Expected{ExitCode: tc.expectedExitCode})

			if tc.expectedError == nil && result.Stderr() == "" {
				return
			}

			assertLines(t, result.Stderr(), map[int]compareFunc{
				0: equals("%v", tc.expectedError),
			})

		})
	}
}

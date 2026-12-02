package e2e

import (
	"testing"

	"gotest.tools/v3/icmd"
)

func TestVersion(t *testing.T) {
	t.Parallel()

	_, s5cmd := setup(t)

	cmd := s5cmd("version")
	result := icmd.RunCmd(cmd)

	// make sure that version subcommand works as expected:
	// (a bare version command must exit 0)
	result.Assert(t, icmd.Success)
}

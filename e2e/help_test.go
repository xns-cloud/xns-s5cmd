package e2e

import (
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/icmd"

	"gitlab.com/scpcorp/xns-cli/command"
)

func TestHelpIsOurs(t *testing.T) {
	t.Parallel()

	_, xns := setup(t)

	t.Run("first line", func(t *testing.T) {
		result := icmd.RunCmd(xns("--help"))
		result.Assert(t, icmd.Success)

		var usage string
		lines := strings.Split(result.Stdout(), "\n")
		for i, line := range lines {
			if strings.TrimSpace(line) == "NAME:" && i+1 < len(lines) {
				usage = strings.TrimSpace(lines[i+1])
				break
			}
		}
		assert.Equal(t, usage, "xns - the command-line tool for XNS storage")
	})

	t.Run("no other tool or removed option", func(t *testing.T) {
		helps := [][]string{{"--help"}}
		for _, c := range command.Commands() {
			helps = append(helps, []string{c.Name, "--help"})
			for _, sub := range c.Subcommands {
				helps = append(helps, []string{c.Name, sub.Name, "--help"})
			}
		}

		banned := []string{"s5cmd", "kms", "glacier", "request-payer"}
		for _, args := range helps {
			result := icmd.RunCmd(xns(args...))
			result.Assert(t, icmd.Success)

			text := strings.ToLower(result.Stdout() + result.Stderr())
			for _, word := range banned {
				assert.Assert(t, !strings.Contains(text, word),
					"%q help names %q:\n%s", strings.Join(args, " "), word, result.Stdout())
			}
		}
	})
}

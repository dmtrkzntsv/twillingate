// Command analytics is the single binary for the ultra-lite analytics
// system: `serve` (ingestion server), `migrate`, `keygen`, and `version`.
package main

import (
	"fmt"
	"io"
	"os"

	internalversion "github.com/dmtrkzntsv/twillingate/internal/shared/version"
)

var version = internalversion.Version

const usage = "usage: twillingate <serve|migrate|keygen|project|key|form|monitor|version> [flags]"

var commands = map[string]func(args []string, stdout io.Writer) int{}

func init() {
	commands["version"] = func(_ []string, stdout io.Writer) int {
		fmt.Fprintf(stdout, "twillingate %s\n", version)
		return 0
	}
}

func run(args []string, stdout io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stdout, usage)
		return 2
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stdout, "unknown command %q\n%s\n", args[0], usage)
		return 2
	}
	return cmd(args[1:], stdout)
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout))
}

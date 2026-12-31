package main

import (
	"os"

	"github.com/legrch/farol/apps/engine/boot"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run builds the application and runs it over the process's own arguments and
// streams. An application that cannot be built names the cause and ends with 1.
func run(args []string, in, out, diagnostics *os.File) int {
	app, err := boot.New()
	if err != nil {
		diagnostics.WriteString(err.Error() + "\n")
		return 1
	}
	return app.Run(args, in, out, diagnostics)
}

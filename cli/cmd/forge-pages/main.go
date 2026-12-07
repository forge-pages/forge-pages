// Command forge-pages is the forge-pages CLI for CI jobs and people. It behaves the same under any
// argv[0] (forge-pages, `git pages`, fp). The server is a separate binary, forge-pages-server.
package main

import (
	"os"

	"github.com/forge-pages/forge-pages/cli"
)

func main() { os.Exit(cli.Execute(os.Args[1:])) }

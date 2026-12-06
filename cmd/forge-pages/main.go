// Command forge-pages is the single forge-pages binary: the server (`forge-pages server`) and the CLI for
// CI and humans. It behaves the same under any argv[0] (forge-pages, `git pages`, fp).
package main

import (
	"os"

	"github.com/forge-pages/forge-pages/internal/cli"
)

func main() { os.Exit(cli.Execute(os.Args[1:])) }

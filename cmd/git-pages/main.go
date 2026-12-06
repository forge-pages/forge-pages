// Command git-pages is the single git-pages binary: the server (`git-pages server`) and the CLI for
// CI and humans. It behaves the same under any argv[0] (git-pages, `git pages`, gp).
package main

import (
	"os"

	"github.com/git-pages/git-pages/internal/cli"
)

func main() { os.Exit(cli.Execute(os.Args[1:])) }

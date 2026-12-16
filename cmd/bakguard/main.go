package main

import (
	"os"

	"github.com/edynasty/bakguard/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}

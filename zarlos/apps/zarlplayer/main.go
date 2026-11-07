package main

import (
	"context"
	"os"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/cli"
)

func main() {
	os.Exit(cli.Run(context.Background(), os.Args[1:]))
}

package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/white-wolf-err/pkgmgr/internal/appmeta"
)

func main() {
	showVersion := flag.Bool("version", false, "Print version information and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(appmeta.FullVersion())
		return
	}

	fmt.Fprintf(os.Stderr, "%s: TUI initialization in progress\n", appmeta.Name)
}

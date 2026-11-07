// Command zarlos is the zarlOS system helper.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		return
	}
	switch os.Args[1] {
	case "version":
		cmdVersion()
	case "fetch":
		os.Exit(cmdFetch(os.Args[2:]))
	case "health":
		os.Exit(cmdHealth())
	case "theme":
		os.Exit(cmdTheme(os.Args[2:]))
	case "palette":
		cmdPalette()
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "%s %s\n\n", danger.On("unknown command:"), text.On(os.Args[1]))
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stdout, "%s %s\n\n", primary.On("zarlOS"), muted.On("v"+osVersion()))
	fmt.Fprintln(os.Stdout, text.On("Usage: zarlos <command>"))
	fmt.Fprintln(os.Stdout)
	fmt.Fprintf(os.Stdout, "  %-9s %s\n", primary.On("version"), text.On("print the zarlOS version"))
	fmt.Fprintf(os.Stdout, "  %-9s %s\n", primary.On("fetch"), text.On("show the centered system fetch (fastfetch)"))
	fmt.Fprintf(os.Stdout, "  %-9s %s\n", primary.On("health"), text.On("check the rice: tools, fonts, services, config"))
	fmt.Fprintf(os.Stdout, "  %-9s %s\n", primary.On("theme"), text.On("re-apply the Night Instrument CLI theme"))
	fmt.Fprintf(os.Stdout, "  %-9s %s\n", primary.On("palette"), text.On("print the 16-color palette"))
}

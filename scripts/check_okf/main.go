package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	root := flag.String("root", "docs/okf", "OKF bundle root directory")
	flag.Parse()
	if flag.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "usage: check_okf [-root DIR] [DIR]")
		os.Exit(2)
	}
	dir := *root
	if flag.NArg() == 1 {
		dir = flag.Arg(0)
	}
	result := ValidateBundle(dir)
	for _, warning := range result.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", warning)
	}
	if len(result.Errors) > 0 {
		for _, err := range result.Errors {
			fmt.Fprintf(os.Stderr, "error: %s\n", err)
		}
		fmt.Fprintf(os.Stderr, "OKF check failed with %d error(s).\n", len(result.Errors))
		os.Exit(1)
	}
	fmt.Printf("OKF check OK (%s, %d files checked).\n", result.Root, result.Files)
}

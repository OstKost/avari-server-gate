package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	root := flag.String("root", ".", "repository root directory")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: check_repo [-root DIR]")
		os.Exit(2)
	}
	result := Validate(*root)
	if len(result.Errors) > 0 {
		for _, message := range result.Errors {
			fmt.Fprintf(os.Stderr, "error: %s\n", message)
		}
		fmt.Fprintf(os.Stderr, "Repository consistency check failed with %d error(s).\n", len(result.Errors))
		os.Exit(1)
	}
	fmt.Printf("Repository consistency OK (version %s, %d migrations checked).\n", result.Version, len(result.Migrations))
}

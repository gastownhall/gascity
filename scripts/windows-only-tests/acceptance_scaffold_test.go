package main

import (
	"fmt"
	"io"
)

// Compile-only scaffold for ga-4cdgrbt6. The builder replaces this file with
// the program's run entry point; it intentionally implements no selection or
// verification behavior, so the acceptance tests report assertion-level REDs.
func run(_ []string, _ io.Writer, stderr io.Writer) int {
	if _, err := fmt.Fprintln(stderr, "Windows-only selector/verifier not implemented (ga-4cdgrbt6)"); err != nil {
		return 2
	}
	return 1
}

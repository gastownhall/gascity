package main

import (
	"io"
	"time"

	"github.com/gastownhall/gascity/internal/fsyncprobe"
)

// Compilation-only no-decision scaffolding for ga-979ytp0s. The builder removes
// this file when adding the real untagged helpers; none of these is a port.
func fsyncStallEnvMS(string, string) string { return "" }

func fsyncStallSkips(string, string, func(string, time.Duration) fsyncprobe.Result, io.Writer) bool {
	return false
}
func recoverDataRoot(string, string, string) string { return "" }
func recoverRetire(string, string, string, string, func(string, time.Duration) fsyncprobe.Result, func(string) (string, bool), func() error, io.Writer) error {
	return nil
}

package main

import (
	"github.com/gastownhall/gascity/internal/config"
)

// stripFlags removes known flag sequences from a tokenized command.
func stripFlags(command string, flags [][]string) string {
	return config.StripFlags(command, flags)
}

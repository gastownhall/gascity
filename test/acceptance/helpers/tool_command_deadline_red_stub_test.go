package acceptancehelpers

import "time"

// RED scaffold (ga-2y7do7uf): it gives tool_command_deadline_test.go the
// symbols it names, with today's behavior, so the package compiles and the
// tests fail on their assertions. The GREEN commit deletes this file and
// defines the real ones in bounded_tool_command.go.

const acceptanceSetupCommandTimeout = acceptanceToolCommandTimeout

func toolCommandTimeout(_ ...string) time.Duration { return acceptanceToolCommandTimeout }

func deadlineKillMessage(_ []string, _, _ time.Duration) string { return "" }

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// bdPinMetadataFiles reads each `--metadata @file` value of a create, new or
// update exactly once, before any gc bd guard reads it, writes the bytes to a
// private copy, and returns argv with that value pointed at the copy, plus a
// cleanup that removes the copies. More than one reader opens such a file
// before bd does: the rig-qualified metadata check on every city, then the
// class judge on a split city, and bd itself last. Without one shared read, a
// pipe operand (`<(...)`, /dev/stdin) is drained by the first reader and every
// later one reads it empty, and a file rewritten between two reads reaches bd
// with only one of them having checked it.
//
// The walk is pflag's own over the pinned bd builds' flags
// (bdflags.FlagTokenWidth), so only a token pflag reads as a --metadata value
// is rewritten; an argv with a flag no pinned build declares is returned
// unchanged, and so is a file gc cannot read (the rig check refuses it). bd
// reads a file only for a value that starts with "@" and reads value[1:]
// verbatim, relative to its working directory, the scope root; the same path
// is read here.
func bdPinMetadataFiles(scopeRoot string, bdArgs []string) ([]string, func(), error) {
	noop := func() {}
	at := bdMetadataFileValueTokens(bdArgs)
	if len(at) == 0 {
		return bdArgs, noop, nil
	}
	out := slices.Clone(bdArgs)
	var removes []func()
	cleanup := func() {
		for _, remove := range removes {
			remove()
		}
	}
	for _, i := range at {
		prefix, value := "", out[i]
		if flag, v, inline := strings.Cut(value, "="); inline && flag == "--metadata" {
			prefix, value = flag+"=", v
		}
		path := strings.TrimPrefix(value, "@")
		if !filepath.IsAbs(path) {
			path = filepath.Join(scopeRoot, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		copyPath, remove, err := bdWriteJudgedCopy(data, path)
		if err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("refusing --metadata %s: gc reads a --metadata file once and hands every check and bd a private copy of it, and could not write that copy (check $TMPDIR): %w", value, err)
		}
		removes = append(removes, remove)
		out[i] = prefix + "@" + copyPath
	}
	if len(removes) == 0 {
		return bdArgs, noop, nil
	}
	return out, cleanup, nil
}

// bdMetadataFileValueTokens returns the indices of the argv tokens that carry a
// `--metadata @file` value of a create, new or update, as pflag reads the argv
// under the pinned bd builds' flags: the token after a separate --metadata, or
// a --metadata=@file token itself. bd's command parses its flags with the
// command word removed, so the walk skips it too: a flag before the verb that
// takes a value takes the token after the verb (-qd create --metadata=@f sets
// -d). It returns nil for any other verb, and for an argv with a flag no
// pinned build declares, whose token widths gc cannot know.
func bdMetadataFileValueTokens(bdArgs []string) []int {
	verb, verbAt := bdMetadataFileVerb(bdArgs)
	if verb == "" {
		return nil
	}
	args := slices.Delete(slices.Clone(bdArgs), verbAt, verbAt+1)
	index := func(i int) int {
		if i >= verbAt {
			return i + 1
		}
		return i
	}
	specs := append(bdflags.CommandFlagSpecs(verb), bdflags.GlobalFlagSpecs()...)
	var at []int
	for i := 0; i < len(args); {
		tok := args[i]
		switch {
		case tok == "--":
			return at
		case len(tok) < 2 || tok[0] != '-':
			i++
		case tok == "--metadata":
			if i+1 < len(args) && strings.HasPrefix(args[i+1], "@") {
				at = append(at, index(i+1))
			}
			i += 2
		case strings.HasPrefix(tok, "--metadata="):
			if strings.HasPrefix(strings.TrimPrefix(tok, "--metadata="), "@") {
				at = append(at, index(i))
			}
			i++
		default:
			w, err := bdflags.FlagTokenWidth(specs, args[i:])
			if err != nil {
				return nil
			}
			i += w
		}
	}
	return at
}

// bdMetadataFileVerb returns the create or update bdArgs runs and the index of
// its command word, or "" and -1: the verb after the known global flags
// (SplitGlobalFlags), or the one cobra's lookup rule finds, a flag gc does not
// know read both ways (bdCobraVerbIndex). bd's command parses a --metadata
// written before the verb as well as after it, so such a value is read once
// and copied too.
func bdMetadataFileVerb(bdArgs []string) (string, int) {
	var candidates []int
	if split, rest := bdflags.SplitGlobalFlags(bdArgs); split != "" {
		candidates = append(candidates, len(bdArgs)-len(rest)-1)
	}
	flags := bdRootFlagsOf(nil)
	for _, unknownTakesNone := range []bool{false, true} {
		if i := bdCobraVerbIndex(bdArgs, flags, unknownTakesNone); i >= 0 {
			candidates = append(candidates, i)
		}
	}
	for _, i := range candidates {
		switch bdArgs[i] {
		case "create", "new":
			return "create", i
		case "update":
			return "update", i
		}
	}
	return "", -1
}

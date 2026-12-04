package main

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// supervisorServiceEnvManaged reports whether gc owns key in a supervisor
// service file's environment: a key the template always writes, an
// allowlisted key, or a provider credential (whatever
// GC_SUPERVISOR_OMIT_PROVIDER_CREDS says). A managed key is a snapshot of the
// env sources: its value comes from them at render time, and it is absent
// when none supplies it. Every other key is operator-owned.
func supervisorServiceEnvManaged(key string) bool {
	return supervisorServiceFixedEnvKeys[key] || supervisorServiceEnvKeys[key] || isProviderCredentialEnv(key)
}

// supervisorServiceEnvCarry is the result of carrying the operator-owned env
// of an installed service file into a fresh render.
type supervisorServiceEnvCarry struct {
	// data is a copy of the render data whose ExtraEnv also holds the
	// carried keys, sorted by name.
	data *supervisorServiceData
	// kept names the installed keys carried with their installed value,
	// sorted.
	kept []string
	// invalid names the installed keys dropped because a service file
	// cannot hold them safely, sorted.
	invalid []string
}

// carryInstalledSupervisorServiceEnv merges the operator-owned keys of
// installed, the environment of the service file being replaced, into a
// copy of data. A key the env sources already supply keeps the live value;
// a managed key is never carried. data itself is not modified.
func carryInstalledSupervisorServiceEnv(data *supervisorServiceData, installed map[string]string) supervisorServiceEnvCarry {
	merged := *data
	merged.ExtraEnv = append([]supervisorServiceEnvVar(nil), data.ExtraEnv...)
	live := make(map[string]bool, len(merged.ExtraEnv))
	for _, env := range merged.ExtraEnv {
		live[env.Name] = true
	}
	var kept, invalid []string
	for key, value := range installed {
		if !supervisorServiceEnvNameRE.MatchString(key) {
			invalid = append(invalid, key)
			continue
		}
		if supervisorServiceEnvManaged(key) || live[key] {
			continue
		}
		merged.ExtraEnv = append(merged.ExtraEnv, supervisorServiceEnvVar{Name: key, Value: value})
		kept = append(kept, key)
	}
	sortSupervisorServiceEnv(merged.ExtraEnv)
	sort.Strings(kept)
	sort.Strings(invalid)
	return supervisorServiceEnvCarry{data: &merged, kept: kept, invalid: invalid}
}

// sortSupervisorServiceEnv orders env by name so renders are deterministic.
func sortSupervisorServiceEnv(env []supervisorServiceEnvVar) {
	sort.SliceStable(env, func(i, j int) bool { return env[i].Name < env[j].Name })
}

// warnSupervisorServiceEnvInvalid names, on stderr, the installed env keys
// the regenerated service file of kind ("plist" or "unit") at path drops
// because their names cannot be rendered safely.
func warnSupervisorServiceEnvInvalid(stderr io.Writer, kind, path string, invalid []string) {
	if len(invalid) == 0 {
		return
	}
	fmt.Fprintf(stderr, "gc supervisor install: warning: dropping env from existing %s %q whose names are not valid environment variable names: %s\n", kind, path, strings.Join(invalid, ", ")) //nolint:errcheck // best-effort stderr
}

// supervisorServiceEnvChange names, by key only, how a rewrite changes the
// environment of an existing service file.
type supervisorServiceEnvChange struct {
	added   []string
	changed []string
	kept    []string
	removed []string
}

// diffSupervisorServiceEnv compares installed, the environment of the
// service file being replaced, with rendered, the environment of its
// replacement. carry supplies the kept keys and the invalid keys already
// warned about, which are not reported as removed.
func diffSupervisorServiceEnv(installed, rendered map[string]string, carry supervisorServiceEnvCarry) supervisorServiceEnvChange {
	invalid := make(map[string]bool, len(carry.invalid))
	for _, key := range carry.invalid {
		invalid[key] = true
	}
	change := supervisorServiceEnvChange{kept: append([]string(nil), carry.kept...)}
	for key, value := range rendered {
		old, ok := installed[key]
		switch {
		case !ok:
			change.added = append(change.added, key)
		case old != value:
			change.changed = append(change.changed, key)
		}
	}
	for key := range installed {
		if _, ok := rendered[key]; !ok && !invalid[key] {
			change.removed = append(change.removed, key)
		}
	}
	sort.Strings(change.added)
	sort.Strings(change.changed)
	sort.Strings(change.removed)
	return change
}

// reportSupervisorServiceRewrite tells the operator on stderr that the
// existing service file at path is being replaced and what then happens to
// the supervisor (action, e.g. "restarting the supervisor"), and names the
// environment keys the rewrite adds, changes, keeps and removes. It never
// prints a value: the environment holds credentials. stderr is the channel
// because JSON-mode callers buffer or discard stdout.
func reportSupervisorServiceRewrite(stderr io.Writer, path, action string, change supervisorServiceEnvChange) {
	const prefix = "gc supervisor install: "
	fmt.Fprintf(stderr, "%supdating existing service file %s and %s\n", prefix, path, action) //nolint:errcheck // best-effort stderr
	for _, line := range []struct {
		label string
		keys  []string
	}{
		{"env added", change.added},
		{"env changed", change.changed},
		{"env kept from the existing file (not managed by gc)", change.kept},
	} {
		if len(line.keys) > 0 {
			fmt.Fprintf(stderr, "%s%s: %s\n", prefix, line.label, strings.Join(line.keys, ", ")) //nolint:errcheck // best-effort stderr
		}
	}
	if len(change.removed) > 0 {
		fmt.Fprintf(stderr, "%senv removed (managed by gc, no source supplies it): %s; to keep a key, export it before running gc or put it in %s\n", //nolint:errcheck // best-effort stderr
			prefix, strings.Join(change.removed, ", "), supervisorSecretsEnvFilePath())
	}
}

// warnSupervisorServiceEnvNotKept warns on stderr that a forced install
// overwrites the service file of kind ("plist" or "unit") at path without
// keeping its environment, which readErr says could not be read.
func warnSupervisorServiceEnvNotKept(stderr io.Writer, kind, path string, readErr error) {
	fmt.Fprintf(stderr, "gc supervisor install: warning: --force: overwriting existing %s %s; its environment was not kept because it cannot be read: %v\n", kind, path, readErr) //nolint:errcheck // best-effort stderr
}

// systemdUnitEnvironment is the environment the Environment= lines of the
// [Service] section of the unit data assign. Each line holds whitespace
// separated assignments, quoted the way systemd unquotes them: double quotes
// with backslash escapes (gc writes NAME="<Go-quoted value>"), single quotes,
// and whole-word quoting ("KEY=VALUE"). A later assignment of a key wins, and
// an empty Environment= resets the list, as in systemd. Specifiers such as %h
// are kept verbatim. An unbalanced quote, a bad escape or a word without "="
// is an error.
func systemdUnitEnvironment(data []byte) (map[string]string, error) {
	env := make(map[string]string)
	section := ""
	for lineNo, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		if section != "[Service]" {
			continue
		}
		directive, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(directive) != "Environment" {
			continue
		}
		value = strings.TrimSpace(value)
		if value == "" {
			env = make(map[string]string)
			continue
		}
		words, err := splitSystemdWords(value)
		if err != nil {
			return nil, fmt.Errorf("line %d: Environment=: %w", lineNo+1, err)
		}
		for i, word := range words {
			key, val, ok := strings.Cut(word, "=")
			if !ok || key == "" {
				return nil, fmt.Errorf("line %d: Environment= assignment %d has no KEY=", lineNo+1, i+1)
			}
			env[key] = val
		}
	}
	return env, nil
}

// splitSystemdWords splits s into words the way systemd splits a unit
// setting with quote removal and C-style unescaping.
func splitSystemdWords(s string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	for i := 0; i < len(s); {
		switch c := s[i]; c {
		case ' ', '\t':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
			i++
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, errors.New("unbalanced single quote")
			}
			word.WriteString(s[i+1 : i+1+end])
			inWord = true
			i += end + 2
		case '"':
			i++
			closed := false
			for i < len(s) && !closed {
				switch s[i] {
				case '"':
					closed = true
					i++
				case '\\':
					n, err := unescapeSystemdChar(s[i:], &word)
					if err != nil {
						return nil, err
					}
					i += n
				default:
					word.WriteByte(s[i])
					i++
				}
			}
			if !closed {
				return nil, errors.New("unbalanced double quote")
			}
			inWord = true
		case '\\':
			n, err := unescapeSystemdChar(s[i:], &word)
			if err != nil {
				return nil, err
			}
			inWord = true
			i += n
		default:
			word.WriteByte(c)
			inWord = true
			i++
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}

// unescapeSystemdChar decodes the backslash escape at the start of s into
// word and returns the number of bytes it consumed.
func unescapeSystemdChar(s string, word *strings.Builder) (int, error) {
	if len(s) < 2 {
		return 0, errors.New("trailing backslash")
	}
	switch s[1] {
	case '"', '\'', '\\':
		word.WriteByte(s[1])
		return 2, nil
	case 's':
		word.WriteByte(' ')
		return 2, nil
	}
	value, multibyte, tail, err := strconv.UnquoteChar(s, '"')
	if err != nil {
		return 0, fmt.Errorf("invalid escape %q: %w", s[:2], err)
	}
	if multibyte {
		word.WriteRune(value)
	} else {
		word.WriteByte(byte(value))
	}
	return len(s) - len(tail), nil
}

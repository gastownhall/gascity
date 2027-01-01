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

// supervisorInstallExitEnvUnreadable is the status a supervisor install
// returns when it refuses to overwrite an existing service file whose
// environment it cannot read. ensureSupervisorRunning does not answer it by
// starting a supervisor outside the service, which would run without that
// environment.
const supervisorInstallExitEnvUnreadable = 2

// supervisorServiceEnvFormat is how an install reads the environment of one
// kind of service file.
type supervisorServiceEnvFormat struct {
	// kind names the file in messages: "plist" or "unit".
	kind string
	// read returns the environment that data assigns, and describes by
	// position only each assignment in data that the service manager
	// ignores.
	read func(data []byte) (env map[string]string, ignored []string, err error)
	// remedy tells the operator how to make the unreadable file at path
	// readable.
	remedy func(path string) string
}

// supervisorLaunchdServiceEnv reads the EnvironmentVariables of a launchd
// plist.
var supervisorLaunchdServiceEnv = supervisorServiceEnvFormat{
	kind: "plist",
	read: func(data []byte) (map[string]string, []string, error) {
		env, err := launchdPlistEnvironment(data)
		return env, nil, err
	},
	remedy: func(path string) string {
		return fmt.Sprintf("Convert it to an XML plist with 'plutil -convert xml1 %s' and rerun", path)
	},
}

// supervisorSystemdServiceEnv reads the Environment= settings of a systemd
// unit.
var supervisorSystemdServiceEnv = supervisorServiceEnvFormat{
	kind:   "unit",
	read:   systemdUnitEnvironment,
	remedy: func(string) string { return "Fix the line it names and rerun" },
}

// supervisorServiceEnvRewrite is the environment side of an install that
// regenerates the service file at path: what the file it replaces assigns,
// and the render data that keeps the operator-owned part of it.
type supervisorServiceEnvRewrite struct {
	format   supervisorServiceEnvFormat
	path     string
	existing []byte
	// read reports whether installed and ignored were read from existing.
	read      bool
	installed map[string]string
	ignored   []string
	carry     supervisorServiceEnvCarry
}

// newSupervisorServiceEnvRewrite reads the environment of existing, the
// service file of format at path an install replaces (hadCurrent false:
// there is none), and carries its operator-owned keys into a copy of data.
// A file whose environment cannot be read refuses the install, reported as
// false after the refusal and its remedy are on stderr, unless --force
// overwrites it without keeping that environment.
func newSupervisorServiceEnvRewrite(format supervisorServiceEnvFormat, path string, existing []byte, hadCurrent bool, data *supervisorServiceData, stderr io.Writer) (*supervisorServiceEnvRewrite, bool) {
	rewrite := &supervisorServiceEnvRewrite{format: format, path: path, existing: existing}
	if hadCurrent {
		installed, ignored, err := format.read(existing)
		switch {
		case err == nil:
			rewrite.read, rewrite.installed, rewrite.ignored = true, installed, ignored
		case !supervisorInstallForce:
			fmt.Fprintf(stderr, "gc supervisor install: cannot read the environment of existing %s %s: %v; refusing to overwrite it and lose that environment. %s, or run 'gc supervisor install --force' to overwrite it without keeping its environment.\n", format.kind, path, err, format.remedy(path)) //nolint:errcheck // best-effort stderr
			return nil, false
		default:
			warnSupervisorServiceEnvNotKept(stderr, format.kind, path, err)
		}
	}
	rewrite.carry = carryInstalledSupervisorServiceEnv(data, rewrite.installed)
	return rewrite, true
}

// warnDropped names on stderr what the rewrite drops from the file it
// replaces: keys whose names cannot be rendered safely, and assignments the
// service manager ignores, by position only.
func (r *supervisorServiceEnvRewrite) warnDropped(stderr io.Writer) {
	warnSupervisorServiceEnvInvalid(stderr, r.format.kind, r.path, r.carry.invalid)
	if len(r.ignored) > 0 {
		fmt.Fprintf(stderr, "gc supervisor install: warning: dropping assignments from existing %s %q that the service manager ignores, so the supervisor never had them: %s\n", r.format.kind, r.path, strings.Join(r.ignored, "; ")) //nolint:errcheck // best-effort stderr
	}
}

// report tells the operator on stderr how replacing the file with content
// changes its environment, and what then happens to the supervisor (action).
// It reports nothing for a new file, a file whose environment was not read,
// or unchanged content. Like the file it replaces, content is compared by
// the environment its service manager applies.
func (r *supervisorServiceEnvRewrite) report(stderr io.Writer, action, content string) error {
	if !r.read || string(r.existing) == content {
		return nil
	}
	rendered, _, err := r.format.read([]byte(content))
	if err != nil {
		return fmt.Errorf("reading rendered %s environment: %w", r.format.kind, err)
	}
	reportSupervisorServiceRewrite(stderr, r.path, action, diffSupervisorServiceEnv(r.installed, rendered, r.carry))
	return nil
}

// supervisorSystemdRewriteAction is what a systemd install that rewrites the
// unit then does to the supervisor, active saying whether the service runs.
func supervisorSystemdRewriteAction(active bool) string {
	if active {
		return "warm-refreshing (restarting) the supervisor"
	}
	return "starting the supervisor"
}

// systemdWhitespace is the whitespace systemd trims from unit lines and
// separates the words of a setting with (WHITESPACE in its string-util.h).
const systemdWhitespace = " \t\n\r"

// systemdUnitLine is a logical line of a unit file, numbered by the physical
// line it starts on.
type systemdUnitLine struct {
	number int
	text   string
}

// systemdUnitLines splits unit data into logical lines the way systemd reads
// a unit file (systemd.syntax(7)): a line whose first non-blank character is
// '#' or ';' is a comment and is skipped, also inside a continued line, and a
// line ending in a backslash that is not itself escaped continues on the next
// line, the backslash replaced by a space.
func systemdUnitLines(data []byte) []systemdUnitLine {
	var lines []systemdUnitLine
	var text strings.Builder
	start, continued := 0, false
	for i, raw := range strings.Split(string(data), "\n") {
		raw = strings.TrimSuffix(raw, "\r")
		if trimmed := strings.TrimLeft(raw, systemdWhitespace); trimmed != "" && (trimmed[0] == '#' || trimmed[0] == ';') {
			continue
		}
		if !continued {
			start = i + 1
		}
		continued = systemdLineContinues(raw)
		if continued {
			text.WriteString(raw[:len(raw)-1])
			text.WriteByte(' ')
			continue
		}
		text.WriteString(raw)
		lines = append(lines, systemdUnitLine{number: start, text: text.String()})
		text.Reset()
	}
	if continued {
		lines = append(lines, systemdUnitLine{number: start, text: text.String()})
	}
	return lines
}

// systemdLineContinues reports whether line ends in a backslash that is not
// itself escaped by the one before it.
func systemdLineContinues(line string) bool {
	return (len(line)-len(strings.TrimRight(line, `\`)))%2 == 1
}

// systemdUnitEnvironment is the environment the Environment= settings of the
// [Service] section of the unit data assign, read the way systemd reads them
// (systemd.syntax(7), config_parse_environ): over logical lines
// (systemdUnitLines), each value split into whitespace-separated assignments
// with quote removal and C-style unescaping inside and outside either quote
// (gc writes NAME="<Go-quoted value>"). A later assignment of a key wins, an
// empty Environment= resets the list, and specifiers such as %h are kept
// verbatim.
//
// What systemd ignores with a warning, while still loading the unit, is left
// out and described in ignored by line and position only, since a value can
// be a credential: a word without KEY=, and, from a syntax error on (an
// unbalanced quote, a bad escape), the rest of its line. A section header
// systemd cannot parse, which stops it loading the unit at all, is the one
// error.
func systemdUnitEnvironment(data []byte) (env map[string]string, ignored []string, err error) {
	env = make(map[string]string)
	section := ""
	for _, line := range systemdUnitLines(data) {
		text := strings.Trim(line.text, systemdWhitespace)
		if strings.HasPrefix(text, "[") {
			if !strings.HasSuffix(text, "]") {
				return nil, nil, fmt.Errorf("line %d: invalid section header", line.number)
			}
			section = text
			continue
		}
		directive, value, ok := strings.Cut(text, "=")
		if section != "[Service]" || !ok || strings.Trim(directive, systemdWhitespace) != "Environment" {
			continue
		}
		value = strings.Trim(value, systemdWhitespace)
		if value == "" {
			clear(env)
			continue
		}
		ignored = append(ignored, assignSystemdEnvironment(env, value, line.number)...)
	}
	return env, ignored, nil
}

// assignSystemdEnvironment assigns to env the words of value, the
// Environment= setting on line lineNo, as systemd does, and describes the
// assignments systemd ignores.
func assignSystemdEnvironment(env map[string]string, value string, lineNo int) []string {
	words, err := splitSystemdWords(value)
	var ignored []string
	for i, word := range words {
		key, val, ok := strings.Cut(word, "=")
		if !ok || key == "" {
			ignored = append(ignored, fmt.Sprintf("line %d, assignment %d: no KEY=", lineNo, i+1))
			continue
		}
		env[key] = val
	}
	if err != nil {
		ignored = append(ignored, fmt.Sprintf("line %d, assignment %d and the rest of the line: %v", lineNo, len(words)+1, err))
	}
	return ignored
}

// splitSystemdWords splits s into words the way systemd's extract_first_word
// splits an Environment= setting (EXTRACT_CUNESCAPE|EXTRACT_UNQUOTE): words
// are separated by whitespace, single and double quotes group text into a
// word and are removed, and a backslash escape is decoded C-style inside
// either quote and outside them. On a syntax error it also returns the words
// before the one that failed, which systemd has assigned by then.
func splitSystemdWords(s string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	var quote byte
	for i := 0; i < len(s); {
		c, n := s[i], 1
		switch {
		case c == '\\':
			var err error
			if n, err = unescapeSystemdChar(s[i:], &word); err != nil {
				return words, err
			}
			inWord = true
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				word.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote, inWord = c, true
		case strings.IndexByte(systemdWhitespace, c) >= 0:
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteByte(c)
			inWord = true
		}
		i += n
	}
	switch {
	case quote == '\'':
		return words, errors.New("unbalanced single quote")
	case quote == '"':
		return words, errors.New("unbalanced double quote")
	case inWord:
		words = append(words, word.String())
	}
	return words, nil
}

// unescapeSystemdChar decodes the backslash escape at the start of s into
// word the way systemd's cunescape_one does, which refuses a NUL, and returns
// the number of bytes it consumed. Its errors never quote s, which can be
// part of a credential.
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
	if err != nil || value == 0 {
		return 0, errors.New("invalid escape sequence")
	}
	if multibyte {
		word.WriteRune(value)
	} else {
		word.WriteByte(byte(value))
	}
	return len(s) - len(tail), nil
}

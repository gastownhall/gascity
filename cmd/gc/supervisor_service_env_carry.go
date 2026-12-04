package main

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strings"
)

// launchdPlistEnvironment returns the plist's EnvironmentVariables entries.
// A plist without an EnvironmentVariables dict yields an empty map, not an
// error; data that does not parse as XML yields an error so an install can
// refuse to overwrite a service file whose environment it could not read.
func launchdPlistEnvironment(data []byte) (map[string]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "dict" {
			continue
		}
		root, err := parsePlistDict(dec)
		if err != nil {
			return nil, err
		}
		env := root["EnvironmentVariables"].dict
		out := make(map[string]string, len(env))
		for key, value := range env {
			out[key] = value.text
		}
		return out, nil
	}
}

// supervisorEnvKeyManaged reports whether gc's env sources own key: a fixed
// template key, a persist-allowlist key, or a provider credential. Managed
// keys keep their snapshot semantics — the value comes from the env sources,
// and the key is absent from the service file when no source supplies it
// (including a provider credential under GC_SUPERVISOR_OMIT_PROVIDER_CREDS=1).
func supervisorEnvKeyManaged(key string) bool {
	if supervisorServiceFixedEnvKeys[key] || supervisorServiceEnvKeys[key] {
		return true
	}
	return isProviderCredentialEnv(key)
}

// supervisorEnvCarryReport names, by key only, what a service-file
// regeneration did to the installed environment. Values are never recorded:
// the report exists so stderr can show operators what changed without
// printing secrets.
type supervisorEnvCarryReport struct {
	// Invalid holds installed keys whose names cannot be rendered safely
	// into a service file; they are dropped from the regeneration.
	Invalid []string
	// Removed holds managed keys the installed file sets but no env source
	// supplies; the regenerated file drops them.
	Removed []string
	// Added holds keys the regenerated file defines that the installed file
	// did not.
	Added []string
	// Changed holds keys present in both files whose value the regeneration
	// replaces.
	Changed []string
	// Kept holds operator-owned keys carried over from the installed file
	// because no env source supplies them.
	Kept []string
}

// carrySupervisorServiceEnv returns a copy of data whose ExtraEnv carries
// every operator-owned key the installed service file holds that the freshly
// rendered content does not define, so regenerating the service file stops
// discarding environment entries an operator added to it (issue #6120).
// rendered is the environment parsed from the content just rendered from
// data's env sources. A key the env sources supply keeps the source value; a
// managed key is never carried, so it still disappears when no source
// supplies it; a key the operator deleted from the file is not resurrected.
func carrySupervisorServiceEnv(data *supervisorServiceData, installed, rendered map[string]string) (*supervisorServiceData, *supervisorEnvCarryReport) {
	report := &supervisorEnvCarryReport{}
	merged := *data
	extra := make([]supervisorServiceEnvVar, len(data.ExtraEnv))
	copy(extra, data.ExtraEnv)
	for _, key := range supervisorSortedEnvKeys(installed) {
		if _, ok := rendered[key]; ok {
			continue
		}
		if supervisorEnvKeyManaged(key) {
			report.Removed = append(report.Removed, key)
			continue
		}
		if !supervisorServiceEnvNameRE.MatchString(key) {
			report.Invalid = append(report.Invalid, key)
			continue
		}
		extra = append(extra, supervisorServiceEnvVar{Name: key, Value: installed[key]})
		report.Kept = append(report.Kept, key)
	}
	sort.Slice(extra, func(i, j int) bool { return extra[i].Name < extra[j].Name })
	merged.ExtraEnv = extra
	final := make(map[string]string, len(rendered)+len(extra))
	for key, value := range rendered {
		final[key] = value
	}
	for _, entry := range extra {
		final[entry.Name] = entry.Value
	}
	for _, key := range supervisorSortedEnvKeys(final) {
		installedValue, ok := installed[key]
		if !ok {
			report.Added = append(report.Added, key)
			continue
		}
		if installedValue != final[key] {
			report.Changed = append(report.Changed, key)
		}
	}
	return &merged, report
}

// reportSupervisorServiceEnvCarry prints, keyed by name only, what a service
// file regeneration did to the installed environment. header says which
// file is being rewritten and what happens to the supervisor; each class
// line lists key names, never values, so secrets never reach the output.
func reportSupervisorServiceEnvCarry(stderr io.Writer, header string, report *supervisorEnvCarryReport) {
	fmt.Fprintln(stderr, header) //nolint:errcheck // best-effort stderr
	if len(report.Added) > 0 {
		fmt.Fprintf(stderr, "gc supervisor install: env added: %s\n", strings.Join(report.Added, ", ")) //nolint:errcheck // best-effort stderr
	}
	if len(report.Changed) > 0 {
		fmt.Fprintf(stderr, "gc supervisor install: env changed: %s\n", strings.Join(report.Changed, ", ")) //nolint:errcheck // best-effort stderr
	}
	if len(report.Kept) > 0 {
		fmt.Fprintf(stderr, "gc supervisor install: env kept from the existing file (not managed by gc): %s\n", strings.Join(report.Kept, ", ")) //nolint:errcheck // best-effort stderr
	}
	if len(report.Removed) > 0 {
		fmt.Fprintf(stderr, //nolint:errcheck // best-effort stderr
			"gc supervisor install: env removed (managed by gc, no source supplies it): %s — export it or add it to %s\n",
			strings.Join(report.Removed, ", "), supervisorSecretsEnvFilePath())
	}
}

// supervisorSortedEnvKeys returns env's keys sorted by name.
func supervisorSortedEnvKeys(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// systemdUnitEnvironment returns the assignments every Environment= line of
// the unit data makes, split into words with systemd's quoting: double
// quotes with backslash escapes, single quotes, and whole-word
// "KEY=VALUE". When a key is assigned more than once the last assignment
// wins, as in systemd. Specifiers such as %h are kept verbatim; an
// unbalanced quote or a word without '=' is an error, so an install can
// refuse to overwrite a unit whose environment it could not read.
func systemdUnitEnvironment(data []byte) (map[string]string, error) {
	out := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		value, ok := strings.CutPrefix(line, "Environment=")
		if !ok {
			continue
		}
		words, err := systemdEnvAssignmentWords(value)
		if err != nil {
			return nil, fmt.Errorf("parsing Environment= line %q: %w", line, err)
		}
		for _, word := range words {
			key, val, ok := strings.Cut(word, "=")
			if !ok {
				return nil, fmt.Errorf("parsing Environment= line %q: %q is not a KEY=value assignment", line, word)
			}
			out[key] = val
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// systemdEnvAssignmentWords splits a systemd Environment= value into
// assignment words. Whitespace separates words; double quotes keep a word
// together and honor backslash escapes for " and \ (a backslash before any
// other character stays verbatim, as in systemd); single quotes keep a word
// together with every character verbatim.
func systemdEnvAssignmentWords(value string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	const (
		unquoted = iota
		inDouble
		inSingle
	)
	state := unquoted
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch state {
		case unquoted:
			switch c {
			case ' ', '\t':
				if inWord {
					words = append(words, word.String())
					word.Reset()
					inWord = false
				}
			case '"':
				state = inDouble
				inWord = true
			case '\'':
				state = inSingle
				inWord = true
			default:
				word.WriteByte(c)
				inWord = true
			}
		case inDouble:
			switch {
			case c == '\\' && i+1 < len(value):
				i++
				if next := value[i]; next == '"' || next == '\\' {
					word.WriteByte(next)
				} else {
					word.WriteByte('\\')
					word.WriteByte(next)
				}
			case c == '"':
				state = unquoted
			default:
				word.WriteByte(c)
			}
		case inSingle:
			if c == '\'' {
				state = unquoted
			} else {
				word.WriteByte(c)
			}
		}
	}
	if state != unquoted {
		return nil, fmt.Errorf("unbalanced quote in %q", value)
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}

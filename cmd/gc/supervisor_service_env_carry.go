package main

import (
	"bytes"
	"encoding/xml"
	"sort"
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
	}
	sort.Slice(extra, func(i, j int) bool { return extra[i].Name < extra[j].Name })
	merged.ExtraEnv = extra
	return &merged, report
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

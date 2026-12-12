package main

import (
	"fmt"
	"io"
)

// supervisorCheckBDRange applies the bd version policy (judgeBDVersion) to a
// supervisor city start, so a supervisor booting a city on an out-of-range bd
// refuses it with the shared out-of-range message before anything runs bd,
// instead of failing later in an obscure way. It judges the bd the city's
// stores run (cityBDBinary), not merely the first bd on the supervisor's PATH.
//
// GC_BD_VERSION_GUARD=warn (exactly) downgrades the refusal to a warning; the
// supervisor reads it from its own environment, which the service file
// carries over from the `gc start` or `gc supervisor install` that wrote it
// (supervisorServiceEnvKeys). A city whose stores do not run bd never reads
// bd. A bd that cannot be found (the beads lifecycle reports that), an
// unparsed version and an unreadable `bd version` pass, with the policy's
// once-per-binary notices.
//
// The refusal's text carries bdOutOfRangeMarker, so the init failure it
// becomes is structural (isStructuralInitFailureMessage).
func supervisorCheckBDRange(cityPath, cityName string, stderr io.Writer) error {
	if !initNeedsBdTooling(cityPath) {
		return nil
	}
	return judgeBDVersion(cityBDBinary(cityPath), func(msg string) {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': warning: %s\n", cityName, msg) //nolint:errcheck // best-effort stderr
	})
}

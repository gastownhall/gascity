package main

import (
	"bytes"
	"strings"
	"testing"
)

// nonBeadIDOperands are id-valued arguments the store layer never hands bd as
// a bead id: bd 1.5 reads one holding '/' ("a//b", "//a") as a path rather
// than a bead id, one holding '@' ("a@b") as a revision pin, and an argument
// starting with '-' as a flag.
var nonBeadIDOperands = []string{"a//b", "//a", "a@b", "-a", "-a=b", "--a=b"}

// storeReadsOf returns the lines of a bd call log the store layer issued as
// reads by id (bd show and bd dep list), the reads gc's guards make through
// the bead store before anything is forwarded.
func storeReadsOf(log string) []string {
	var reads []string
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		if strings.HasPrefix(line, "show ") || strings.HasPrefix(line, "dep list ") {
			reads = append(reads, line)
		}
	}
	return reads
}

// assertNoStoreReadCarries fails t when a store read in log carries operand
// as an argument.
func assertNoStoreReadCarries(t *testing.T, log, operand string) {
	t.Helper()
	for _, line := range storeReadsOf(log) {
		for _, field := range strings.Fields(line) {
			if field == operand {
				t.Errorf("a store read handed bd %q: %q", operand, line)
			}
		}
	}
}

// The write-id guard of `gc bd reopen` and `gc bd heartbeat` reads the id
// through the bead store. An id the store never addresses as a bead id is
// answered without running bd, so no store read carries it.
func TestGcBdWriteGuardNeverHandsBdANonBeadIDOperand(t *testing.T) {
	for _, verb := range []string{"reopen", "heartbeat"} {
		for _, operand := range nonBeadIDOperands {
			t.Run(verb+"/"+operand, func(t *testing.T) {
				_, cityDir := bdSQLRefusalCityDir(t, "")
				setCwd(t, cityDir)
				calls := writeBatchGuardBdStub(t, `    *) printf '[]\n' ;;`)
				var stdout, stderr bytes.Buffer
				doBd([]string{verb, operand}, &stdout, &stderr)
				assertNoStoreReadCarries(t, readBdCallLog(t, calls), operand)
			})
		}
	}
}

// The split gate's edge-endpoint judges read id-valued flag values
// (`duplicate --of`, `supersede --with`, `create --parent`, `update --parent`)
// through the bead store, alone (Get) or beside the write's own id
// (GetExactBatch). Neither read hands bd an operand the store never addresses
// as a bead id.
func TestEdgeEndpointReadsNeverHandBdANonBeadIDOperand(t *testing.T) {
	for _, operand := range nonBeadIDOperands {
		for _, ids := range [][]string{{operand}, {"demo-1", operand}} {
			t.Run(strings.Join(ids, ","), func(t *testing.T) {
				_, cityDir := bdSQLRefusalCityDir(t, "")
				setCwd(t, cityDir)
				calls := writeBatchGuardBdStub(t, `    *) printf '[{"id":"demo-1","status":"open"}]\n' ;;`)
				cfg, err := loadCityConfig(cityDir, &bytes.Buffer{})
				if err != nil {
					t.Fatal(err)
				}
				got := bdReadEdgeEndpoints(cityDir, cfg, cityDir, ids)
				if got[operand] != bdReadNotFound {
					t.Errorf("endpoint %q read = %v, want not found", operand, got[operand])
				}
				if len(ids) > 1 && got["demo-1"] != bdReadFound {
					t.Errorf("endpoint demo-1 read = %v, want found", got["demo-1"])
				}
				assertNoStoreReadCarries(t, readBdCallLog(t, calls), operand)
			})
		}
	}
}

// `gc bd release-if-current` releases through the bead store, which refuses
// an id it never addresses as a bead id before running bd.
func TestGcBdReleaseIfCurrentNeverHandsBdANonBeadIDOperand(t *testing.T) {
	for _, operand := range nonBeadIDOperands {
		t.Run(operand, func(t *testing.T) {
			_, cityDir := bdSQLRefusalCityDir(t, "")
			setCwd(t, cityDir)
			calls := writeBatchGuardBdStub(t, `    *) printf '[]\n' ;;`)
			var stdout, stderr bytes.Buffer
			code := doBd([]string{"release-if-current", operand, "worker-1"}, &stdout, &stderr)
			if code == 0 {
				t.Errorf("release-if-current %q exited 0; stdout=%q", operand, stdout.String())
			}
			log := readBdCallLog(t, calls)
			for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
				for _, field := range strings.Fields(line) {
					if field == operand {
						t.Errorf("release-if-current handed bd %q: %q", operand, line)
					}
				}
			}
		})
	}
}

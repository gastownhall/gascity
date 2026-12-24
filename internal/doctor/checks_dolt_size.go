package doctor

import (
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/config"
)

// Size judgements for the dolt-noms-size check: each database and the sum of
// them are judged separately, against their own limits.

const doltBloatRunbookURL = "https://docs.gascity.com/troubleshooting/dolt-bloat-recovery"

// doltFootprint is one measured database.
type doltFootprint struct {
	label string
	bytes int64
}

// label names the target in check output.
func (t doltDataScanTarget) label() string {
	name := strings.TrimSpace(t.Database)
	switch {
	case name == "":
		return "managed dolt data"
	case t.Orphan:
		return "orphan database " + name
	default:
		return name
	}
}

// judgeDoltSize returns how bytes compares to limits, and the limit crossed.
func judgeDoltSize(bytes int64, limits config.DoctorSizeLimits) (CheckStatus, config.DoctorSizeLimit) {
	switch {
	case limits.Error.Bytes > 0 && bytes >= limits.Error.Bytes:
		return StatusError, limits.Error
	case bytes >= limits.Warn.Bytes:
		return StatusWarning, limits.Warn
	default:
		return StatusOK, config.DoctorSizeLimit{}
	}
}

// judgeDoltFootprints fills r from the measured databases, of which there is
// at least one. The status is the worse of the database and total judgements,
// and the message describes that finding, preferring the database on a tie.
func judgeDoltFootprints(r *CheckResult, databases []doltFootprint, perDatabase, total config.DoctorSizeLimits) {
	var worst doltFootprint
	var sum int64
	for _, db := range databases {
		sum += db.bytes
		if db.bytes > worst.bytes {
			worst = db
		}
	}
	if worst.label == "" {
		worst = databases[0]
	}
	scopeNote := ""
	if len(databases) > 1 {
		scopeNote = fmt.Sprintf(" (largest of %d databases)", len(databases))
	}

	dbStatus, dbLimit := judgeDoltSize(worst.bytes, perDatabase)
	totalStatus, totalLimit := judgeDoltSize(sum, total)
	r.Status = max(dbStatus, totalStatus)
	if r.Status == StatusOK {
		if len(databases) > 1 {
			r.Message = fmt.Sprintf("aggregate dolt data footprint is %s across %d databases (largest %s: %s)", formatGB(sum), len(databases), worst.label, formatGB(worst.bytes))
		} else {
			r.Message = fmt.Sprintf("dolt data footprint for %s %s", worst.label, formatGB(worst.bytes))
		}
		return
	}

	r.Details = doltSizeDetails(databases, sum, perDatabase, total)
	if dbStatus >= totalStatus {
		phrase := "approaching threshold"
		if dbStatus == StatusError {
			phrase = "excessive; recovery recommended"
		}
		r.Message = fmt.Sprintf("dolt noms directory for %s is %s%s — %s (%s = %s)",
			worst.label, formatGB(worst.bytes), scopeNote, phrase, dbLimit.Key, dbLimit.Value)
	} else {
		phrase := "approaching threshold"
		if totalStatus == StatusError {
			phrase = "excessive"
		}
		r.Message = fmt.Sprintf("aggregate dolt data footprint is %s across %d databases — %s (%s = %s)",
			formatGB(sum), len(databases), phrase, totalLimit.Key, totalLimit.Value)
	}

	if dbStatus == StatusOK {
		r.Message += "; no database is over its limit"
		r.FixHint = "if this total footprint is expected, raise [doctor] dolt_total_warn_size or dolt_total_error_size in city.toml"
		return
	}
	r.FixHint = "see " + doltBloatRunbookURL
}

// doltSizeDetails lists every database at or over its warning limit, and the
// total when it crosses one of its own.
func doltSizeDetails(databases []doltFootprint, sum int64, perDatabase, total config.DoctorSizeLimits) []string {
	var details []string
	for _, db := range databases {
		if status, limit := judgeDoltSize(db.bytes, perDatabase); status != StatusOK {
			details = append(details, fmt.Sprintf("%s: %s, at or over %s = %s", db.label, formatGB(db.bytes), limit.Key, limit.Value))
		}
	}
	status, limit := judgeDoltSize(sum, total)
	if status == StatusOK {
		return details
	}
	line := fmt.Sprintf("total of %d database(s): %s, at or over %s = %s", len(databases), formatGB(sum), limit.Key, limit.Value)
	if status == StatusError {
		line += fmt.Sprintf(" (%s = %s)", total.Warn.Key, total.Warn.Value)
	}
	return append(details, line)
}

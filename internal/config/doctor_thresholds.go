package config

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

// Doctor size limits have one grammar and one resolver, shared by the doctor
// checks and by ValidateSemantics, so a diagnostic always describes the limit
// the check applies.

// DoctorSizeLimit is one effective doctor size limit and where it came from.
type DoctorSizeLimit struct {
	// Bytes is the limit. Zero means there is no limit.
	Bytes int64
	// Key is the setting name, such as "dolt_total_error_size".
	Key string
	// Value is the configured or built-in value in effect. It is empty when
	// there is no limit.
	Value string
	// FromRig reports that the value came from the rig's [rigs.doctor] table.
	FromRig bool
	// Default reports that the value is the built-in one.
	Default bool
}

// Origin names the table that supplied the limit, for a rig called rigName.
func (l DoctorSizeLimit) Origin(rigName string) string {
	switch {
	case l.FromRig:
		return "rigs." + rigName + ".doctor"
	case l.Default:
		return "built-in default"
	default:
		return "[doctor]"
	}
}

// path returns the setting's key path, for a rig called rigName.
func (l DoctorSizeLimit) path(rigName string) string {
	if l.FromRig {
		return "rigs." + rigName + ".doctor." + l.Key
	}
	return "doctor." + l.Key
}

// DoctorSizeLimits is an effective warning and error limit pair. The error
// limit is never below the warning limit unless there is no error limit.
type DoctorSizeLimits struct {
	Warn  DoctorSizeLimit
	Error DoctorSizeLimit
}

// WorktreeLimits returns the effective worktree size limits for rig: each key
// from the rig's [rigs.doctor] table, else [doctor], else the built-in value.
// The zero Rig yields the city-wide limits.
func (c DoctorConfig) WorktreeLimits(rig Rig) DoctorSizeLimits {
	limits, _ := worktreeSizeSetting.overlay(worktreeSizeSetting.defaults(), c.WorktreeRigWarnSize, c.WorktreeRigErrorSize, false)
	if rig.Doctor != nil {
		limits, _ = worktreeSizeSetting.overlay(limits, rig.Doctor.WorktreeRigWarnSize, rig.Doctor.WorktreeRigErrorSize, true)
	}
	clamped, _ := limits.clamp()
	return clamped
}

// DoltDatabaseLimits returns the effective limits for each Dolt database.
func (c DoctorConfig) DoltDatabaseLimits() DoctorSizeLimits {
	return doltDatabaseSizeSetting.resolve(c.DoltDatabaseWarnSize, c.DoltDatabaseErrorSize)
}

// DoltTotalLimits returns the effective limits for the sum of all Dolt
// databases. There is no error limit unless one is configured.
func (c DoctorConfig) DoltTotalLimits() DoctorSizeLimits {
	return doltTotalSizeSetting.resolve(c.DoltTotalWarnSize, c.DoltTotalErrorSize)
}

const (
	defaultWorktreeRigWarnBytes  = int64(10) << 30
	defaultWorktreeRigErrorBytes = int64(50) << 30
)

// doctorSizeSetting is a warning/error key pair and its built-in limits.
type doctorSizeSetting struct {
	warn, err DoctorSizeLimit
}

func newDoctorSizeSetting(warnKey string, warnBytes int64, warnValue, errorKey string, errorBytes int64, errorValue string) doctorSizeSetting {
	return doctorSizeSetting{
		warn: DoctorSizeLimit{Bytes: warnBytes, Key: warnKey, Value: warnValue, Default: true},
		err:  DoctorSizeLimit{Bytes: errorBytes, Key: errorKey, Value: errorValue, Default: true},
	}
}

var (
	worktreeSizeSetting = newDoctorSizeSetting(
		"worktree_rig_warn_size", defaultWorktreeRigWarnBytes, "10GB",
		"worktree_rig_error_size", defaultWorktreeRigErrorBytes, "50GB")
	doltDatabaseSizeSetting = newDoctorSizeSetting(
		"dolt_database_warn_size", int64(2)<<30, "2GB",
		"dolt_database_error_size", int64(20)<<30, "20GB")
	doltTotalSizeSetting = newDoctorSizeSetting(
		"dolt_total_warn_size", int64(2)<<30, "2GB",
		"dolt_total_error_size", 0, "")
)

// invalidDoctorSize is a configured value that was ignored.
type invalidDoctorSize struct {
	key, raw, reason string
	// fallback is the limit used instead.
	fallback DoctorSizeLimit
}

func (s doctorSizeSetting) defaults() DoctorSizeLimits {
	return DoctorSizeLimits{Warn: s.warn, Error: s.err}
}

// overlay applies one level of configured values over base. An empty value
// keeps base quietly; an invalid one keeps base and is returned.
func (s doctorSizeSetting) overlay(base DoctorSizeLimits, warnRaw, errorRaw string, fromRig bool) (DoctorSizeLimits, []invalidDoctorSize) {
	var invalid []invalidDoctorSize
	apply := func(limit *DoctorSizeLimit, raw string) {
		if strings.TrimSpace(raw) == "" {
			return
		}
		bytes, reason := parseSize(raw)
		if reason != "" {
			invalid = append(invalid, invalidDoctorSize{key: limit.Key, raw: raw, reason: reason, fallback: *limit})
			return
		}
		*limit = DoctorSizeLimit{Bytes: bytes, Key: limit.Key, Value: strings.TrimSpace(raw), FromRig: fromRig}
	}
	apply(&base.Warn, warnRaw)
	apply(&base.Error, errorRaw)
	return base, invalid
}

// resolve returns the effective city-wide limits.
func (s doctorSizeSetting) resolve(warnRaw, errorRaw string) DoctorSizeLimits {
	limits, _ := s.overlay(s.defaults(), warnRaw, errorRaw, false)
	clamped, _ := limits.clamp()
	return clamped
}

// clamp raises an error limit that is below the warning limit, and reports
// whether it did.
func (l DoctorSizeLimits) clamp() (DoctorSizeLimits, bool) {
	if l.Error.Bytes == 0 || l.Error.Bytes >= l.Warn.Bytes {
		return l, false
	}
	l.Error.Bytes = l.Warn.Bytes
	l.Error.Value = l.Warn.Value
	l.Error.FromRig = l.Warn.FromRig
	l.Error.Default = l.Warn.Default
	return l, true
}

// doctorSizeWarningMarker identifies the diagnostics built here.
const doctorSizeWarningMarker = ": doctor size setting "

// IsDoctorSizeWarning reports whether warning is a doctor size setting
// diagnostic. These are never fatal: the check falls back to a usable limit.
func IsDoctorSizeWarning(warning string) bool {
	// Operator values are quoted into warnings, so the marker counts only
	// when it comes before the first quote.
	marker := strings.Index(warning, doctorSizeWarningMarker)
	quote := strings.IndexByte(warning, '"')
	return marker >= 0 && (quote < 0 || marker < quote)
}

// doctorSizeWarnings reports every ignored or contradictory doctor size
// setting in cfg, naming source as the config file.
func doctorSizeWarnings(cfg *City, source string) []string {
	var warnings []string
	d := cfg.Doctor
	for _, city := range []struct {
		setting           doctorSizeSetting
		warnRaw, errorRaw string
	}{
		{worktreeSizeSetting, d.WorktreeRigWarnSize, d.WorktreeRigErrorSize},
		{doltDatabaseSizeSetting, d.DoltDatabaseWarnSize, d.DoltDatabaseErrorSize},
		{doltTotalSizeSetting, d.DoltTotalWarnSize, d.DoltTotalErrorSize},
	} {
		limits, invalid := city.setting.overlay(city.setting.defaults(), city.warnRaw, city.errorRaw, false)
		for _, bad := range invalid {
			warnings = append(warnings, bad.warning(source, "doctor."+bad.key, ""))
		}
		if _, inverted := limits.clamp(); inverted {
			warnings = append(warnings, invertedDoctorSizeWarning(source, "", limits))
		}
	}
	for _, rig := range cfg.Rigs {
		warnings = append(warnings, rigDoctorSizeWarnings(d, rig, source)...)
	}
	return warnings
}

// rigDoctorSizeWarnings reports the problems introduced by one rig's
// [rigs.doctor] table. City-wide problems are reported once, not per rig.
func rigDoctorSizeWarnings(d DoctorConfig, rig Rig, source string) []string {
	if rig.Doctor == nil {
		return nil
	}
	var warnings []string
	s := worktreeSizeSetting
	city, _ := s.overlay(s.defaults(), d.WorktreeRigWarnSize, d.WorktreeRigErrorSize, false)
	limits, invalid := s.overlay(city, rig.Doctor.WorktreeRigWarnSize, rig.Doctor.WorktreeRigErrorSize, true)
	for _, bad := range invalid {
		warnings = append(warnings, bad.warning(source, "rigs."+rig.Name+".doctor."+bad.key, rig.Name))
	}
	if _, inverted := limits.clamp(); inverted && (limits.Warn.FromRig || limits.Error.FromRig) {
		warnings = append(warnings, invertedDoctorSizeWarning(source, rig.Name, limits))
	}
	return warnings
}

func (bad invalidDoctorSize) warning(source, path, rigName string) string {
	used := "no limit (none)"
	if bad.fallback.Bytes > 0 {
		used = bad.fallback.Value + " from " + bad.fallback.Origin(rigName)
	}
	return fmt.Sprintf("%s%s%s = %q is invalid (%s); using %s",
		source, doctorSizeWarningMarker, path, bad.raw, bad.reason, used)
}

func invertedDoctorSizeWarning(source, rigName string, l DoctorSizeLimits) string {
	return fmt.Sprintf("%s%s%s = %q (%s) is below %s = %q (%s); using %s as the error limit",
		source, doctorSizeWarningMarker,
		l.Error.path(rigName), l.Error.Value, l.Error.Origin(rigName),
		l.Warn.path(rigName), l.Warn.Value, l.Warn.Origin(rigName),
		l.Warn.Value)
}

// sizeUnits lists the accepted suffixes, longest first so that "B" does not
// shadow them.
var sizeUnits = []struct {
	suffix string
	bytes  int64
}{
	{"KIB", 1 << 10},
	{"MIB", 1 << 20},
	{"GIB", 1 << 30},
	{"KB", 1 << 10},
	{"MB", 1 << 20},
	{"GB", 1 << 30},
	{"B", 1},
}

var sizeNumber = regexp.MustCompile(`^\+?([0-9]+)(?:\.([0-9]+))?$`)

// parseSize parses a size such as "10GB", "1.5 GiB" or "1024" (bytes) into a
// byte count, truncating any fraction of a byte. It is case-insensitive and
// ignores surrounding whitespace. A non-empty reason means s is not a size
// of at least one byte that fits in an int64.
func parseSize(s string) (int64, string) {
	number := strings.ToUpper(strings.TrimSpace(s))
	unit := int64(1)
	for _, u := range sizeUnits {
		if rest, ok := strings.CutSuffix(number, u.suffix); ok {
			number, unit = strings.TrimSpace(rest), u.bytes
			break
		}
	}
	parts := sizeNumber.FindStringSubmatch(number)
	switch {
	case strings.HasPrefix(number, "-"):
		return 0, "negative size"
	case parts == nil:
		return 0, "unrecognized size; use a number with an optional B, KB, MB or GB unit"
	}
	whole, fraction := parts[1], parts[2]
	// The pattern admits only digits, so SetString cannot fail.
	n, _ := new(big.Int).SetString(whole+fraction, 10)
	n.Mul(n, big.NewInt(unit))
	n.Quo(n, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(len(fraction))), nil))
	switch {
	case n.Sign() == 0:
		return 0, "less than one byte"
	case !n.IsInt64():
		return 0, "too large"
	}
	return n.Int64(), ""
}

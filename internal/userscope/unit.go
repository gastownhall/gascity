package userscope

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// UnitPart maps s to one component of a scope unit name: every byte outside
// [A-Za-z0-9_.] becomes "_", and the result is cut at limit bytes. "-" is
// left to separate components, which is what systemd's prefix drop-ins
// ("<prefix>-.scope.d") match on.
func UnitPart(s string, limit int) string {
	out := []byte(s[:min(len(s), limit)])
	for i, c := range out {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '.':
		default:
			out[i] = '_'
		}
	}
	return string(out)
}

// UnitName returns a fresh scope unit name, the parts and a random suffix
// joined by "-". It is unique per call: a fixed name would collide with an
// earlier scope that still holds a process.
func UnitName(parts ...string) string {
	var b [4]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return strings.Join(parts, "-") + "-" + hex.EncodeToString(b[:]) + ".scope"
}

package main

import (
	"path/filepath"
	"testing"
)

func TestFormatContainmentStamp(t *testing.T) {
	fixed := containmentFileStat{Dev: 7, Ino: 9, Size: 11, MtimeNs: 13, CtimeNs: 15}
	for _, tc := range []struct {
		name            string
		stat            containmentFileStat
		changeSensitive bool
		want            string
	}{
		{
			name: "identity only",
			stat: fixed,
			want: "dev=7;ino=9",
		},
		{
			name:            "change sensitive",
			stat:            fixed,
			changeSensitive: true,
			want:            "dev=7;ino=9;size=11;mtime_ns=13;ctime_ns=15",
		},
		{
			name: "identity ignores size and times",
			stat: containmentFileStat{Dev: 7, Ino: 9, Size: 23, MtimeNs: -13, CtimeNs: -15},
			want: "dev=7;ino=9",
		},
		{
			name:            "zero metadata",
			changeSensitive: true,
			want:            "dev=0;ino=0;size=0;mtime_ns=0;ctime_ns=0",
		},
		{
			name: "wide identity and signed times",
			stat: containmentFileStat{
				Dev: ^uint64(0), Ino: 1<<40 + 9, Size: 1<<40 + 11,
				MtimeNs: -1 << 63, CtimeNs: 1<<63 - 1,
			},
			changeSensitive: true,
			want:            "dev=18446744073709551615;ino=1099511627785;size=1099511627787;mtime_ns=-9223372036854775808;ctime_ns=9223372036854775807",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatContainmentStamp(tc.stat, tc.changeSensitive); got != tc.want {
				t.Fatalf("formatContainmentStamp() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestContainmentBasisStampMissingPath(t *testing.T) {
	dir := t.TempDir()
	for _, subject := range []struct {
		name string
		path string
	}{
		{name: "missing leaf", path: filepath.Join(dir, "absent")},
		{name: "missing parent", path: filepath.Join(dir, "absent", "basis")},
	} {
		t.Run(subject.name, func(t *testing.T) {
			for _, mode := range []struct {
				name            string
				changeSensitive bool
			}{
				{name: "identity only"},
				{name: "change sensitive", changeSensitive: true},
			} {
				t.Run(mode.name, func(t *testing.T) {
					stamp, err := containmentBasisStamp(subject.path, mode.changeSensitive)
					if err != nil || stamp != "absent" {
						t.Fatalf("containmentBasisStamp(missing) = (%q, %v), want (absent, nil)", stamp, err)
					}
				})
			}
		})
	}
}

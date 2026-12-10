package main

import (
	"math"
	"strconv"
	"strings"
	"testing"
)

const (
	upgTestRootPasswd  = "root:x:0:0:root:/root:/bin/bash\n"
	upgTestAlicePasswd = "alice:x:1000:1000:Alice:/home/alice:/bin/bash\n"
	upgTestRootGroup   = "root:x:0:\n"
)

// userPrivateGroupCases are the account databases the user-private-group rule
// is pinned against, shared by the Go parser test and the shell twin's parity
// test. wantGID is -1 when the user has no user-private group gc can vouch for.
var userPrivateGroupCases = []struct {
	name    string
	uid     int
	passwd  string
	group   string
	wantGID int
}{
	{
		name:    "user-private group",
		uid:     1000,
		passwd:  upgTestRootPasswd + upgTestAlicePasswd,
		group:   upgTestRootGroup + "alice:x:1000:\n",
		wantGID: 1000,
	},
	{
		name:    "member list naming only the user",
		uid:     1000,
		passwd:  upgTestRootPasswd + upgTestAlicePasswd,
		group:   "alice:x:1000:alice\n",
		wantGID: 1000,
	},
	{
		name:    "group entry without a member field",
		uid:     1000,
		passwd:  upgTestAlicePasswd,
		group:   "alice:x:1000\n",
		wantGID: 1000,
	},
	{
		name:    "comments and blank lines are skipped",
		uid:     1000,
		passwd:  "# local accounts\n\n" + upgTestAlicePasswd,
		group:   "# local groups\n\nalice:x:1000:\n",
		wantGID: 1000,
	},
	{
		name:    "uid alias sharing the user's primary group",
		uid:     0,
		passwd:  upgTestRootPasswd + "toor:x:0:0:alias:/root:/bin/sh\n",
		group:   upgTestRootGroup,
		wantGID: 0,
	},
	{
		name:    "group lists another member",
		uid:     1000,
		passwd:  upgTestAlicePasswd,
		group:   "alice:x:1000:alice,bob\n",
		wantGID: -1,
	},
	{
		name:    "primary group named after someone else",
		uid:     1000,
		passwd:  upgTestAlicePasswd,
		group:   "staff:x:1000:\n",
		wantGID: -1,
	},
	{
		name:    "primary group shared by another account",
		uid:     1000,
		passwd:  upgTestAlicePasswd + "bob:x:1001:1000:Bob:/home/bob:/bin/bash\n",
		group:   "alice:x:1000:\n",
		wantGID: -1,
	},
	{
		name:    "second group entry for the gid under another name",
		uid:     1000,
		passwd:  upgTestAlicePasswd,
		group:   "alice:x:1000:\nshared:x:1000:\n",
		wantGID: -1,
	},
	{
		name:    "primary group is a shared group",
		uid:     1000,
		passwd:  "alice:x:1000:100:Alice:/home/alice:/bin/bash\n",
		group:   "users:x:100:alice\nalice:x:1000:\n",
		wantGID: -1,
	},
	{
		name:    "no passwd entry",
		uid:     1001,
		passwd:  upgTestAlicePasswd,
		group:   "alice:x:1000:\n",
		wantGID: -1,
	},
	{
		name:    "no group entry",
		uid:     1000,
		passwd:  upgTestAlicePasswd,
		group:   upgTestRootGroup,
		wantGID: -1,
	},
	{
		name:    "NIS compat entry in group",
		uid:     1000,
		passwd:  upgTestAlicePasswd,
		group:   "alice:x:1000:\n+:::\n",
		wantGID: -1,
	},
	{
		name:    "NIS compat entry in passwd",
		uid:     1000,
		passwd:  upgTestAlicePasswd + "+::::::\n",
		group:   "alice:x:1000:\n",
		wantGID: -1,
	},
	{
		name:    "malformed passwd entry",
		uid:     1000,
		passwd:  upgTestAlicePasswd + "broken\n",
		group:   "alice:x:1000:\n",
		wantGID: -1,
	},
	{
		name:    "non-numeric gid in group",
		uid:     1000,
		passwd:  upgTestAlicePasswd,
		group:   "alice:x:1000:\nodd:x:abc:\n",
		wantGID: -1,
	},
}

func TestParseUserPrivateGroup(t *testing.T) {
	for _, tc := range userPrivateGroupCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseUserPrivateGroup(tc.uid, strings.NewReader(tc.passwd), strings.NewReader(tc.group))
			if tc.wantGID < 0 {
				if err == nil {
					t.Fatalf("parseUserPrivateGroup(%d) = %d, want no user-private group", tc.uid, got)
				}
				return
			}
			if err != nil || got != tc.wantGID {
				t.Fatalf("parseUserPrivateGroup(%d) = %d, %v; want %d", tc.uid, got, err, tc.wantGID)
			}
		})
	}
}

// TestParseAccountID pins the id field rule: decimal digits only, within the
// 32-bit uid_t/gid_t range. An out-of-range id is an error, never a wrapped
// or truncated int.
func TestParseAccountID(t *testing.T) {
	for _, tc := range []struct {
		field string
		want  int
		ok    bool
	}{
		{field: "0", want: 0, ok: true},
		{field: "1000", want: 1000, ok: true},
		{field: "0065534", want: 65534, ok: true},
		{field: "2147483647", want: 2147483647, ok: true},
		{field: "4294967296", ok: false},
		{field: "18446744073709551616", ok: false},
		{field: "", ok: false},
		{field: "-1", ok: false},
		{field: "+1", ok: false},
		{field: " 1", ok: false},
		{field: "1_000", ok: false},
		{field: "0x10", ok: false},
	} {
		got, err := parseAccountID(tc.field)
		if !tc.ok {
			if err == nil {
				t.Errorf("parseAccountID(%q) = %d, want an error", tc.field, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("parseAccountID(%q) = %d, %v; want %d", tc.field, got, err, tc.want)
		}
	}
	// The largest 32-bit id fits int only where int is 64-bit.
	got, err := parseAccountID("4294967295")
	if strconv.IntSize == 64 && (err != nil || int64(got) != math.MaxUint32) {
		t.Errorf("parseAccountID(%q) = %d, %v; want 4294967295", "4294967295", got, err)
	}
	if strconv.IntSize == 32 && err == nil {
		t.Errorf("parseAccountID(%q) = %d, want an error on a 32-bit int", "4294967295", got)
	}
}

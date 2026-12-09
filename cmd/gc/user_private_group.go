package main

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
)

// The local account databases lookupUserPrivateGroup reads.
const (
	passwdDatabasePath = "/etc/passwd"
	groupDatabasePath  = "/etc/group"
)

// lookupUserPrivateGroup returns the gid of uid's user-private group, read
// from /etc/passwd and /etc/group; see parseUserPrivateGroup for the rule. The
// error says why there is none gc can vouch for.
func lookupUserPrivateGroup(uid int) (int, error) {
	passwd, err := os.Open(passwdDatabasePath)
	if err != nil {
		return 0, err
	}
	defer passwd.Close() //nolint:errcheck // read-only
	group, err := os.Open(groupDatabasePath)
	if err != nil {
		return 0, err
	}
	defer group.Close() //nolint:errcheck // read-only
	return parseUserPrivateGroup(uid, passwd, group)
}

// parseUserPrivateGroup returns the gid of uid's user-private group: the
// user's primary group, named after the user, whose only member is the user.
// Debian, Ubuntu and Fedora give every user such a group (USERGROUPS_ENAB)
// together with umask 002, so the directories a user makes are 0775 yet still
// closed to every other user. That makes the group "private". The rule is the
// one pam_umask's usergroups option and Debian OpenSSH's StrictModes exception
// apply. It holds only when:
//   - passwd has an entry for uid (the first one names the user and its
//     primary gid);
//   - no passwd entry for another uid has that gid as its primary group;
//   - group has an entry for that gid, and every entry for it is named after
//     the user and lists no member but the user.
//
// It reads only the local files, so membership defined elsewhere (LDAP, sssd)
// is never vouched for, and an entry it cannot read fails the lookup: a NIS
// "+"/"-" line or a malformed line could add members it has not seen. The
// shell fallback in gc-beads-bd.sh (managed_dolt_user_private_gid) applies the
// same rule; keep the two in step.
func parseUserPrivateGroup(uid int, passwd, group io.Reader) (int, error) {
	name := ""
	primaryGID := -1
	type account struct{ uid, gid int }
	var accounts []account
	err := scanAccountDatabase(passwd, 4, func(fields []string) error {
		entryUID, err := parseAccountID(fields[2])
		if err != nil {
			return fmt.Errorf("passwd entry %q: uid: %w", fields[0], err)
		}
		entryGID, err := parseAccountID(fields[3])
		if err != nil {
			return fmt.Errorf("passwd entry %q: gid: %w", fields[0], err)
		}
		if entryUID == uid && primaryGID < 0 {
			name, primaryGID = fields[0], entryGID
		}
		accounts = append(accounts, account{uid: entryUID, gid: entryGID})
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", passwdDatabasePath, err)
	}
	if primaryGID < 0 {
		return 0, fmt.Errorf("uid %d has no entry in %s", uid, passwdDatabasePath)
	}
	for _, a := range accounts {
		if a.gid == primaryGID && a.uid != uid {
			return 0, fmt.Errorf("gid %d is also the primary group of uid %d", primaryGID, a.uid)
		}
	}
	found := false
	err = scanAccountDatabase(group, 3, func(fields []string) error {
		gid, err := parseAccountID(fields[2])
		if err != nil {
			return fmt.Errorf("group entry %q: gid: %w", fields[0], err)
		}
		if gid != primaryGID {
			return nil
		}
		if fields[0] != name {
			return fmt.Errorf("gid %d is group %q, not %q", gid, fields[0], name)
		}
		if len(fields) > 3 {
			for _, member := range strings.Split(fields[3], ",") {
				if member != "" && member != name {
					return fmt.Errorf("group %q also has member %q", name, member)
				}
			}
		}
		found = true
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", groupDatabasePath, err)
	}
	if !found {
		return 0, fmt.Errorf("gid %d has no entry in %s", primaryGID, groupDatabasePath)
	}
	return primaryGID, nil
}

// scanAccountDatabase calls entry with the colon-separated fields of each
// entry of an /etc/passwd- or /etc/group-format database, skipping blank and
// "#" comment lines. A NIS "+"/"-" line, or a line with fewer than minFields
// fields, is an error.
func scanAccountDatabase(r io.Reader, minFields int, entry func([]string) error) error {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") {
			return fmt.Errorf("NIS compat entry %q", line)
		}
		fields := strings.Split(line, ":")
		if len(fields) < minFields {
			return fmt.Errorf("malformed entry %q", line)
		}
		if err := entry(fields); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// parseAccountID parses a uid or gid field: decimal digits only, at most
// math.MaxUint32 (uid_t and gid_t are 32-bit). strconv.Atoi yields an int
// directly, so an id is never narrowed: one that does not fit int (above
// math.MaxInt32 on a 32-bit platform) is an error, not a wrapped value.
func parseAccountID(field string) (int, error) {
	if field == "" || strings.Trim(field, "0123456789") != "" {
		return 0, fmt.Errorf("%q is not a decimal id", field)
	}
	id, err := strconv.Atoi(field)
	if err != nil || int64(id) > math.MaxUint32 {
		return 0, fmt.Errorf("%q is not a decimal id", field)
	}
	return id, nil
}

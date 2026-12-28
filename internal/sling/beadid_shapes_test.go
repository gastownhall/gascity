package sling

// bdNonIDSlingBeadIDs are bead IDs a sling_query must never receive on any OS:
// bd reads each as a flag, a path or a revision rather than a bead ID, or it
// is empty. bd and gc never mint an ID of these shapes.
var bdNonIDSlingBeadIDs = []string{
	"", "-", "-x", "--x=y", "-BL-1",
	"a/b", "/a", "a/", "BL-1/2",
	"a@b", "@a", "a@", "BL-1@2",
}

// routableSlingBeadIDs are bead IDs of the shapes bd and gc mint, which a
// sling_query receives on every OS.
var routableSlingBeadIDs = []string{
	"BL-42", "ab-12cd.14", "gc-wisp-y7jhci", "ga_x9k9b9.1.1", "HQ-2",
	"a-b-c", "x--y", "BL-1-", "7-z",
}

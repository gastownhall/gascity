package main

// pinProxiedSharedServerOff mirrors pin_proxied_shared_server_off: the two
// variables that keep a gc-owned proxied scope out of bd's user-level
// shared-server mode. BD_DOLT_SHARED_SERVER is bd's env binding for the
// config key and outranks every config file; BEADS_DOLT_SHARED_SERVER is
// bd's separate switch, so an inherited value is neutralized rather than
// trusted. The pairs go on the bd child's environment only, never on gc's.
//
// mirrors: gc-beads-bd.sh pin_proxied_shared_server_off
func pinProxiedSharedServerOff() map[string]string {
	return map[string]string{
		"BEADS_DOLT_SHARED_SERVER": "0",
		"BD_DOLT_SHARED_SERVER":    "false",
	}
}

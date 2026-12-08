//go:build linux || windows

package main

// pinProxiedSharedServerOff returns the environment pairs that opt a proxied
// scope out of bd's shared Dolt server. BEADS_DOLT_SHARED_SERVER is bd's
// separate switch, read before config and only for 1 or true, so an inherited
// value is neutralized rather than trusted; BD_DOLT_SHARED_SERVER is the
// config-override spelling of the same pin. The caller applies the pairs to
// the environment of the child it is about to run, never to its own.
//
// mirrors: gc-beads-bd.sh pin_proxied_shared_server_off
func pinProxiedSharedServerOff() [][2]string {
	return [][2]string{
		{"BEADS_DOLT_SHARED_SERVER", "0"},
		{"BD_DOLT_SHARED_SERVER", "false"},
	}
}

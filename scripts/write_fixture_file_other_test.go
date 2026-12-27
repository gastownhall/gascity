//go:build !unix

package scripts_test

import "os"

// writeFixtureFile is the non-unix form of the executable-fixture writer.
// Those platforms have no fork lock and do not fail exec with ETXTBSY while a
// write descriptor is open, so this is os.WriteFile.
func writeFixtureFile(path string, data []byte, perm os.FileMode) error {
	return os.WriteFile(path, data, perm)
}

package main

// Compilation-only scaffolding for ga-bu9gyjjq. The builder deletes this file
// when adding the actual untagged helpers; these return no decisions or plans.
func nativeBdInitArgv(string, string, string, func(string) string) ([]string, error) {
	return nil, nil
}

func nativeBdAnchorFreshDir(string) (bool, error)            { return false, nil }
func nativeBdReleaseFreshDirAnchor(string, bool, bool, bool) {}
func nativeBdProjectIdentityPlan(string, string, []string) (string, []string, []string) {
	return "", nil, nil
}

func nativeBdGCBinGuard(string, string, func(string) bool) (string, string, error) {
	return "", "", nil
}

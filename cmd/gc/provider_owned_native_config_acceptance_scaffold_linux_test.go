package main

// Test-first compilation scaffolding for ga-dio5jg1p. These return no decision;
// they are not implementations. The builder replaces this file with the real
// untagged helpers and thin Windows callers. Keeping the suite compilable lets
// every shell oracle run and reports behavioral mismatches instead of undefined
// symbols. Do not retain these definitions alongside production helpers.
func beadsConfigValue(string, string) string                         { return "" }
func nativeBdScopeIsProxied(bool, string, string, bool) bool         { return false }
func nativeBdScopeIsLocal(string, string, bool, bool, bool) bool     { return false }
func scopePinsSharedServerOff(string) bool                           { return false }
func nativeBdRunPinsSharedServerOff(string, string, bool, bool) bool { return false }
func pinProxiedSharedServerOff() map[string]string                   { return nil }

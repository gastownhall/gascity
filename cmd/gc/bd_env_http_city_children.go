package main

import "github.com/gastownhall/gascity/internal/config"

// projectCityHTTPCredentialEnv carries the operator's http credential inputs
// into env when the city or any of its rigs is an http scope (#10101 item 5).
// It follows the 1.5.3 session rule ("every session of a city with an http
// scope gets them") for the controller's other bd/gc children: exec orders,
// condition triggers, work queries, scale checks and pool hooks. Unlike
// applyHTTPBackendEnv it clears nothing, so a Dolt scope's projected env is
// kept, and a non-empty value already in env (an explicit
// BEADS_CREDENTIALS_FILE included) wins. A city with no http scope is left
// byte-identical.
func projectCityHTTPCredentialEnv(env map[string]string, cityPath string, cfg *config.City) {
	if env == nil {
		return
	}
	var rigs []config.Rig
	if cfg != nil {
		rigs = cfg.Rigs
	}
	if cityHasHTTPScope(cityPath, rigs) {
		projectHTTPBackendCredentialEnv(env)
	}
}

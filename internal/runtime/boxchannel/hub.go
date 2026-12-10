package boxchannel

import "net/http"

type hub struct {
	auth authSession
}

// ServeHTTP declares the websocket boundary for the core acceptance tests.
func (*hub) ServeHTTP(_ http.ResponseWriter, _ *http.Request) {}

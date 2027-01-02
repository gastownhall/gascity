package boxchannel

import (
	"errors"
	"sync"
)

var errUnavailable = errors.New("runtime channel unavailable")

// registeredConnection is one authenticated box connection.
type registeredConnection struct {
	session  string
	launchID string
	podUID   string
	bootID   string
	close    func(string)
}

// connectionRegistry maps a session to its single live connection. The zero
// value is ready to use.
type connectionRegistry struct {
	metrics *channelMetrics

	mu          sync.Mutex
	connections map[string]*registeredConnection
}

// add registers connection, superseding any live connection for the session.
func (r *connectionRegistry) add(connection *registeredConnection) error {
	if connection == nil || connection.session == "" || connection.close == nil {
		return errors.New("registering connection: session and close function are required")
	}
	r.mu.Lock()
	if r.connections == nil {
		r.connections = make(map[string]*registeredConnection)
	}
	old := r.connections[connection.session]
	r.connections[connection.session] = connection
	r.mu.Unlock()
	if old == nil {
		r.metrics.addConnections(1)
		return nil
	}
	r.metrics.addSupersede()
	old.close("superseded")
	return nil
}

// remove unregisters connection only if it is still the current one, so a
// stale connection's cleanup cannot evict its replacement. It reports whether
// connection was the current one.
func (r *connectionRegistry) remove(connection *registeredConnection) bool {
	r.mu.Lock()
	removed := false
	if connection != nil && r.connections[connection.session] == connection {
		delete(r.connections, connection.session)
		removed = true
	}
	r.mu.Unlock()
	if removed {
		r.metrics.addConnections(-1)
	}
	return removed
}

// lookup returns the live connection for session and launchID, or
// errUnavailable.
func (r *connectionRegistry) lookup(session, launchID string) (*registeredConnection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if connection := r.connections[session]; connection != nil && connection.launchID == launchID {
		return connection, nil
	}
	return nil, errUnavailable
}

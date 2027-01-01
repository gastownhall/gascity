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

	// publish, if set, runs inside the registry's critical section that makes
	// this connection current, and retire inside the one that removes it, so
	// what they update always agrees with the registry. Neither may block or
	// call back into the registry.
	publish func()
	retire  func()

	// calls is the session's dispatcher and generation the name it gave this
	// connection. publish sets generation, and neither changes afterwards.
	calls      *dispatcher
	generation uint64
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
	if connection.publish != nil {
		connection.publish()
	}
	r.mu.Unlock()
	// The meter and the superseded close may block, so both run unlocked.
	if old == nil {
		r.metrics.addConnections(1)
		return nil
	}
	r.metrics.addSupersede()
	old.close("superseded")
	return nil
}

// remove unregisters connection only if it is still the current one, so a
// stale connection's cleanup cannot evict its replacement.
func (r *connectionRegistry) remove(connection *registeredConnection) {
	r.mu.Lock()
	removed := false
	if connection != nil && r.connections[connection.session] == connection {
		delete(r.connections, connection.session)
		removed = true
		if connection.retire != nil {
			connection.retire()
		}
	}
	r.mu.Unlock()
	if removed {
		r.metrics.addConnections(-1)
	}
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

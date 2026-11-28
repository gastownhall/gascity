package extmsg

import "sync"

// AdapterKey uniquely identifies a registered transport adapter.
type AdapterKey struct {
	Provider  string
	AccountID string
}

// adapterRegistration is one registry entry: the transport adapter plus the
// gc command namespace its registration declared (empty when undeclared).
type adapterRegistration struct {
	adapter          TransportAdapter
	commandNamespace string
}

// AdapterRegistry is a concurrent-safe, ephemeral registry of transport
// adapters keyed by (Provider, AccountID). Created once per controller
// lifetime and not rebuilt on config hot-reload.
//
// Registrations are in-memory only and do not survive controller restarts.
// Out-of-process adapters must re-register on reconnect. Unregister does
// not drain in-flight operations; callers that hold adapter references may
// see connection errors if the external service is torn down immediately.
type AdapterRegistry struct {
	mu       sync.RWMutex
	adapters map[AdapterKey]adapterRegistration
}

// NewAdapterRegistry creates an empty adapter registry.
func NewAdapterRegistry() *AdapterRegistry {
	return &AdapterRegistry{
		adapters: make(map[AdapterKey]adapterRegistration),
	}
}

// Register adds or replaces an adapter for the given key without a command
// namespace; a replacement clears any namespace the prior registration of
// the key declared.
func (r *AdapterRegistry) Register(key AdapterKey, adapter TransportAdapter) {
	r.RegisterWithCommandNamespace(key, adapter, "")
}

// RegisterWithCommandNamespace adds or replaces an adapter for the given key
// together with the gc command namespace its conversations' reply
// instruction should name (`gc <commandNamespace> reply-current`). An empty
// commandNamespace means undeclared: the reminder falls back to the
// lowercased provider. The API edge validates the value
// (^[A-Za-z0-9][A-Za-z0-9._-]*$, at most 64 bytes) before it reaches the
// registry.
func (r *AdapterRegistry) RegisterWithCommandNamespace(key AdapterKey, adapter TransportAdapter, commandNamespace string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.adapters[key] = adapterRegistration{adapter: adapter, commandNamespace: commandNamespace}
}

// Unregister removes an adapter by key.
func (r *AdapterRegistry) Unregister(key AdapterKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.adapters, key)
}

// CommandNamespace returns the command namespace the adapter for the given
// key declared at registration, or "" for an unknown key or an undeclared
// namespace.
func (r *AdapterRegistry) CommandNamespace(key AdapterKey) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.adapters[key].commandNamespace
}

// Lookup returns the adapter for the given key, or nil if not registered.
func (r *AdapterRegistry) Lookup(key AdapterKey) TransportAdapter {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if entry, ok := r.adapters[key]; ok {
		return entry.adapter
	}
	return nil
}

// LookupByConversation finds the adapter for a ConversationRef by deriving
// the key from ref.Provider and ref.AccountID.
func (r *AdapterRegistry) LookupByConversation(ref ConversationRef) TransportAdapter {
	return r.Lookup(AdapterKey{Provider: ref.Provider, AccountID: ref.AccountID})
}

// List returns all registered adapter keys.
func (r *AdapterRegistry) List() []AdapterKey {
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := make([]AdapterKey, 0, len(r.adapters))
	for k := range r.adapters {
		keys = append(keys, k)
	}
	return keys
}

package extmsg

import "sync"

// AdapterKey uniquely identifies a registered transport adapter.
type AdapterKey struct {
	Provider  string
	AccountID string
}

// AdapterRegistry is a concurrent-safe, ephemeral registry of transport
// adapters keyed by (Provider, AccountID). Created once per controller
// lifetime and not rebuilt on config hot-reload.
//
// Registrations are in-memory only and do not survive controller restarts.
// Out-of-process adapters must re-register on reconnect. Unregister does
// not drain in-flight operations; callers that hold adapter references may
// see connection errors if the external service is torn down immediately.
//
// Each registration may carry the gc command namespace the city exposes the
// adapter's pack commands under (see RegisterWithCommandNamespace). It lives
// and dies with the registration that declared it.
//
// Every method takes its key in the form extmsg gives a conversation
// reference: the provider lowercased and trimmed, the account trimmed (see
// canonicalAdapterKey). Keys that differ only in provider case or
// surrounding space name one registration, so the adapter registered for
// slack/T1 serves a conversation whose provider is "Slack".
type AdapterRegistry struct {
	mu       sync.RWMutex
	adapters map[AdapterKey]adapterEntry
}

// adapterEntry is one registration: the adapter and the command namespace
// it declared, empty when it declared none.
type adapterEntry struct {
	adapter          TransportAdapter
	commandNamespace string
}

// canonicalAdapterKey returns key with its provider and account canonicalized
// as normalizeConversationRef canonicalizes a conversation's, so a
// registration and the conversations it serves share one key.
func canonicalAdapterKey(key AdapterKey) AdapterKey {
	ref := normalizeConversationRef(ConversationRef{Provider: key.Provider, AccountID: key.AccountID})
	return AdapterKey{Provider: ref.Provider, AccountID: ref.AccountID}
}

// NewAdapterRegistry creates an empty adapter registry.
func NewAdapterRegistry() *AdapterRegistry {
	return &AdapterRegistry{
		adapters: make(map[AdapterKey]adapterEntry),
	}
}

// Register adds or replaces an adapter for the given key with no declared
// command namespace, clearing any namespace an earlier registration of the
// key declared.
func (r *AdapterRegistry) Register(key AdapterKey, adapter TransportAdapter) {
	r.RegisterWithCommandNamespace(key, adapter, "")
}

// RegisterWithCommandNamespace adds or replaces the whole registration for
// the given key: the adapter and the gc command namespace (the city's import
// binding for the pack that ships the adapter's commands) under which member
// notices tell agents to reply. An empty commandNamespace declares none. The
// registry stores the value as given; the API edge validates it.
func (r *AdapterRegistry) RegisterWithCommandNamespace(key AdapterKey, adapter TransportAdapter, commandNamespace string) {
	key = canonicalAdapterKey(key)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.adapters[key] = adapterEntry{adapter: adapter, commandNamespace: commandNamespace}
}

// CommandNamespace returns the gc command namespace the registration for
// key declared, or "" when the key is not registered or declared none.
func (r *AdapterRegistry) CommandNamespace(key AdapterKey) string {
	key = canonicalAdapterKey(key)
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.adapters[key].commandNamespace
}

// Unregister removes an adapter by key.
func (r *AdapterRegistry) Unregister(key AdapterKey) {
	key = canonicalAdapterKey(key)
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.adapters, key)
}

// Lookup returns the adapter for the given key, or nil if not registered.
func (r *AdapterRegistry) Lookup(key AdapterKey) TransportAdapter {
	key = canonicalAdapterKey(key)
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.adapters[key].adapter
}

// LookupByConversation finds the adapter for a ConversationRef by deriving
// the key from ref.Provider and ref.AccountID.
func (r *AdapterRegistry) LookupByConversation(ref ConversationRef) TransportAdapter {
	return r.Lookup(AdapterKey{Provider: ref.Provider, AccountID: ref.AccountID})
}

// List returns all registered adapter keys, in canonical form.
func (r *AdapterRegistry) List() []AdapterKey {
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := make([]AdapterKey, 0, len(r.adapters))
	for k := range r.adapters {
		keys = append(keys, k)
	}
	return keys
}

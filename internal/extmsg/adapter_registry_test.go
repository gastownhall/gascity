package extmsg

import "testing"

// TestAdapterRegistryCommandNamespace covers the per-adapter command-namespace
// declaration (gastownhall/gascity#5166): a declaration reads back next to the
// same adapter a Lookup returns, a plain Register on the same key clears it
// (a declaration never outlives the registration that made it), Unregister
// clears the whole entry, and an unknown key reports none.
func TestAdapterRegistryCommandNamespace(t *testing.T) {
	key := AdapterKey{Provider: "slack", AccountID: "T1"}

	reg := NewAdapterRegistry()
	if got := reg.CommandNamespace(key); got != "" {
		t.Fatalf("CommandNamespace(unknown key) = %q, want \"\"", got)
	}

	adapter := newStubAdapter("slack-channel adapter", testConversationRef())
	reg.RegisterWithCommandNamespace(key, adapter, "slack-channel")
	if got := reg.CommandNamespace(key); got != "slack-channel" {
		t.Fatalf("CommandNamespace(declared) = %q, want slack-channel", got)
	}
	if lookup := reg.Lookup(key); lookup == nil || lookup.Name() != adapter.Name() {
		t.Fatalf("Lookup(declared) = %#v, want the adapter registered with the namespace", lookup)
	}

	reg.Register(key, adapter)
	if got := reg.CommandNamespace(key); got != "" {
		t.Fatalf("CommandNamespace after plain Register = %q, want \"\" (re-registering without a namespace clears it)", got)
	}
	if lookup := reg.Lookup(key); lookup == nil {
		t.Fatal("plain Register must keep the adapter itself")
	}

	reg.RegisterWithCommandNamespace(key, adapter, "slack-mini")
	if got := reg.CommandNamespace(key); got != "slack-mini" {
		t.Fatalf("CommandNamespace(re-declared) = %q, want slack-mini (replace wins)", got)
	}

	reg.Unregister(key)
	if got := reg.CommandNamespace(key); got != "" {
		t.Fatalf("CommandNamespace after Unregister = %q, want \"\"", got)
	}
	if lookup := reg.Lookup(key); lookup != nil {
		t.Fatalf("Lookup after Unregister = %#v, want nil", lookup)
	}
}

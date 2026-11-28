package extmsg

import "testing"

func TestAdapterRegistryCommandNamespace(t *testing.T) {
	key := AdapterKey{Provider: "slack", AccountID: "T1"}
	other := AdapterKey{Provider: "slack", AccountID: "T2"}
	adapter := NewHTTPAdapter("slack/T1", "", AdapterCapabilities{})

	reg := NewAdapterRegistry()
	if got := reg.CommandNamespace(key); got != "" {
		t.Fatalf("CommandNamespace(unregistered) = %q, want empty", got)
	}

	reg.RegisterWithCommandNamespace(key, adapter, "slack-channel")
	if got := reg.CommandNamespace(key); got != "slack-channel" {
		t.Fatalf("CommandNamespace after declaring = %q, want slack-channel", got)
	}
	if got := reg.Lookup(key); got != adapter {
		t.Fatalf("Lookup after declaring = %v, want the registered adapter", got)
	}
	if got := reg.CommandNamespace(other); got != "" {
		t.Fatalf("CommandNamespace(other key) = %q, want empty", got)
	}

	reg.Register(key, adapter)
	if got := reg.CommandNamespace(key); got != "" {
		t.Fatalf("CommandNamespace after plain Register = %q, want the declaration cleared", got)
	}

	reg.RegisterWithCommandNamespace(key, adapter, "slack-mini")
	reg.Unregister(key)
	if got := reg.CommandNamespace(key); got != "" {
		t.Fatalf("CommandNamespace after Unregister = %q, want empty", got)
	}
	if got := reg.Lookup(key); got != nil {
		t.Fatalf("Lookup after Unregister = %v, want nil", got)
	}
}

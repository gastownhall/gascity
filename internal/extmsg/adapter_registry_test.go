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

// The registry keys a registration as extmsg keys a conversation: the
// provider lowercased and trimmed, the account trimmed and case-sensitive.
// A key that differs only in provider case or surrounding space names the
// same registration, in every method.
func TestAdapterRegistryKeysRegistrationsLikeConversations(t *testing.T) {
	canonical := AdapterKey{Provider: "slack", AccountID: "T1"}
	variant := AdapterKey{Provider: "SLACK", AccountID: "T1 "}
	adapter := NewHTTPAdapter("slack/T1", "", AdapterCapabilities{})

	reg := NewAdapterRegistry()
	reg.RegisterWithCommandNamespace(AdapterKey{Provider: " Slack ", AccountID: " T1"}, adapter, "slack-channel")

	if got := reg.Lookup(variant); got != adapter {
		t.Fatalf("Lookup(%+v) = %v, want the adapter registered as \" Slack \"/\" T1\"", variant, got)
	}
	if got := reg.LookupByConversation(ConversationRef{Provider: "Slack", AccountID: "T1"}); got != adapter {
		t.Fatalf("LookupByConversation(Slack/T1) = %v, want the registered adapter", got)
	}
	if got := reg.CommandNamespace(variant); got != "slack-channel" {
		t.Fatalf("CommandNamespace(%+v) = %q, want slack-channel", variant, got)
	}
	if got := reg.List(); len(got) != 1 || got[0] != canonical {
		t.Fatalf("List() = %+v, want only the canonical key %+v", got, canonical)
	}
	caseVariantAccount := AdapterKey{Provider: "slack", AccountID: "t1"}
	if got := reg.Lookup(caseVariantAccount); got != nil {
		t.Fatalf("Lookup(%+v) = %v, want nil: account IDs stay case-sensitive", caseVariantAccount, got)
	}
	if got := reg.CommandNamespace(caseVariantAccount); got != "" {
		t.Fatalf("CommandNamespace(%+v) = %q, want empty: account IDs stay case-sensitive", caseVariantAccount, got)
	}

	reg.Register(variant, adapter)
	if got := reg.List(); len(got) != 1 {
		t.Fatalf("List() after re-registering a variant key = %+v, want the one registration replaced", got)
	}
	if got := reg.CommandNamespace(canonical); got != "" {
		t.Fatalf("CommandNamespace after plain Register of a variant key = %q, want the declaration cleared", got)
	}

	reg.Unregister(AdapterKey{Provider: "slack ", AccountID: "T1"})
	if got := reg.Lookup(canonical); got != nil {
		t.Fatalf("Lookup after Unregister of a variant key = %v, want nil", got)
	}
	if got := reg.List(); len(got) != 0 {
		t.Fatalf("List() after Unregister of a variant key = %+v, want empty", got)
	}
}

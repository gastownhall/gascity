package boxchannel

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestProtocolNegotiationPreservesDeclaredExecWithUnknownCapabilities(t *testing.T) {
	wire, err := json.Marshal(protocolDeclaration{Version: 0, Capabilities: []string{"future.capability", "proc.exec"}, Locality: "remote"})
	if err != nil {
		t.Fatal(err)
	}
	declaration, err := decodeProtocol(wire)
	if err != nil || declaration.Version != 0 || declaration.Locality != "remote" || !slices.Contains(declaration.Capabilities, "proc.exec") {
		t.Fatalf("version-0 negotiation discarded declared exec: %+v %v", declaration, err)
	}
}

func TestProtocolNegotiationRejectsMalformedDeclarations(t *testing.T) {
	for _, wire := range []string{"", "{", "null", "[]", "{}", `{"version":"zero","capabilities":["proc.exec"],"locality":"remote"}`, `{"version":0,"capabilities":true,"locality":"remote"}`} {
		if _, err := decodeProtocol([]byte(wire)); err == nil {
			t.Errorf("accepted malformed protocol declaration %q", wire)
		}
	}
}

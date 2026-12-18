package execenv

import (
	"reflect"
	"testing"
)

// The Beads Cloud guide's documented recipe, used literally (#10101 item 7).
const documentedTokenCommand = `api.gascity.com=curl -sS -f --max-time 10 -X POST https://api.gascity.com/sts/v0/key-token -H "@$HOME/.config/beads/beads-cloud.hdr" -d audience=beads --data-urlencode "scope=$BEADS_CLOUD_SCOPES"`

func TestTokenCommandReferencedVars(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command string
		want    []string
	}{
		{"documented recipe", documentedTokenCommand, []string{"HOME", "BEADS_CLOUD_SCOPES"}},
		{"braced and defaulted", `x=echo ${SCOPES} ${AUD:-beads} ${#LEN}`, []string{"SCOPES", "AUD", "LEN"}},
		{"deduplicated in order", `x=echo $B $A $B`, []string{"B", "A"}},
		{"single quotes are literal", `x=echo '$NOT_ME' "$ME"`, []string{"ME"}},
		{"single quote inside double quotes", `x=echo "it's $ME" $TOO`, []string{"ME", "TOO"}},
		{"escaped dollar is literal", `x=echo \$NOT_ME $ME`, []string{"ME"}},
		{"special parameters skipped", `x=echo $1 $? $$ $@ $# $(cat /f)`, nil},
		{"command substitution body scanned", `x=echo $(cat "$KEY_FILE")`, []string{"KEY_FILE"}},
		{"no host part still scans", `echo $ONLY`, []string{"ONLY"}},
		{"empty", ``, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := TokenCommandReferencedVars(tc.command); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("TokenCommandReferencedVars(%q) = %#v, want %#v", tc.command, got, tc.want)
			}
		})
	}
}

func TestTokenCommandReferencesHome(t *testing.T) {
	for _, tc := range []struct {
		command string
		want    bool
	}{
		{documentedTokenCommand, true},
		{`x=cat ${HOME}/k`, true},
		{`x=cat ~/k`, true},
		{`x=cat -H @~/k`, false},
		{`x=cat "~/k"`, false},
		{`x=cat '$HOME/k'`, false},
		{`x=cat /home/op/k`, false},
		{`x=cat a ~/k`, true},
	} {
		if got := TokenCommandReferencesHome(tc.command); got != tc.want {
			t.Errorf("TokenCommandReferencesHome(%q) = %v, want %v", tc.command, got, tc.want)
		}
	}
}

// Forwarding is an allow-list of operator-chosen BEADS_* names (#10101 item 7
// review): the Beads Cloud recipe's $BEADS_CLOUD_SCOPES travels; a secret, a
// proxy or a runtime control a command happens to name never does.
func TestTokenCommandForwardable(t *testing.T) {
	for name, want := range map[string]bool{
		"BEADS_CLOUD_SCOPES":  true,
		"BEADS_CLOUD_AUD":     true,
		"BEADS_CLIENT_ID":     true,
		"BEADS_cloud_scopes":  true,
		"BEADS_CLOUD_KEY":     false, // secret-shaped segment
		"BEADS_CLIENT_KEY":    false,
		"BEADS_CLOUD_API_KEY": false, // IsSensitiveKey
		"BEADS_CLIENT_SECRET": false,
		"BEADS_SESSION":       false,
		// Upper-cased, substring segment matching (#10117 delta review).
		"BEADS_CREDS":          false,
		"BEADS_cloud_key":      false,
		"BEADS_Cloud_Pass":     false,
		"BEADS_JWT":            false,
		"BEADS_APIKEY":         false,
		"BEADS_BEARER":         false,
		"BEADS_PW":             false,
		"BEADS_CLOUD_PIN":      false,
		"BEADS_OTP":            false,
		"BEADS_PRIVATE_DATA":   false,
		"BEADS_CLOUD_AUDIENCE": true,
		"BEADS_CLOUD_URL":      true,
		"HTTPS_PROXY":          false, // not BEADS_*
		"https_proxy":          false,
		"NODE_OPTIONS":         false,
		"MY_AUDIENCE":          false,
		"HOME":                 false, // pinned separately, never forwarded as-is
		"PATH":                 false,
		"IFS":                  false,
		"BASH_ENV":             false,
		"LD_PRELOAD":           false,
		"GC_CITY":              false,
		// bd v1.4.0's own keys: credential, command, redirect, output, Dolt.
		"BEADS_DIR":                     false,
		"BEADS_DB":                      false,
		"BEADS_ACTOR":                   false,
		"BEADS_CREDENTIALS_FILE":        false,
		"BEADS_CENTRAL_CONFIG":          false,
		"BEADS_METRICS_ENDPOINT":        false,
		"BEADS_DOLT_CREDENTIAL_COMMAND": false,
		"BEADS_DOLT_SERVER_PORT":        false,
		"BEADS_HTTP_TOKEN":              false,
		"BEADS_HTTP_ALLOW_INSECURE":     false,
		"BEADS_PROXIED_SERVER_LOG":      false,
		"BEADS_TEST_MODE":               false,
		"BEADS_":                        false,
		"":                              false,
	} {
		if got := TokenCommandForwardable(name); got != want {
			t.Errorf("TokenCommandForwardable(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestTokenCommandForwardedEnv(t *testing.T) {
	ambient := map[string]string{
		"HOME":                "/home/op",
		"BEADS_CLOUD_SCOPES":  "beads:issues.read beads:issues.write",
		"BEADS_CLOUD_API_KEY": "sekrit",
		"EMPTY":               "",
	}
	getenv := func(key string) string { return ambient[key] }
	ambient["BEADS_CLOUD_KEY"] = "sk-live"
	ambient["HTTPS_PROXY"] = "http://user:pw@proxy:3128"
	ambient["NODE_OPTIONS"] = "--require /tmp/x.js"
	got := TokenCommandForwardedEnv(`h=echo $HOME $BEADS_CLOUD_SCOPES $BEADS_CLOUD_API_KEY $BEADS_CLOUD_KEY $HTTPS_PROXY $NODE_OPTIONS $EMPTY $UNSET`, getenv)
	want := map[string]string{"BEADS_CLOUD_SCOPES": "beads:issues.read beads:issues.write"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("TokenCommandForwardedEnv = %#v, want %#v", got, want)
	}
	if got := TokenCommandForwardedEnv("", getenv); len(got) != 0 {
		t.Fatalf("empty command forwarded %#v", got)
	}
}

func TestPinTokenCommandHome(t *testing.T) {
	if got := PinTokenCommandHome("", "/home/op"); got != "" {
		t.Fatalf("empty value changed: %q", got)
	}
	if got := PinTokenCommandHome("h=echo hi", ""); got != "h=echo hi" {
		t.Fatalf("empty home changed value: %q", got)
	}
	if got := PinTokenCommandHome("unscoped command", "/home/op"); got != "unscoped command" {
		t.Fatalf("unscoped value (bd refuses it) changed: %q", got)
	}
	got := PinTokenCommandHome("api.example.com:443=echo hi", "/home/o'p")
	want := `api.example.com:443=HOME='/home/o'\''p'; export HOME; echo hi`
	if got != want {
		t.Fatalf("PinTokenCommandHome = %q, want %q", got, want)
	}
}

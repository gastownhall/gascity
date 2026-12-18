package execenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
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

func TestTokenCommandForwardable(t *testing.T) {
	for name, want := range map[string]bool{
		"BEADS_CLOUD_SCOPES":     true,
		"MY_AUDIENCE":            true,
		"HOME":                   false, // pinned separately, never forwarded as-is
		"PATH":                   false,
		"IFS":                    false,
		"ENV":                    false,
		"BASH_ENV":               false,
		"LD_PRELOAD":             false,
		"DYLD_INSERT_LIBRARIES":  false,
		"GC_CITY":                false,
		"BEADS_DIR":              false,
		"BEADS_DOLT_SERVER_PORT": false,
		"BEADS_HTTP_TOKEN":       false, // the credential ladder keys travel on their own
		"BEADS_CLOUD_API_KEY":    false, // sensitive: never forwarded implicitly
		"MY_SECRET":              false,
		"lower_ok":               true,
		"1BAD":                   false,
		"":                       false,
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
	got := TokenCommandForwardedEnv(`h=echo $HOME $BEADS_CLOUD_SCOPES $BEADS_CLOUD_API_KEY $EMPTY $UNSET`, getenv)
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

// TestPinnedTokenCommandSeesRealHomeUnderSandboxHome runs the pinned command
// the way bd 1.4.0 does (`sh -c <command>`, internal/creds/command.go) with
// HOME set to a city directory, as a gate does, and asserts the documented
// recipe's $HOME, ~ and forwarded variable resolve to the operator's values.
func TestPinnedTokenCommandSeesRealHomeUnderSandboxHome(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	realHome := filepath.Join(t.TempDir(), "real home")
	city := t.TempDir()
	if err := os.MkdirAll(filepath.Join(realHome, ".config", "beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realHome, ".config", "beads", "beads-cloud.hdr"), []byte("hdr-ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	value := `127.0.0.1=cat "$HOME/.config/beads/beads-cloud.hdr"; cat ~/.config/beads/beads-cloud.hdr; printf ' %s' "$BEADS_CLOUD_SCOPES"`
	forwarded := TokenCommandForwardedEnv(value, func(key string) string {
		if key == "BEADS_CLOUD_SCOPES" {
			return "beads:issues.read"
		}
		return ""
	})
	pinned := PinTokenCommandHome(value, realHome)
	_, command, _ := strings.Cut(pinned, "=")
	cmd := exec.Command("sh", "-c", command)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + city}
	for key, val := range forwarded {
		cmd.Env = append(cmd.Env, key+"="+val)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pinned command failed: %v: %s", err, out)
	}
	if got, want := string(out), "hdr-okhdr-ok beads:issues.read"; got != want {
		t.Fatalf("pinned command output = %q, want %q", got, want)
	}
}

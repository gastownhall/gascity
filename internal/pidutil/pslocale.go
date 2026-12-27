package pidutil

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
)

// utf8Locales are the UTF-8 locales a ps command line is read under, the
// spellings `locale -a` gives them on macOS and on glibc hosts.
var utf8Locales = map[string]bool{
	"C.UTF-8":     true,
	"C.utf8":      true,
	"en_US.UTF-8": true,
	"en_US.utf8":  true,
}

var (
	utf8LocaleOnce  sync.Once
	utf8LocaleValue string
)

// UseUTF8Locale makes cmd, a ps that prints command lines, run under a UTF-8
// locale. ps renders a non-ASCII byte by the locale's character set: under C
// or an unset LANG, macOS prints "é" as "M-CM-)" and procps prints "?", so the
// output no longer matches a path as written. The first UTF-8 locale the host
// lists is used; with none, cmd keeps the caller's locale.
func UseUTF8Locale(cmd *exec.Cmd) {
	loc := utf8Locale()
	if loc == "" {
		return
	}
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	// exec keeps the last value of a repeated key, so this LC_ALL wins.
	env = append(slices.Clip(env), "LC_ALL="+loc)
	cmd.Env = env
}

// utf8Locale returns the first UTF-8 locale `locale -a` lists, or "" when it
// lists none or cannot be run. The host's locales do not change while gc
// runs, so the answer is read once.
func utf8Locale() string {
	utf8LocaleOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), psTimeout())
		defer cancel()
		out, err := exec.CommandContext(ctx, "locale", "-a").Output()
		if err != nil {
			return
		}
		utf8LocaleValue = pickUTF8Locale(string(out))
	})
	return utf8LocaleValue
}

// pickUTF8Locale returns the first locale in a `locale -a` listing that is one
// of utf8Locales, or "".
func pickUTF8Locale(listing string) string {
	for _, loc := range strings.Fields(listing) {
		if utf8Locales[loc] {
			return loc
		}
	}
	return ""
}

package config

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/shellquote"
)

// This file reads the command lines somebody writes, as a provider's command or an
// agent's start_command. They are shell text, and gc reads no shell but a closed list
// of forms, the plain lines: it takes flags out of one and adds others, and every word
// that stays keeps its text. Any other line is opaque. It runs as written, with what gc
// adds behind it. A permission flag spelled anywhere in it, in quotes and comments too,
// only ever holds the built-in default back: it never proves that the program gets it.

type lineKind int

const (
	unreadLine lineKind = iota // empty, or of a provider without permission flags
	plainLine
	fixedLine // nothing gc adds reaches the program: a shell runs it in a script
	opaqueLine
)

const (
	lineVariable = `\$(?:[A-Za-z_]\w*|\{[A-Za-z_]\w*\})`
	barePiece    = `[\pL\pM\pN_@%+=:,./~-]|\{\{\.\w+\}\}|` + lineVariable
	wordPiece    = `(?:` + barePiece + `|'[^']*'|"(?:[^"$\\` + "`" + `]|` + lineVariable + `)*")`
	plainWord    = `(?:` + wordPiece + `(?:#|` + wordPiece + `)*|[\[\]])`
	plainCommand = `[ \t]*` + plainWord + `(?:[ \t]+` + plainWord + `)*[ \t]*`
)

var (
	// plainText matches one simple command, or several joined by ";" or "&&", of bare
	// and simply quoted words. readLine has the rest of what makes a line plain, and
	// plainStart matches as much of any line.
	plainText  = regexp.MustCompile(`^\s*` + plainCommand + `(?:(?:;|&&)` + plainCommand + `)*\s*$`)
	plainStart = regexp.MustCompile(`^\s*` + plainCommand + `(?:(?:;|&&)` + plainCommand + `)*`)
	// bareWords matches a word that is the same words when a shell reads it again.
	bareWords = regexp.MustCompile(`^(?:[ \t]|(?:` + barePiece + `)(?:#|` + barePiece + `)*)*$`)
	// lineToken matches the words and joints of such a line, and the args gc quoted.
	lineToken = regexp.MustCompile(`;|&&|(?:'[^']*'|"(?:[^"\\]|\\.)*"|\\.|[^\s;&'"\\])+`)
	// scriptFlag matches a shell's -c, alone or among other one-letter flags, and
	// valueFlag the options of a shell that take a value.
	scriptFlag = regexp.MustCompile(`^-[A-Za-z]*c[A-Za-z]*$`)
	valueFlag  = regexp.MustCompile(`^(?:[-+][A-Za-z]*[oO]|--rcfile|--init-file)$`)
	// flagStart matches a dash that does not go on with a word.
	flagStart = regexp.MustCompile(`\B-`)
	// rawText drops what quotes, reads a command in backquotes like "$(", and marks where
	// a command ends.
	rawText = strings.NewReplacer(`$"`, "", `$'`, "", `"`, "", `'`, "", `\`, "", "`", " $ ", " = ", "=",
		";", " ; ", "&", " ; ", "|", " ; ", "(", " ; ", ")", " ; ", "<", " ", ">", " ", ",", " ", "[", " ", "]", " ")
)

// commandLine is what gc makes of a command line.
type commandLine struct {
	kind  lineKind
	why   string          // it is opaque
	named bool            // it names the provider's program
	flags []permissionArg // what the program gets, unless the line is opaque
	hits  []permissionArg // what is spelled in an opaque line, which proves nothing
	aside []permissionArg // what is spelled for somebody else, which only holds the default back
}

func (l commandLine) all() []permissionArg { return slices.Concat(l.flags, l.hits) }

// closed reports whether gc adds no permission flag: the line has one that gc can
// neither read nor replace, and a CLI may refuse the two together.
func (l commandLine) closed() bool {
	return l.kind == opaqueLine && len(l.hits) > 0 || l.kind == fixedLine && len(l.flags) > 0
}

// add puts args into command, a launch of the line: behind it, or in front of the "--"
// behind which the program reads no flags.
func (l commandLine) add(command string, args []string) string {
	at := -1
	if _, words, _ := lastCommand(command); l.kind == plainLine {
		at = slices.Index(words, "--")
	}
	return insertArgs(command, at, args)
}

// readLine reads a command line and the args behind it. One that plainText matches is
// opaque all the same when gc cannot tell what the program gets:
//
//   - several commands, of which the last does not name the program, or one in front of
//     it names it too or has a permission flag;
//   - a permission flag quoted in a longer word in front of the program, or where the
//     line does not name it ("ssh host 'codex -s read-only'"): somebody else reads it;
//   - a flag at the end of the line, whose value is among the args;
//   - more than bare words in quotes, behind a launcher whose words a shell reads again
//     ("ssh host codex --note 'x; y'");
//   - a "--" that may be a launcher's ("aimux run codex -- resume x");
//   - an opaque script, or a "-c" that may not be a shell's.
func (p *permissionProfile) readLine(line string, args ...string) commandLine {
	texts, words, starts := lastCommand(line)
	words = append(words, args...)
	program, first := p.programIndex(words)
	front, l := words, commandLine{kind: plainLine, named: program >= 0}
	if program >= 0 {
		front = words[:program]
	}
	opaque := func(is bool, why string) {
		if is && l.kind != opaqueLine {
			l.kind, l.why = opaqueLine, why
		}
	}

	if script, unsure := scriptIndex(front); !plainText.MatchString(line) {
		opaque(true, fmt.Sprintf("it is more than plain words from %.20q on", line[len(plainStart.FindString(line)):]))
		if p.mentions(line) {
			l.named, front = true, nil
		}
	} else {
		if script >= 0 {
			if l = p.readLine(words[script]); l.kind != opaqueLine {
				l.kind = fixedLine
			}
			front = words[:script]
			l.aside = p.spelled(strings.Join(slices.Concat(front, []string{";"}, words[script+1:]), " "))
			opaque(unsure, "its -c may not be that of a shell")
		} else {
			taken, _ := p.split(nil, words)
			for _, flag := range taken {
				if end := flag.at + len(flag.args); flag.at < len(texts) && (end > len(texts) || flag.cut) {
					opaque(true, "its last flag takes its value from the args")
				} else if end <= len(texts) {
					flag.text = strings.Join(texts[flag.at:end], " ")
					l.flags = append(l.flags, flag)
				}
			}
			// A flag of a launcher, or behind the program's own "--".
			l.aside = slices.DeleteFunc(p.read(words[:max(program, 0)]), func(arg permissionArg) bool { return !arg.isFlag() || !arg.listed() })
			if at := slices.Index(words, "--"); first && at >= 0 {
				l.aside = append(l.aside, slices.DeleteFunc(p.read(words[at+1:]), func(arg permissionArg) bool { return !arg.isFlag() || arg.bypass && arg.shared })...)
			}
		}
		ahead := line[:starts[0]]
		again := func(word string) bool {
			return slices.Contains([]string{"eval", "ssh", "autossh", "watch", "tmux", "parallel"}, path.Base(word))
		}
		opaque(slices.Contains(words, "--") && !first, `its "--" may be that of a launcher`)
		opaque(strings.TrimSpace(ahead) != "" && !l.named, "its last command does not name the program")
		opaque(p.mentions(ahead) || slices.ContainsFunc(p.spelled(ahead), permissionArg.listed), "a command in front of its last one names the program or has a permission flag")
		opaque(slices.ContainsFunc(front, again) && slices.ContainsFunc(words, func(word string) bool { return !bareWords.MatchString(word) }), "a shell reads its quoted words again")
	}
	for i, word := range front {
		if hits := p.within(word); len(hits) > 0 {
			l.aside = append(l.aside, hits...)
			opaque(i < len(texts) && texts[i] != word, "a permission flag stands in its quotes, in front of the program or for another one")
		}
	}
	if l.kind == opaqueLine {
		l.flags, l.hits = nil, slices.Concat(p.spelled(line, args...), l.hits, l.flags)
	}
	return l
}

// programIndex returns where args name the provider's program, or -1, and whether it is
// the command they start. Its name, or a path that ends in it, does so but behind a flag
// ("--profile codex", "-C /src/codex") and behind cd. "exec", "env" and assignments may
// stand before the start.
func (p *permissionProfile) programIndex(args []string) (at int, first bool) {
	start := slices.IndexFunc(args, func(arg string) bool { return arg != "exec" && arg != "env" && !assigns(arg) })
	for i, arg := range args {
		if path.Base(arg) == p.program && !assigns(arg) && (i == 0 || args[i-1] == "--" || args[i-1] != "cd" && !strings.HasPrefix(args[i-1], "-")) {
			return i, i == start
		}
	}
	return -1, false
}

// assigns reports whether a word is an assignment ("A=b").
func assigns(word string) bool {
	name, _, ok := strings.Cut(word, "=")
	return ok && !strings.ContainsAny(name, "-/")
}

// scriptIndex returns where words have the script that a known shell runs, or -1. unsure
// says that the shell's name may be the value of the flag in front of it.
func scriptIndex(words []string) (at int, unsure bool) {
	for shell, word := range words {
		if assigns(word) || !slices.Contains([]string{"sh", "bash", "zsh", "dash", "ksh"}, path.Base(word)) {
			continue
		}
		for i := shell + 1; i < len(words)-1 && strings.IndexAny(words[i], "-+") == 0; i++ {
			if scriptFlag.MatchString(words[i]) {
				return i + 1, shell > 0 && strings.HasPrefix(words[shell-1], "-")
			}
			if valueFlag.MatchString(words[i]) {
				i++
			}
		}
	}
	return -1, false
}

// mentions is programIndex for a text that gc does not read.
func (p *permissionProfile) mentions(text string) bool {
	at, _ := p.programIndex(rawWords(strings.ReplaceAll(text, "\n", ";")))
	return at >= 0
}

// within returns the permission flags spelled in a word that is more than one flag,
// such as a script for another shell.
func (p *permissionProfile) within(word string) []permissionArg {
	if flag, _ := p.readFirst([]string{word}); flag.isFlag() && !strings.ContainsAny(word, " \t\r\n") {
		return nil
	}
	return p.spelled(word)
}

// spelled returns the permission flags spelled anywhere in a text, as if nothing in it
// were quoted or a comment. The key of a config assignment ("sandbox_mode=x") counts
// without the flag, which may take it from a variable. behind is what follows the text.
func (p *permissionProfile) spelled(text string, behind ...string) []permissionArg {
	var hits []permissionArg
	words := rawWords(text)
	for i, word := range words {
		var found [][]string
		for _, at := range flagStart.FindAllStringIndex(word, -1) {
			found = append(found, slices.Concat([]string{word[at[0]:]}, words[i+1:min(i+2, len(words))], behind))
		}
		for _, setting := range p.Settings {
			for _, flag := range setting.Flags {
				if at := strings.Index(word, flag.Key+"="); at >= 0 && flag.Key != "" {
					found = append(found, []string{flag.Name, word[at:]})
				}
			}
		}
		for _, args := range found {
			if hit := p.read(args)[0]; hit.isFlag() && hit.known() && !hit.cut {
				hits = append(hits, hit)
				break
			}
		}
	}
	return hits
}

// rawWords splits a text into words, as if nothing in it were quoted.
func rawWords(text string) []string {
	words := strings.Fields(rawText.Replace(text))
	for i, word := range words {
		if !strings.Contains(word, "{") {
			words[i] = strings.TrimRight(word, "}") // the end of "${ARGS:--s read-only}"
		}
	}
	return words
}

// lastCommand returns the last command of a plain line, or of one that gc put together
// from a plain line: the text of its words, what a program gets for them, but for the
// variables, and where they start.
func lastCommand(line string) (texts, words []string, starts []int) {
	for _, at := range lineToken.FindAllStringIndex(line, -1) {
		if text := line[at[0]:at[1]]; text == ";" || text == "&&" {
			texts, words, starts = nil, nil, nil
		} else {
			texts, words, starts = append(texts, text), append(words, strings.Join(shellquote.Split(text), " ")), append(starts, at[0])
		}
	}
	return texts, words, starts
}

// keepWords returns a line with only those words of its last command that keep
// returns, which are some of them in their order. They keep their text.
func keepWords(line string, keep func(words []string) []string) string {
	_, words, starts := lastCommand(line)
	if len(words) == 0 {
		return line
	}
	kept, out, starts := keep(words), line[:starts[0]], append(starts, len(line))
	for i, word := range words {
		if len(kept) > 0 && word == kept[0] {
			kept, out = kept[1:], out+line[starts[i]:starts[i+1]]
		}
	}
	return strings.TrimRight(out, " \t\r\n")
}

// insertArgs puts args, quoted for a shell, in front of a word of the last command of
// a line, or behind the line when the command has no such word.
func insertArgs(line string, at int, args []string) string {
	text := strings.Join(args, " ")
	if text == "" {
		return line
	}
	if _, _, starts := lastCommand(line); at >= 0 && at < len(starts) {
		return line[:starts[at]] + text + " " + line[starts[at]:]
	}
	return line + " " + text
}

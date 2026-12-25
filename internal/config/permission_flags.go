package config

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/gastownhall/gascity/internal/shellquote"
	workerbuiltin "github.com/gastownhall/gascity/internal/worker/builtin"
)

// This file reads permission and sandbox flags out of the words of a command, in
// every spelling a provider CLI accepts. command_line.go finds those words in a line,
// and permission_settings.go decides what a launch makes of the flags.

// permissionProfile is a built-in provider's permission flags and the name of
// its program.
type permissionProfile struct {
	*workerbuiltin.PermissionFlags
	program string
}

// permissionProfileFor returns the permission profile of a built-in provider
// family, or nil when it declares none.
func permissionProfileFor(family string) *permissionProfile {
	program, flags := workerbuiltin.ProviderPermissionFlags(family)
	if flags == nil {
		return nil
	}
	return &permissionProfile{PermissionFlags: flags, program: program}
}

// permissionArg is one permission flag with its value, or a single argument
// that is not a permission flag. The bypass flag has no setting.
type permissionArg struct {
	args    []string
	text    string // args as written, quoted for a shell
	at      int    // where args start in the args it was read from
	bypass  bool
	setting *workerbuiltin.PermissionSetting
	value   string
	shared  bool // other programs have the flag too
	apart   bool // the CLI refuses it beside the bypass
	cut     bool // it ends the args it was read from, without the value it takes
}

func (a permissionArg) isFlag() bool { return a.bypass || a.setting != nil }

// listed reports whether the flag cannot be another program's, wherever it stands.
func (a permissionArg) listed() bool {
	return !a.shared || a.setting != nil && slices.Contains(a.setting.Values, a.value)
}

// known is listed for where a value that only the shell knows counts too. A path is no
// value of a permission flag ("[ -s $DIR/env ]").
func (a permissionArg) known() bool {
	return a.listed() || strings.HasPrefix(a.value, "$") && !strings.Contains(a.value, "/")
}

// restricts reports whether the flag takes something away from the session.
func (a permissionArg) restricts() bool {
	return a.setting != nil && (a.value != a.setting.Open || a.setting.Open == "")
}

// open reports whether the flag takes nothing away: it is the bypass, or has the
// value the bypass stands for.
func (a permissionArg) open() bool { return a.bypass || a.setting != nil && !a.restricts() }

// undone reports whether one of two flags is the bypass and the other a
// restriction, which the CLI would then ignore.
func (a permissionArg) undone(b permissionArg) bool {
	return a.bypass && b.restricts() || b.bypass && a.restricts()
}

// same reports whether two flags say the same.
func (a permissionArg) same(b permissionArg) bool {
	return a.isFlag() && a.bypass == b.bypass && a.setting == b.setting && a.value == b.value
}

// differs reports whether two flags give one setting different values.
func (a permissionArg) differs(b permissionArg) bool {
	return a.setting != nil && a.setting == b.setting && a.value != b.value
}

// bypassSetting names the bypass flags where no option in the schema passes
// them.
const bypassSetting = "bypass"

// option is the key a permission flag is kept under: the option in schema with a
// choice that sets what the flag sets and nothing more, or else the name of the
// setting.
func (p *permissionProfile) option(schema []ProviderOption, flag permissionArg) string {
	for _, opt := range schema {
		for _, choice := range opt.Choices {
			var sets []permissionArg
			for _, arg := range p.read(choice.FlagArgs) {
				if arg.isFlag() {
					sets = append(sets, arg)
				}
			}
			if len(sets) == 1 && sets[0].setting == flag.setting {
				return opt.Key
			}
		}
	}
	if flag.bypass {
		return bypassSetting
	}
	return flag.setting.Name
}

// read splits args into permission flags and everything else, in order.
func (p *permissionProfile) read(args []string) []permissionArg {
	var out []permissionArg
	for at := 0; at < len(args); {
		arg, n := p.readFirst(args[at:])
		end := min(at+n, len(args))
		arg.args, arg.at, arg.cut = args[at:end:end], at, at+n > len(args)
		arg.text = shellquote.Join(arg.args)
		out = append(out, arg)
		at += n
	}
	return out
}

// readTexts is read for flags as they are kept, each as its author wrote it.
func (p *permissionProfile) readTexts(texts []string) []permissionArg {
	flags := make([]permissionArg, 0, len(texts))
	for _, text := range texts {
		args := shellquote.Split(text)
		flag, _ := p.readFirst(args)
		flag.args, flag.text = args, text
		flags = append(flags, flag)
	}
	return flags
}

// flagText returns flags as written.
func flagText(flags []permissionArg) string {
	texts := make([]string, 0, len(flags))
	for _, flag := range flags {
		texts = append(texts, flag.text)
	}
	return strings.Join(texts, " ")
}

// readFirst reads the first of args, with its value when it is a permission
// flag, and returns how many elements of args that takes.
func (p *permissionProfile) readFirst(args []string) (permissionArg, int) {
	if slices.Contains(p.BypassFlags, args[0]) {
		return permissionArg{bypass: true}, 1
	}
	if slices.Contains(p.SharedBypassFlags, args[0]) {
		return permissionArg{bypass: true, shared: true}, 1
	}
	for i := range p.Settings {
		setting := &p.Settings[i]
		for _, flag := range setting.Flags {
			value, n := flagValue(args, flag.Name)
			if n == 0 {
				continue
			}
			if flag.Key != "" {
				key, assigned, _ := strings.Cut(value, "=")
				if strings.TrimSpace(key) != flag.Key {
					continue
				}
				value = strings.Trim(strings.TrimSpace(assigned), `"'`)
			}
			return permissionArg{setting: setting, value: value, shared: flag.Shared, apart: flag.NotBesideBypass}, n
		}
	}
	return permissionArg{}, 1
}

// flagValue reads the flag called name at the start of args, in the forms a CLI
// accepts: "--flag value", "--flag=value" and, for a one-letter flag, "-fvalue".
// n is how many elements of args it takes, also when its value is missing: 0 when args
// starts with something else.
func flagValue(args []string, name string) (value string, n int) {
	if args[0] == name {
		if len(args) > 1 {
			value = args[1]
		}
		return value, 2
	}
	rest, ok := strings.CutPrefix(args[0], name)
	if !ok {
		return "", 0
	}
	if value, ok := strings.CutPrefix(rest, "="); ok {
		return value, 1
	}
	if len(name) == len("-f") {
		return rest, 1
	}
	return "", 0
}

// split takes the permission flags out of args. before is the part of the
// command line in front of args. Flags in front of the provider's program
// belong to the launcher that starts it ("aimux run -s fast codex") and stay
// in rest. So does one that may belong to a launcher where the line does not
// name the program for certain (permissionArg.known). Behind the "--" of a program
// that the line starts itself nothing is a flag.
func (p *permissionProfile) split(before, args []string) (flags []permissionArg, rest []string) {
	return p.take(before, args, permissionArg.isFlag)
}

// take is split for the arguments that match.
func (p *permissionProfile) take(before, args []string, match func(permissionArg) bool) (taken []permissionArg, rest []string) {
	if p == nil || args == nil {
		return nil, args
	}
	words := slices.Concat(before, args)
	program, first := p.programIndex(words)
	start, end := max(program+1, len(before)), len(words)
	if at := slices.Index(words[program+1:], "--"); first && at >= 0 {
		end = max(start, program+1+at)
	}
	rest = append(make([]string, 0, len(args)), words[len(before):start]...)
	for _, arg := range p.read(words[start:end]) {
		if match(arg) && (program >= 0 || arg.known()) {
			arg.at += start - len(before)
			taken = append(taken, arg)
			continue
		}
		rest = append(rest, arg.args...)
	}
	return taken, append(rest, words[end:]...)
}

// without returns args without the permission flags.
func (p *permissionProfile) without(args []string) []string {
	_, rest := p.split(nil, args)
	return rest
}

// programFamily names the built-in provider whose program a command line runs, ""
// when it is none with a permission profile. An opaque line runs one it mentions.
func programFamily(line string) string {
	for _, family := range BuiltinProviderOrder() {
		if p := permissionProfileFor(family); p != nil && p.readLine(line).named {
			return family
		}
	}
	return ""
}

// recordFlags records in optionFlags the permission flags in a provider layer's
// launch fields that option values cannot carry, as written, under the option
// they set. There they are a setting of the layer like its option_defaults: a
// more specific layer's args cannot drop them, and CLI, ACP and resume launches
// all pass them. The fields keep the flags too, for whoever runs the bare
// command; a launch strips them before it adds the options. parent is the merged
// spec the layer goes over, schema the options in force at the layer.
func (p *permissionProfile) recordFlags(spec, parent ProviderSpec, schema []ProviderOption) ProviderSpec {
	if p == nil {
		return spec
	}
	line, args := cmp.Or(spec.Command, parent.Command), spec.Args
	_, command, _ := lastCommand(line)
	if args == nil {
		args = parent.Args
		command = append(command, args...)
	}
	flags, _ := p.split(command, slices.Concat(spec.Args, spec.ArgsAppend))
	// What is not in the layer's args is in its command, or in a script it hands a
	// shell. Of an opaque line nothing is known.
	inLine := func(line string, args []string, wroteLine, wroteArgs bool) []permissionArg {
		if l := p.readLine(line, args...); wroteLine || l.kind == fixedLine && wroteArgs {
			return l.flags
		}
		return nil
	}
	inCommand := inLine(line, slices.Concat(args, spec.ArgsAppend), spec.Command != "", spec.Args != nil)
	read, ok := p.schemaReads(schema, spec.OptionDefaults, flags, spec.Args, spec.ArgsAppend)
	if slices.ContainsFunc(inCommand, func(a permissionArg) bool { return slices.ContainsFunc(flags, a.differs) }) {
		read, ok = nil, false // kept beside each other the two contradict
	}
	if spec.readFlags = read; ok {
		flags = nil
	} else {
		// Normalization must not read an option value out of some of them.
		declared := declaredFlag(schema)
		_, spec.ArgsAppend = p.take(append(command, spec.Args...), spec.ArgsAppend, declared)
		_, spec.Args = p.take(command, spec.Args, declared)
	}

	// Normalization reads no option values out of the other launch fields.
	acpLine := cmp.Or(spec.ACPCommand, parent.ACPCommand, line)
	inACPCommand := inLine(acpLine, spec.ACPArgs, spec.ACPCommand != "", spec.ACPArgs != nil)
	_, command, _ = lastCommand(acpLine)
	inACPArgs, _ := p.split(command, spec.ACPArgs)

	spec.optionFlags = p.byOption(schema, slices.Concat(inCommand, flags, inACPCommand, inACPArgs))
	return spec
}

// declaredFlag matches the permission flags a choice in schema declares in that
// spelling, which normalization strips from args.
func declaredFlag(schema []ProviderOption) func(permissionArg) bool {
	declared := CollectAllSchemaFlags(schema)
	return func(arg permissionArg) bool {
		return arg.isFlag() && len(stripArgsSlice(arg.args, declared, schema, nil)) == 0
	}
}

// byOption groups permission flags, as written, by the option they set.
func (p *permissionProfile) byOption(schema []ProviderOption, flags []permissionArg) map[string][]string {
	if len(flags) == 0 {
		return nil
	}
	grouped := make(map[string][]string)
	for _, flag := range flags {
		option := p.option(schema, flag)
		grouped[option] = append(grouped[option], flag.text)
	}
	return grouped
}

// schemaReads reports whether normalizing args reads all of flags, the
// permission flags in them, into option values, and which into which. It does
// not when no choice declares the spelling, when the flag is one group of a
// choice that passes several, when the args select the bypass beside a
// restriction, or when two flags give one setting different values. defaults are
// the option_defaults of the same layer: args override them, but across the
// unrestricted mode neither may win quietly, so then too the flags are kept apart.
func (p *permissionProfile) schemaReads(schema []ProviderOption, defaults map[string]string, flags []permissionArg, args ...[]string) (read map[string][]string, ok bool) {
	if len(flags) == 0 {
		return nil, true
	}
	if slices.ContainsFunc(flags, func(a permissionArg) bool { return slices.ContainsFunc(flags, a.differs) }) {
		return nil, false
	}
	selected := make(map[string]string)
	for _, list := range args {
		inferChoicesFromArgs(schema, list, selected)
	}
	passes := make(map[string][]permissionArg)
	for _, opt := range schema {
		value, ok := selected[opt.Key]
		if !ok {
			continue
		}
		passes[opt.Key] = p.readOption(opt, value)
		if own, ok := defaults[opt.Key]; ok && unrestricted(passes[opt.Key]) != unrestricted(p.readOption(opt, own)) {
			return nil, false
		}
	}
	read = make(map[string][]string)
	declared := declaredFlag(schema)
	for _, flag := range flags {
		carrier := slices.IndexFunc(schema, func(opt ProviderOption) bool {
			return slices.ContainsFunc(passes[opt.Key], func(c permissionArg) bool {
				return c.setting != nil && c.setting == flag.setting || c.bypass && !flag.restricts()
			})
		})
		if carrier < 0 || !declared(flag) {
			return nil, false
		}
		if _, ok := defaults[schema[carrier].Key]; !ok { // else the layer wrote the option too, and all it passes
			read[schema[carrier].Key] = append(read[schema[carrier].Key], flag.text)
		}
	}
	return read, true
}

// mergeReadFlags merges what schemaReads found in a layer over that of its
// parent. values are the option values of the layer: one it wrote as an option
// was not read from the parent's flags.
func mergeReadFlags(parent, own map[string][]string, values map[string]string) map[string][]string {
	merged := make(map[string][]string, len(parent)+len(own))
	maps.Copy(merged, parent)
	for option := range values {
		delete(merged, option)
	}
	maps.Copy(merged, own)
	return merged
}

// implied returns what flags stand for beyond what they say. A choice may take
// them as an alias for all it passes ("--ask-for-approval on-request" for
// suggest, which is read-only too).
func (p *permissionProfile) implied(schema []ProviderOption, flags []permissionArg) []permissionArg {
	says := func(flags []permissionArg, flag permissionArg) bool {
		return slices.ContainsFunc(flags, func(a permissionArg) bool { return a.setting == flag.setting && a.value == flag.value })
	}
	for _, opt := range schema {
		for _, choice := range opt.Choices {
			for _, alias := range choice.FlagAliases {
				group := p.read(alias)
				if len(group) != len(flags) || slices.ContainsFunc(group, func(a permissionArg) bool { return !a.isFlag() || !says(flags, a) }) {
					continue
				}
				return slices.DeleteFunc(p.read(choice.FlagArgs), func(arg permissionArg) bool {
					return slices.ContainsFunc(flags, func(a permissionArg) bool { return a.setting == arg.setting })
				})
			}
		}
	}
	return nil
}

// governs reports whether an option has a choice that passes a permission flag.
func (p *permissionProfile) governs(opt ProviderOption) bool {
	return p != nil && slices.ContainsFunc(opt.Choices, func(choice OptionChoice) bool {
		return slices.ContainsFunc(p.read(choice.FlagArgs), permissionArg.isFlag)
	})
}

// permissionOptions are the options that set permissions, for any built-in
// provider. Whoever writes such a key means a permission, also where the provider
// at hand has no option of that name. Each has the values that provider takes, with
// true for one that restricts nothing: gc knows no others.
var permissionOptions = sync.OnceValue(func() map[string]map[string]bool {
	options := make(map[string]map[string]bool)
	for family, spec := range BuiltinProviders() {
		profile := permissionProfileFor(family)
		for _, opt := range spec.OptionsSchema {
			if !profile.governs(opt) {
				continue
			}
			if options[opt.Key] == nil {
				options[opt.Key] = make(map[string]bool)
			}
			for _, choice := range opt.Choices {
				open, known := options[opt.Key][choice.Value]
				options[opt.Key][choice.Value] = (open || !known) && unrestricted(profile.read(choice.FlagArgs))
			}
		}
	}
	return options
})

// readOption reads the args an option value passes: none when the option does
// not take the value.
func (p *permissionProfile) readOption(opt ProviderOption, value string) []permissionArg {
	if p == nil {
		return nil
	}
	args, _ := OptionFlagArgs(opt, value)
	return p.read(args)
}

func bypasses(args []permissionArg) bool {
	return slices.ContainsFunc(args, func(arg permissionArg) bool { return arg.bypass })
}

// unrestricted reports whether args pass the unrestricted mode: the bypass, or, as
// for a CLI without such a flag, only settings that restrict nothing.
func unrestricted(args []permissionArg) bool {
	return bypasses(args) || slices.ContainsFunc(args, permissionArg.open) && !slices.ContainsFunc(args, permissionArg.restricts)
}

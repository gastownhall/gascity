package config

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/shellquote"
	workerbuiltin "github.com/gastownhall/gascity/internal/worker/builtin"
)

// This file decides which permission and sandbox settings a launch passes.
//
// A provider CLI lets its bypass flag win over every restriction beside it, and
// the built-in default passes that flag. So the default holds only while nobody
// wrote a permission setting, as an option value or as a flag, in any spelling.
// Written settings that cannot both hold are refused
// (ErrContradictoryPermissions) instead of one of them winning quietly.
//
// A setting that restricts nothing itself, such as codex's approval policy "never",
// says no more than the default does and leaves it in force.
//
// A setting goes into the command lines that gc reads (command_line.go). One that it
// does not read, or cannot add to, is refused beside a restriction written elsewhere
// (checkLine).
//
// decideOptions is the one place that decides. ResolveProvider settles
// EffectiveDefaults with it, and launch, resume, session overrides, the API and
// `gc config explain` all read its answer.

// initialMessageOverride is the session override that carries the first
// message. It is not a provider option.
const initialMessageOverride = "initial_message"

// DefaultNotApplied is a built-in option default that gave way to a setting
// somebody wrote.
type DefaultNotApplied struct {
	// Option and Value are the default, Layer the provider layer it comes from.
	Option string
	Value  string
	Layer  string
	// By is the setting that replaced it, as written, and ByLayer who wrote it.
	By      string
	ByLayer string
	// Instead are the args a launch passes for what By leaves open.
	Instead []string

	bypass bool // the default passes the bypass flag
}

// permissionStatement is an option value, or the flags kept for an option, that
// says something about permissions.
type permissionStatement struct {
	option string
	value  string // of the option
	text   string // as its author wrote it
	remedy string // how to take it back
	layer  string
	kept   bool // flags kept as written, not an option value
	silent bool // a choice against the unrestricted mode that passes no flag
	args   []permissionArg
	// wrote are the settings its author wrote. args may pass more: a choice may
	// take one flag for all it passes.
	wrote []permissionArg
}

// optionStatement is what an option value of a layer says. profile may be nil.
func (p *permissionProfile) optionStatement(opt ProviderOption, value, layer string) permissionStatement {
	s := permissionStatement{
		option: opt.Key, value: value, text: fmt.Sprintf("%s = %q", opt.Key, value),
		layer: layer, args: p.readOption(opt, value),
	}
	s.wrote = s.args
	s.silent = value != "" && findChoice(opt.Choices, value) != nil && !slices.ContainsFunc(s.args, permissionArg.isFlag) &&
		slices.ContainsFunc(opt.Choices, func(choice OptionChoice) bool { return p != nil && unrestricted(p.read(choice.FlagArgs)) })
	s.remedy = "remove " + s.text
	if findChoice(opt.Choices, "") != nil {
		s.remedy = fmt.Sprintf("write %s = \"\"", opt.Key)
	}
	return s
}

// written reports whether somebody wrote the statement: it is no built-in
// default, and no default of the options schema that restricts nothing.
func (s permissionStatement) written() bool { return s.layer != "" && !builtinLayer(s.layer) }

func builtinLayer(layer string) bool { return strings.HasPrefix(layer, BasePrefixBuiltin) }

// writtenAs says that the statement was written as flags.
func (s *permissionStatement) writtenAs(flags []permissionArg) {
	s.text, s.wrote = flagText(flags), flags
	s.remedy = "remove " + s.text
}

// open reports whether s has settings that restrict nothing and no more.
func (s permissionStatement) open() bool { return !bypasses(s.args) && unrestricted(s.args) }

// undone reports whether one of two statements is a bypass that switches off a
// restriction in the other.
func (s permissionStatement) undone(other permissionStatement) bool {
	return slices.ContainsFunc(s.wrote, func(a permissionArg) bool { return slices.ContainsFunc(other.wrote, a.undone) })
}

// writes reports whether the author of s wrote the setting that flag passes.
func (s permissionStatement) writes(flag permissionArg) bool {
	return flag.setting != nil && slices.ContainsFunc(s.wrote, func(a permissionArg) bool { return a.setting == flag.setting })
}

// implies reports whether s passes the setting of flag though nobody wrote it.
func (s permissionStatement) implies(flag permissionArg) bool {
	return flag.setting != nil && !s.writes(flag)
}

// sets reports whether s passes the setting that flag passes.
func (s permissionStatement) sets(flag permissionArg) bool {
	return slices.ContainsFunc(s.args, func(a permissionArg) bool { return a.setting != nil && a.setting == flag.setting })
}

// from names the layer for a message.
func (s permissionStatement) from() string { return cmp.Or(s.layer, "options_schema") }

func (s permissionStatement) String() string {
	if passes := flagText(s.wrote); passes != "" && passes != s.text {
		return fmt.Sprintf("%s (%s, passes %s)", s.text, s.from(), passes)
	}
	return fmt.Sprintf("%s (%s)", s.text, s.from())
}

// contradictionError names two settings that cannot both hold, who wrote each
// and what to write instead. a and b are the same when one setting contradicts
// itself.
func contradictionError(a, b permissionStatement) error {
	if a.option == b.option && a.text == b.text {
		return fmt.Errorf("%w: %s cannot hold together: keep one of them", ErrContradictoryPermissions, a)
	}
	return fmt.Errorf("%w: %s and %s cannot both hold: %s, or %s", ErrContradictoryPermissions, a, b, a.remedy, b.remedy)
}

// optionDecision is what one launch passes for the provider's options.
type optionDecision struct {
	profile *permissionProfile
	// values are the option values in force, layers who wrote each, and flags
	// the permission flags kept as written.
	values map[string]string
	layers map[string]string
	flags  map[string][]string
	// args is what to pass for every option, and every setting without one,
	// that says something about permissions. The others pass the args of their
	// value.
	args       map[string][]permissionArg
	statements []permissionStatement
	notApplied []DefaultNotApplied
	byDefault  bool // the bypass is passed, and nobody wrote it
}

// decideOptions decides what a launch with the given session overrides passes.
// The error wraps ErrContradictoryPermissions.
func (rp *ResolvedProvider) decideOptions(overrides map[string]string) (optionDecision, error) {
	return rp.decideBeside([]writtenLine{rp.launchLine(false), rp.launchLine(true), rp.resumeLine()}, overrides)
}

// decideBeside is decideOptions for options that go into lines.
func (rp *ResolvedProvider) decideBeside(lines []writtenLine, overrides map[string]string) (optionDecision, error) {
	d := optionDecision{
		profile: permissionProfileFor(rp.BuiltinAncestor),
		values:  make(map[string]string, providerOptionMapCapacity(len(rp.EffectiveDefaults), len(overrides))),
		layers:  make(map[string]string),
		flags:   maps.Clone(rp.OptionFlags),
		args:    make(map[string][]permissionArg),
	}
	maps.Copy(d.values, rp.EffectiveDefaults)
	maps.Copy(d.layers, rp.Provenance.MapKeyLayer[optionDefaultsField])
	// A default that gave way applies again when an override lifts the setting
	// that replaced it.
	for _, def := range rp.DefaultsNotApplied {
		d.values[def.Option], d.layers[def.Option] = def.Value, def.Layer
	}
	for key, value := range overrides {
		if key != initialMessageOverride {
			d.values[key], d.layers[key] = value, sessionLayer
		}
	}
	if d.profile == nil {
		return d, nil
	}

	d.applySchemaDefaults(rp)
	d.dropDefaults(rp.permissionStatements(&d), lines)
	for i, a := range d.statements {
		for _, b := range d.statements[i:] {
			if a.undone(b) || d.profile.conflict(rp.OptionsSchema, a, b) {
				return d, contradictionError(a, b)
			}
		}
	}
	d.passOnce(rp.Provenance)
	return d, rp.checkLines(&d, lines)
}

// writtenLine is a command line with the args behind it, and where it is written.
type writtenLine struct {
	commandLine
	field, layer, text string
	args               []string
}

// statement is what the line says about permissions.
func (l writtenLine) statement() permissionStatement {
	return permissionStatement{text: l.field, remedy: "change " + l.field, layer: l.layer, args: l.all(), wrote: l.all()}
}

// readWritten reads a line of rp.
func (rp *ResolvedProvider) readWritten(l writtenLine) writtenLine {
	l.layer = cmp.Or(l.layer, rp.Provenance.FieldLayer[l.field], rp.Provenance.FieldLayer[commandField])
	if profile := permissionProfileFor(rp.BuiltinAncestor); profile != nil && l.text != "" {
		l.commandLine = profile.readLine(l.text, l.args...)
	}
	return l
}

// launchLine returns the line that a CLI or an ACP launch adds options to.
func (rp *ResolvedProvider) launchLine(acp bool) writtenLine {
	l := writtenLine{field: commandField, text: rp.Command, args: rp.Args}
	if acp {
		if rp.ACPCommand != "" {
			l.field, l.text = acpCommandField, rp.ACPCommand
		}
		if rp.ACPArgs != nil {
			l.args = rp.ACPArgs
		}
	}
	return rp.readWritten(l)
}

// resumeLine returns the resume_command as its author wrote it, without text where
// nobody did: such a session is resumed with its launch command.
func (rp *ResolvedProvider) resumeLine() writtenLine {
	return rp.readWritten(writtenLine{field: resumeCommandField, text: cmp.Or(rp.writtenResumeCommand, rp.ResumeCommand)})
}

// checkLines refuses what lines, those of decideOptions, cannot be made to carry: a
// setting in d, and in one that somebody wrote the restriction spelled in an opaque
// command, which gc cannot pass on as it does from a plain one.
func (rp *ResolvedProvider) checkLines(d *optionDecision, lines []writtenLine) error {
	for _, l := range lines {
		for _, hit := range lines[0].hits {
			says := func(s permissionStatement) bool { return slices.ContainsFunc(s.wrote, hit.same) }
			if hit.restricts() && l.text != "" && l.text != lines[0].text && !says(l.statement()) && !slices.ContainsFunc(d.statements, says) {
				return fmt.Errorf("%w: %s (%s) leaves out %s, which %s (%s) has: write it into %s too",
					ErrContradictoryPermissions, l.field, l.layer, hit.text, lines[0].field, lines[0].layer, l.field)
			}
		}
		if l.kind != fixedLine && l.kind != opaqueLine {
			continue
		}
		if err := rp.checkLine(d, l, func(s permissionStatement) bool {
			// A flag that gc read in a command is not outside of an opaque line that spells
			// it too, with no other value: each line that runs carries it.
			inLines := slices.Concat(d.profile.readLine(lines[0].text).flags, d.profile.readLine(lines[1].text).flags)
			return !s.kept || slices.ContainsFunc(s.wrote, func(a permissionArg) bool {
				return !slices.ContainsFunc(inLines, a.same) || !slices.ContainsFunc(l.hits, a.same) ||
					slices.ContainsFunc(l.hits, func(hit permissionArg) bool { return hit.differs(a) || hit.undone(a) })
			})
		}); err != nil {
			return err
		}
	}
	return nil
}

// checkLine refuses a line that nothing gc adds reaches beside a setting that counts
// and that it leaves out or contradicts. Of an opaque line gc cannot tell: what is
// spelled there may be no flag of the program. So that is refused beside every
// restriction, and with one spelled in it beside any other setting.
func (rp *ResolvedProvider) checkLine(d *optionDecision, l writtenLine, counts func(permissionStatement) bool) error {
	for _, s := range d.statements {
		switch {
		case !s.written() || !counts(s):
		case l.kind == opaqueLine && !unrestricted(s.args):
			into := "this one"
			if l.field != commandField && l.field != "start_command" {
				into = "command and into this one"
			}
			return fmt.Errorf("%w: %s (%s): gc can neither add %s to it nor tell whether it is there, because %s: write one plain %s, or write the flag into %s and not as an option or in args",
				ErrContradictoryPermissions, l.field, l.layer, s, l.why, l.field, into)
		case slices.ContainsFunc(l.hits, permissionArg.restricts), d.profile.silences(rp.OptionsSchema, s, l.flags):
			return contradictionError(l.statement(), s)
		case l.kind != opaqueLine:
			for _, passes := range d.args[s.option] {
				if rank, value := openness(l.flags, passes.setting); passes.restricts() && slices.ContainsFunc(s.wrote, passes.same) && (rank != 0 || value != passes.value) {
					return fmt.Errorf("%w: %s (%s) runs as written and leaves out %s: write %s into it, or %s",
						ErrContradictoryPermissions, l.field, l.layer, s, passes.text, s.remedy)
				}
			}
		}
	}
	return nil
}

// conflict reports whether two statements give one setting different values and
// no layer order decides between them. It does for a setting without an option
// of its own, such as an approval policy: that is part of any mode that passes
// it, and a flag overrides that part alone. An option of its own beside a mode
// that says otherwise is two settings, whoever wrote them.
func (p *permissionProfile) conflict(schema []ProviderOption, a, b permissionStatement) bool {
	return p.silences(schema, a, b.wrote) || p.silences(schema, b, a.wrote) || slices.ContainsFunc(a.wrote, func(flag permissionArg) bool {
		return slices.ContainsFunc(b.wrote, flag.differs) &&
			(a.option == b.option || findOption(schema, p.option(schema, flag)) != nil)
	})
}

// silences reports whether s is a choice to pass no flag while flags set its option.
func (p *permissionProfile) silences(schema []ProviderOption, s permissionStatement, flags []permissionArg) bool {
	return s.silent && slices.ContainsFunc(flags, func(a permissionArg) bool { return a.bypass || a.isFlag() && p.option(schema, a) == s.option })
}

// applySchemaDefaults puts the permission defaults a config declares in its own
// options_schema in the place of the built-in's. They are written settings of the
// lowest rank: option_defaults and flags that somebody wrote come first. One that
// restricts nothing, like the built-in default restated, stays a mere default.
func (d *optionDecision) applySchemaDefaults(rp *ResolvedProvider) {
	declared := rp.Provenance.MapKeyLayer[schemaDefaultsField]
	for _, opt := range rp.OptionsSchema {
		layer := d.layers[opt.Key]
		if declared[opt.Key] == "" || opt.Default == "" || layer != "" && !builtinLayer(layer) || !d.profile.governs(opt) {
			continue
		}
		own := d.profile.optionStatement(opt, opt.Default, declared[opt.Key]+schemaLayerSuffix)
		if slices.ContainsFunc(own.args, permissionArg.isFlag) && !slices.ContainsFunc(own.args, permissionArg.restricts) {
			continue
		}
		if value, ok := d.values[opt.Key]; ok && value != opt.Default {
			d.notApplied = append(d.notApplied, DefaultNotApplied{Option: opt.Key, Value: value, Layer: layer, By: own.text, ByLayer: own.layer})
		}
		d.values[opt.Key], d.layers[opt.Key] = opt.Default, own.layer
	}
}

// permissionStatements lists the values and kept flags in d that say something
// about permissions. For one option the more specific layer wins, whichever
// form it wrote, and d loses the other; within one layer both stay and have to
// agree. A default stays too: dropDefaults records what it gives way to.
func (rp *ResolvedProvider) permissionStatements(d *optionDecision) []permissionStatement {
	var statements []permissionStatement
	keptFlags := func(option string) permissionStatement {
		s := permissionStatement{option: option, kept: true, layer: rp.Provenance.MapKeyLayer[optionFlagsField][option]}
		s.writtenAs(d.profile.readTexts(d.flags[option]))
		s.args = append(slices.Clone(s.wrote), d.profile.implied(rp.OptionsSchema, s.wrote)...)
		return s
	}
	for _, opt := range rp.OptionsSchema {
		if value, ok := d.values[opt.Key]; ok {
			s := d.profile.optionStatement(opt, value, d.layers[opt.Key])
			if flags, ok := rp.readFlags[opt.Key]; ok && s.layer != sessionLayer {
				s.writtenAs(d.profile.readTexts(flags))
			}
			if _, ok := d.flags[opt.Key]; ok && s.written() {
				switch order := rp.Provenance.compareLayers(s.layer, keptFlags(opt.Key).layer); {
				case order < 0:
					delete(d.flags, opt.Key)
				case order > 0:
					delete(d.values, opt.Key)
				}
			}
			if _, ok := d.values[opt.Key]; ok && (s.silent || slices.ContainsFunc(s.args, permissionArg.isFlag)) {
				statements = append(statements, s)
			}
		}
		if _, ok := d.flags[opt.Key]; ok {
			statements = append(statements, keptFlags(opt.Key))
		}
	}
	for _, option := range slices.Sorted(maps.Keys(d.flags)) {
		if findOption(rp.OptionsSchema, option) == nil {
			statements = append(statements, keptFlags(option))
		}
	}
	return statements
}

// dropDefaults keeps the statements that hold. A default gives way to a written
// setting of the same thing, and a bypass by default gives way to any permission
// setting, even one whose value gc cannot read, but for one that restricts nothing.
// Every default gives way to a restriction that is only spelled in one of lines.
func (d *optionDecision) dropDefaults(statements []permissionStatement, lines []writtenLine) {
	var spelled DefaultNotApplied
	for _, l := range slices.Backward(lines) {
		for _, hit := range slices.Concat(l.aside, l.hits) {
			if hit.restricts() {
				spelled = DefaultNotApplied{By: hit.text + " in " + l.field, ByLayer: l.layer}
			}
		}
	}
	for _, s := range statements {
		by := slices.IndexFunc(statements, func(other permissionStatement) bool {
			if bypasses(s.args) {
				return other.written() && !other.open() || !other.written() && !bypasses(other.args)
			}
			return other.written() && (s.undone(other) || slices.ContainsFunc(s.args, other.sets))
		})
		def := spelled
		if by >= 0 {
			def = DefaultNotApplied{By: statements[by].text, ByLayer: statements[by].from(), bypass: bypasses(s.args)}
		}
		if s.written() || def.By == "" {
			d.statements = append(d.statements, s)
			continue
		}
		def.Option, def.Value, def.Layer = s.option, d.values[s.option], s.layer
		d.notApplied = append(d.notApplied, def)
		delete(d.values, s.option)
		d.args[s.option] = []permissionArg{}
	}
}

// passOnce fills args from the statements that hold. Each setting is passed
// once, as the most specific layer that wrote it says, and none beside the
// bypass: a CLI may refuse either. Settings only a dropped bypass had answered
// are passed as the profile says.
func (d *optionDecision) passOnce(layers ProviderProvenance) {
	from := make(map[*workerbuiltin.PermissionSetting]int) // the bypass is nil
	for i, s := range d.statements {
		for _, arg := range s.args {
			if !arg.isFlag() {
				continue
			}
			if j, ok := from[arg.setting]; ok {
				other := d.statements[j]
				order := layers.compareLayers(s.layer, other.layer)
				if implied := s.implies(arg); implied != other.implies(arg) {
					order = -1
					if implied {
						order = 1
					}
				}
				if order > 0 || order == 0 && (other.kept || !s.kept) {
					continue
				}
			}
			from[arg.setting] = i
		}
	}
	by, bypassed := from[nil]
	d.byDefault = bypassed && !d.statements[by].written()
	for i, s := range d.statements {
		args := append([]permissionArg{}, d.args[s.option]...)
		passed := make(map[*workerbuiltin.PermissionSetting]bool)
		for _, arg := range s.args {
			if arg.isFlag() {
				if from[arg.setting] != i || passed[arg.setting] || bypassed && !arg.bypass {
					continue
				}
				passed[arg.setting] = true
			}
			args = append(args, arg)
		}
		d.args[s.option] = args
	}
	for i := range d.notApplied {
		def := &d.notApplied[i]
		if def.bypass && !bypassed {
			def.Instead = d.profile.unwritten(from)
			d.args[def.Option] = append(d.args[def.Option], d.profile.read(def.Instead)...)
		}
	}
}

func (d *optionDecision) bypassed() bool {
	return slices.ContainsFunc(d.statements, func(s permissionStatement) bool { return bypasses(s.args) })
}

// unwritten returns the args for the settings that are not among the passed ones.
func (p *permissionProfile) unwritten(passed map[*workerbuiltin.PermissionSetting]int) []string {
	var args []string
	for i := range p.Settings {
		if _, ok := passed[&p.Settings[i]]; !ok {
			args = append(args, p.Settings[i].Unwritten...)
		}
	}
	return args
}

// render returns the args of every option, in schema order and quoted for a shell. A
// value its option does not take is omitted (UnhonoredOptionPins reports it), an option
// that words have already is too. closed leaves the permission flags out.
func (d *optionDecision) render(schema []ProviderOption, closed bool, words ...string) []string {
	var args []string
	pass := func(decided []permissionArg) {
		for _, arg := range decided {
			if !closed || !arg.isFlag() {
				args = append(args, arg.text)
			}
		}
	}
	for _, opt := range schema {
		if decided, ok := d.args[opt.Key]; ok {
			pass(decided)
		} else if value, ok := d.values[opt.Key]; ok && !commandContainsOption(words, opt) {
			if flagArgs, _ := OptionFlagArgs(opt, value); len(flagArgs) > 0 {
				args = append(args, shellquote.Join(flagArgs))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(d.args)) {
		if findOption(schema, name) == nil {
			pass(d.args[name])
		}
	}
	return args
}

// settleOptions decides a launch without session overrides and makes the
// decision part of rp: EffectiveDefaults and OptionFlags keep what is in force.
func (rp *ResolvedProvider) settleOptions() error {
	d, err := rp.decideOptions(nil)
	if err != nil || d.profile == nil {
		return err
	}
	rp.EffectiveDefaults, rp.OptionFlags, rp.DefaultsNotApplied = d.values, d.flags, d.notApplied
	// Blanks and line breaks around a plain command do not belong to it, and what is put
	// behind them would be a command of its own.
	for acp, command := range []*string{&rp.Command, &rp.ACPCommand} {
		if rp.launchLine(acp == 1).kind != opaqueLine {
			*command = strings.TrimSpace(*command)
		}
	}
	for option := range d.values {
		if layer := d.layers[option]; layer != "" {
			rp.Provenance.setMapKeyLayer(optionDefaultsField, option, layer)
		}
	}
	return nil
}

// followStartCommand puts the permission flags of a start_command in place of
// the permission settings: it launches in place of the provider's command and
// options, and a resume command is completed with what it says. Without such
// flags it leaves the settings alone.
func (rp *ResolvedProvider) followStartCommand(command, layer string) {
	profile := permissionProfileFor(rp.BuiltinAncestor)
	if profile == nil || strings.TrimSpace(command) == "" {
		return
	}
	rp.Command, rp.Args = command, nil
	rp.Provenance.setFieldLayer(commandField, layer)
	flags := profile.readLine(command).flags
	if len(flags) == 0 {
		return
	}
	maps.DeleteFunc(rp.EffectiveDefaults, func(key, _ string) bool {
		opt := findOption(rp.OptionsSchema, key)
		return opt != nil && profile.governs(*opt)
	})
	rp.OptionFlags = profile.byOption(rp.OptionsSchema, flags)
	for option := range rp.OptionFlags {
		rp.Provenance.setMapKeyLayer(optionFlagsField, option, layer)
	}
}

// checkOwnCommand is checkLine for a command line that runs in place of the one the
// settings compose, and refuses one that contradicts itself. field and layer say where
// it is written. With alone set, only the restrictions of that layer count, and the
// line's flags may be another program's.
func (rp *ResolvedProvider) checkOwnCommand(field, layer, line string, alone bool) error {
	d, err := rp.decideBeside(nil, nil)
	if err != nil || d.profile == nil || strings.TrimSpace(line) == "" {
		return err
	}
	l := writtenLine{commandLine: d.profile.readLine(line), field: field, layer: layer}
	if own := l.statement(); !alone && l.kind != opaqueLine && (own.undone(own) || d.profile.conflict(rp.OptionsSchema, own, own)) {
		return contradictionError(own, own)
	}
	return rp.checkLine(&d, l, func(s permissionStatement) bool { return s.layer == layer || !alone })
}

// EffectiveOptions returns the option values a session with the given overrides
// runs with: EffectiveDefaults with the overrides on top, without a default
// that an override replaced.
func (rp *ResolvedProvider) EffectiveOptions(overrides map[string]string) map[string]string {
	d, _ := rp.decideOptions(overrides) // a refused launch still has values to show
	return d.values
}

// WrittenRestriction names the setting somebody wrote that restricts a session with
// the given overrides, "" when none does: a built-in default is not written, and the
// unrestricted mode restricts nothing. It also finds a mode that restricts by passing
// no flag, which RestrictingFlags cannot see in a command. Settings that contradict
// each other are for CheckPermissions to refuse.
func (rp *ResolvedProvider) WrittenRestriction(overrides map[string]string) string {
	if rp == nil {
		return ""
	}
	return cmp.Or(rp.writtenRestriction(overrides, ""), rp.startRestriction)
}

// restrictionBeside is WrittenRestriction beside a start_command. With alone set the
// line runs another program than the provider's, so only what the agent itself wrote
// counts, as in checkOwnCommand.
func (rp *ResolvedProvider) restrictionBeside(agent *Agent, alone bool) string {
	layer := ""
	if alone {
		layer = agentLayer(agent)
	}
	return rp.writtenRestriction(nil, layer)
}

// writtenRestriction is WrittenRestriction for the settings of one layer, of every
// layer when layer is "".
func (rp *ResolvedProvider) writtenRestriction(overrides map[string]string, layer string) string {
	d, _ := rp.decideOptions(overrides) // CheckPermissions reports the error
	for _, s := range d.statements {
		if (layer == "" || s.layer == layer) && s.written() && (s.silent || slices.ContainsFunc(s.args, permissionArg.restricts)) {
			return s.String()
		}
	}
	return ""
}

// CheckPermissions refuses session overrides that a launch or a resume could
// only take by dropping a permission setting: one that contradicts a setting
// written in config or another override (ErrContradictoryPermissions), one of a
// permission option that has no effect (checkPermissionOption), and one that
// comes with an override of another option no launch can apply, since then none
// of the overrides is applied.
func (rp *ResolvedProvider) CheckPermissions(overrides map[string]string) error {
	if err := rp.checkPermissionOptions(overrides); err != nil {
		return err
	}
	d, err := rp.decideOptions(overrides)
	if err != nil {
		return err
	}
	if len(rp.permissionKeys(overrides)) > 0 {
		if _, err := rp.strictOptions(overrides); err != nil {
			return err
		}
	}
	_, err = rp.fitResumeCommand(&d)
	return err
}

// IsPermissionOption reports whether key names an option that sets permissions:
// one a built-in provider has, whether or not this provider has it too, or one of
// this provider's own that passes a permission flag.
func (rp *ResolvedProvider) IsPermissionOption(key string) bool {
	opt := findOption(rp.OptionsSchema, key)
	return permissionOptions()[key] != nil || opt != nil && permissionProfileFor(rp.BuiltinAncestor).governs(*opt)
}

// permissionKeys returns the keys of the permission options in options, sorted.
func (rp *ResolvedProvider) permissionKeys(options map[string]string) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(options)), func(key string) bool { return !rp.IsPermissionOption(key) })
}

// checkPermissionOptions is checkPermissionOption for every permission option
// among options.
func (rp *ResolvedProvider) checkPermissionOptions(options map[string]string) error {
	for _, key := range rp.permissionKeys(options) {
		if err := rp.checkPermissionOption(key, options[key]); err != nil {
			return err
		}
	}
	return nil
}

// checkAgentOptions is checkPermissionOptions for the options of an agent. One
// without effect passes when nothing is lost by that: its value restricts nothing,
// and a launch warns about it (UnhonoredOptionPins), or each of lines, the agent's
// own command lines, carries what it says.
func (rp *ResolvedProvider) checkAgentOptions(options map[string]string, lines []string) error {
	for _, key := range rp.permissionKeys(options) {
		value := options[key]
		if err := rp.checkPermissionOption(key, value); err != nil && !permissionOptions()[key][value] && !carried(key, value, lines) {
			return err
		}
	}
	return nil
}

// carried reports whether lines all pass what a value of a permission option
// restricts for a built-in provider that takes it.
func carried(key, value string, lines []string) bool {
	for family, spec := range BuiltinProviders() {
		profile, opt := permissionProfileFor(family), findOption(spec.OptionsSchema, key)
		if profile == nil || opt == nil || len(lines) == 0 {
			continue
		}
		says := slices.DeleteFunc(profile.readOption(*opt, value), func(arg permissionArg) bool { return !arg.restricts() })
		if len(says) > 0 && !slices.ContainsFunc(lines, func(line string) bool {
			flags := profile.readLine(line).flags
			return slices.ContainsFunc(says, func(arg permissionArg) bool {
				rank, value := openness(flags, arg.setting)
				return rank != 0 || value != arg.value
			})
		}) {
			return true
		}
	}
	return false
}

// checkPermissionOption refuses a value for a permission option that a launch
// cannot pass on: the option does not take it, or the provider does not have the
// option. Launching without it would leave the default in force, and the default
// may be more open than what somebody asked for. An empty value asks for nothing.
func (rp *ResolvedProvider) checkPermissionOption(key, value string) error {
	if value == "" {
		return nil
	}
	opt := findOption(rp.OptionsSchema, key)
	if opt == nil {
		return fmt.Errorf("%w: %s = %q: provider %q has no such option", ErrUnknownOption, key, value, rp.Name)
	}
	if _, ok := OptionFlagArgs(*opt, value); ok {
		return nil
	}
	choices := make([]string, 0, len(opt.Choices))
	for _, choice := range opt.Choices {
		choices = append(choices, strconv.Quote(choice.Value))
	}
	return fmt.Errorf("invalid option value: %s = %q: its choices are %s", key, value, strings.Join(choices, ", "))
}

// CheckWorkOptions refuses permission options a work bead asks a launch for when
// they have no effect (checkPermissionOption) or say something else than the
// config wrote, as an option or as a flag. Agents write work beads, so a bead
// may set only what the config leaves open. That holds for a stricter value too:
// which of two is stricter only the CLI knows. Options about something else pass.
func (rp *ResolvedProvider) CheckWorkOptions(options map[string]string) error {
	keys := rp.permissionKeys(options)
	if len(keys) == 0 {
		return nil
	}
	d, err := rp.decideOptions(nil)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := rp.checkPermissionOption(key, options[key]); err != nil {
			return err
		}
		opt := findOption(rp.OptionsSchema, key)
		if opt == nil {
			continue // it has no value
		}
		asks := d.profile.optionStatement(*opt, options[key], workBeadLayer)
		config := append(slices.Clone(d.statements), rp.resumeLine().statement())
		if value, ok := rp.EffectiveDefaults[key]; ok {
			own := d.profile.optionStatement(*opt, value, rp.Provenance.MapKeyLayer[optionDefaultsField][key])
			config = append(config, own)
		}
		for _, s := range config {
			if !builtinLayer(s.layer) && (asks.changes(s) || d.profile.silences(rp.OptionsSchema, asks, s.wrote)) {
				return fmt.Errorf("%w: %s changes %s: a work bead may only set what the config leaves open", ErrContradictoryPermissions, asks, s)
			}
		}
	}
	return nil
}

// changes reports whether s gives the option or a setting of other another
// value.
func (s permissionStatement) changes(other permissionStatement) bool {
	return s.option == other.option && !other.kept && s.value != other.value || s.undone(other) ||
		slices.ContainsFunc(s.wrote, func(a permissionArg) bool { return slices.ContainsFunc(other.wrote, a.differs) })
}

// Looser reports whether command may leave a permission setting of the provider
// more open than other does: it says less about it, or restricts it to another
// value, and which of two values is stricter only the CLI knows. Under a
// start_command without a provider the flags of every built-in one count.
func (rp *ResolvedProvider) Looser(command, other string) bool {
	families := []string{rp.BuiltinAncestor}
	if rp.BuiltinAncestor == "" && rp.Name == "" {
		families = BuiltinProviderOrder()
	}
	return slices.ContainsFunc(families, func(family string) bool { return permissionProfileFor(family).looser(command, other) })
}

func (p *permissionProfile) looser(command, other string) bool {
	if p == nil || command == other {
		return false
	}
	// What only is spelled in an opaque line counts against command, whichever it is.
	line, otherLine := p.readComposed(command), p.readComposed(other)
	flags, otherFlags := slices.Concat(line.flags, slices.DeleteFunc(line.hits, permissionArg.restricts)), otherLine.all()
	if slices.ContainsFunc(otherLine.hits, permissionArg.restricts) {
		otherFlags = slices.DeleteFunc(otherFlags, permissionArg.open)
	}
	for i := range p.Settings {
		rank, value := openness(flags, &p.Settings[i])
		otherRank, otherValue := openness(otherFlags, &p.Settings[i])
		if rank > otherRank || rank == 0 && otherRank == 0 && value != otherValue {
			return true
		}
	}
	return false
}

// openness ranks what flags make of a setting: 0 for a restriction to value, 1
// when they leave it to the CLI, 2 for the bypass or the value that restricts
// nothing.
func openness(flags []permissionArg, setting *workerbuiltin.PermissionSetting) (rank int, value string) {
	rank = 1
	for _, flag := range flags {
		switch {
		case flag.bypass:
			return 2, ""
		case flag.setting != setting:
		case flag.restricts():
			rank, value = 0, flag.value
		default:
			rank = 2
		}
	}
	return rank, value
}

// readComposed reads a command that gc put together: the words it quoted itself may
// have an apostrophe.
func (p *permissionProfile) readComposed(command string) commandLine {
	return p.readLine(strings.ReplaceAll(command, `'\''`, `''''`))
}

// settingsArg matches the settings file that gc puts behind a composed command.
var settingsArg = regexp.MustCompile(` --settings "[^"$\\` + "`" + `]*"$`)

// ApplyOptions returns command, which gc composed from the line of a CLI or an ACP
// launch, with its option flags replaced by those of the options in force once the
// session overrides are on top. An override, or a default, that its option does not
// take is an error.
func (rp *ResolvedProvider) ApplyOptions(command string, acp bool, overrides map[string]string) (string, error) {
	options, err := rp.strictOptions(overrides)
	if err != nil {
		return "", err
	}
	line := rp.launchLine(acp)
	args := options.render(rp.OptionsSchema, line.closed())
	// The defaults that gc put behind the line give way first.
	defaults, _ := rp.decideOptions(nil)
	added, stripped := " "+strings.Join(defaults.render(rp.OptionsSchema, line.closed()), " "), command
	if at := strings.LastIndex(command, added); at >= 0 && added != " " {
		stripped = command[:at] + command[at+len(added):]
	}
	if line.kind == plainLine {
		stripped = options.withoutPermissions(stripped)
	}
	if stripped = options.withoutOptions(stripped, line, rp.OptionsSchema); stripped != command || len(args) > 0 {
		// The file's name loses quotes it does not need, as it always did. With another
		// text of its launch a running session would read as drifted, and every one with
		// an override would start once more after an upgrade.
		command = settingsArg.ReplaceAllStringFunc(stripped, func(arg string) string { return " " + shellquote.Join(shellquote.Split(arg)) })
	}
	return line.add(command, args), nil
}

// withoutPermissions returns a plain command without the permission flags that d passes
// itself.
func (d *optionDecision) withoutPermissions(command string) string {
	return keepWords(command, func(words []string) []string {
		_, words = d.profile.take(nil, words, d.strips)
		return words
	})
}

// withoutOptions returns command, a launch or resume of l, without the flags of an option
// in schema of which d adds another value: a CLI may refuse two. No other flag leaves the
// text of a line, and none a line of more than plain words.
func (d *optionDecision) withoutOptions(command string, l writtenLine, schema []ProviderOption) string {
	if !plainText.MatchString(l.text) {
		return command
	}
	texts, _, _ := lastCommand(l.text)
	others := slices.DeleteFunc(slices.Clone(schema), d.profile.governs)
	added := slices.DeleteFunc(slices.Clone(others), func(opt ProviderOption) bool {
		args, _ := OptionFlagArgs(opt, d.values[opt.Key])
		return len(args) == 0
	})
	without := func(words []string, schema []ProviderOption) []string {
		return shellquote.Split(ReplaceSchemaFlags(shellquote.Join(words), schema, nil))
	}
	return keepWords(command, func(words []string) []string {
		end := len(words)
		if at := slices.Index(words, "--"); at >= 0 && l.kind == plainLine {
			end = at // nothing behind it is a flag
		}
		own := min(len(texts), end)
		return slices.Concat(without(words[:own], added), without(words[own:end], others), words[end:])
	})
}

// strictOptions is decideOptions for a launch that has to honor every option.
func (rp *ResolvedProvider) strictOptions(overrides map[string]string) (optionDecision, error) {
	d, err := rp.decideOptions(overrides)
	if err != nil {
		return d, err
	}
	_, err = ResolveExplicitOptions(rp.OptionsSchema, d.values)
	return d, err
}

// strips reports whether a launch takes a flag out of a command, for the options to pass
// each once. Under the default bypass a setting that restricts nothing stays where it is,
// as it always did, except a flag the CLI refuses beside the bypass.
func (d *optionDecision) strips(arg permissionArg) bool {
	return arg.isFlag() && (!d.byDefault || !arg.open() || arg.bypass || arg.apart)
}

// PermissionFlags returns the permission flags in command, which gc composed, or that
// are spelled there.
func (rp *ResolvedProvider) PermissionFlags(command string) string {
	profile := permissionProfileFor(rp.BuiltinAncestor)
	if profile == nil {
		return ""
	}
	return flagText(profile.readComposed(command).all())
}

// RestrictingFlags returns the flags in command, which gc composed, that take
// permissions away from the session, whichever built-in provider they are for. A
// runtime that composes its own launch asks for what it would leave out.
func RestrictingFlags(command string) string {
	named := programFamily(command)
	for _, family := range BuiltinProviderOrder() {
		if profile := permissionProfileFor(family); profile != nil && (named == "" || family == named) {
			flags := slices.DeleteFunc(profile.readComposed(command).all(), func(flag permissionArg) bool { return !flag.restricts() })
			if len(flags) > 0 {
				return flagText(flags)
			}
		}
	}
	return ""
}

// fitResumeCommand fits the permission settings in d to the resume command its author
// wrote: d.args keeps only what is missing beside the permission flags in the line, and
// the returned line lost the flags an override of the session replaces.
//
// A session resumes with the permissions it started with. So the command says the
// same as each setting somebody wrote, the whole of it and in whichever layer, or
// nothing about it; else it is refused. The bypass is never added to a command that
// restricts anything, or that has a flag the CLI refuses beside it.
func (rp *ResolvedProvider) fitResumeCommand(d *optionDecision) (writtenLine, error) {
	l := rp.resumeLine()
	if l.kind != plainLine {
		return l, nil
	}
	replaced := func(arg permissionArg) bool {
		return arg.isFlag() && slices.ContainsFunc(d.statements, func(s permissionStatement) bool {
			return s.layer == sessionLayer && (s.writes(arg) || s.option == d.profile.option(rp.OptionsSchema, arg))
		})
	}
	l.flags = slices.DeleteFunc(l.flags, replaced)
	l.text = keepWords(l.text, func(words []string) []string {
		_, words = d.profile.take(nil, words, replaced)
		return words
	})
	line := l.statement()
	if line.undone(line) || d.profile.conflict(rp.OptionsSchema, line, line) {
		return l, contradictionError(line, line)
	}
	for _, s := range d.statements {
		passes := d.args[s.option]
		clashes := slices.ContainsFunc(l.flags, func(flag permissionArg) bool {
			return slices.ContainsFunc(passes, func(a permissionArg) bool { return a.undone(flag) || a.differs(flag) })
		})
		half := slices.ContainsFunc(l.flags, s.writes) && slices.ContainsFunc(passes, func(a permissionArg) bool {
			return s.writes(a) && !slices.ContainsFunc(l.flags, a.same)
		})
		if s.written() && (clashes || half || line.undone(s) || d.profile.silences(rp.OptionsSchema, s, l.flags)) {
			return l, contradictionError(line, s)
		}
	}
	d.passBeside(l.flags, rp.OptionsSchema)
	return l, nil
}

// composeResume puts together the resume command for the options in d: it adds what the
// written one lacks. Under an override of the session it adds every option, and the
// flags in the written one give way (withoutOptions).
func (rp *ResolvedProvider) composeResume(d *optionDecision, override bool) (string, error) {
	l, err := rp.fitResumeCommand(d)
	if err != nil || strings.TrimSpace(l.text) == "" || len(rp.OptionsSchema) == 0 {
		return l.text, err
	}
	_, words, _ := lastCommand(l.text)
	if override {
		l.text, words = d.withoutOptions(l.text, l, rp.OptionsSchema), nil
	}
	args := d.render(rp.OptionsSchema, l.closed(), words...)
	if _, words, _ = lastCommand(l.text); plainText.MatchString(l.text) && rp.ResumeStyle == "subcommand" && rp.ResumeFlag != "" {
		if at := subcommandResumeInsertIndex(words, rp.ResumeFlag); at < len(words) {
			return insertArgs(l.text, at, args), nil
		}
	}
	return l.add(l.text, args), nil
}

// passBeside reduces args to what a command that carries flags still needs.
func (d *optionDecision) passBeside(flags []permissionArg, schema []ProviderOption) {
	bypassed := bypasses(flags)
	apart := slices.ContainsFunc(flags, func(flag permissionArg) bool { return flag.apart || flag.restricts() })
	passed := make(map[*workerbuiltin.PermissionSetting]int)
	for _, flag := range flags {
		passed[flag.setting]++
	}
	defaulted := d.bypassed()
	for option, args := range d.args {
		d.args[option] = slices.DeleteFunc(slices.Clone(args), func(arg permissionArg) bool {
			return arg.isFlag() && (bypassed || arg.bypass && apart || passed[arg.setting] > 0)
		})
	}
	if defaulted && !bypassed && apart {
		option := d.profile.option(schema, permissionArg{bypass: true})
		d.args[option] = append(d.args[option], d.profile.read(d.profile.unwritten(passed))...)
	}
}

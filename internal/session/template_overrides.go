package session

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/gastownhall/gascity/internal/config"
)

// ParseTemplateOverrides decodes persisted session template_overrides metadata.
func ParseTemplateOverrides(metadata map[string]string) (map[string]string, error) {
	if metadata == nil {
		return nil, nil
	}
	return parseTemplateOverrides(metadata["template_overrides"])
}

// ParseTemplateOverridesFromInfo decodes the template_overrides mirror carried on
// a session.Info (Info.TemplateOverrides — the raw JSON-object string). It is the
// front-door read used by the reconciler config-drift hash path and the launch
// path instead of cracking session.Metadata directly, and is byte-identical to
// ParseTemplateOverrides for the same underlying bead.
func ParseTemplateOverridesFromInfo(info Info) (map[string]string, error) {
	return parseTemplateOverrides(info.TemplateOverrides)
}

// parseTemplateOverrides is the shared decode core over the raw template_overrides
// JSON-object string: absent/blank/JSON-null/empty-object normalize to nil with no
// error; malformed payloads surface an error naming the metadata key.
func parseTemplateOverrides(raw string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var overrides map[string]string
	if err := json.Unmarshal([]byte(raw), &overrides); err != nil {
		return nil, fmt.Errorf("unmarshal template_overrides: %w", err)
	}
	if len(overrides) == 0 {
		return nil, nil
	}
	return overrides, nil
}

// WorkPermissionsMetadataKey holds the permission options the last launch of a
// session took from its work beads: a JSON object like template_overrides, "" when
// it took none. The controller reads the work for each launch and writes the key
// before it. A start by anybody else (attach, a nudge, an API wake, a restart to
// interrupt) reads no work and passes these options again (WithWorkPermissions).
// They are not among the template overrides, which are the session's own and
// outrank the work of its next launch.
const WorkPermissionsMetadataKey = "work_permissions"

// EncodeWorkPermissions is options as WorkPermissionsMetadataKey holds them.
func EncodeWorkPermissions(options map[string]string) string {
	if len(options) == 0 {
		return ""
	}
	raw, _ := json.Marshal(options) // a map of strings always encodes, its keys sorted
	return string(raw)
}

// DecodeWorkPermissions reads options back from WorkPermissionsMetadataKey's value.
func DecodeWorkPermissions(raw string) (map[string]string, error) {
	if raw = strings.TrimSpace(raw); raw == "" {
		return nil, nil
	}
	var options map[string]string
	if err := json.Unmarshal([]byte(raw), &options); err != nil {
		return nil, fmt.Errorf("reading %s: %w", WorkPermissionsMetadataKey, err)
	}
	return options, nil
}

// WithWorkPermissions returns the metadata of a session for a start that reads no
// work: the permission options its last launch took from its work are among the
// template overrides, under those the session itself sets. The error is why the
// session must not be started: the options cannot be read, or no launch can honor
// them now. resolved is nil when no provider resolves for the session.
func WithWorkPermissions(resolved *config.ResolvedProvider, metadata map[string]string) (map[string]string, error) {
	work, err := DecodeWorkPermissions(metadata[WorkPermissionsMetadataKey])
	if err != nil || len(work) == 0 {
		return metadata, err
	}
	overrides, err := ParseTemplateOverrides(metadata)
	if err != nil {
		return metadata, fmt.Errorf("reading template_overrides: %w", err)
	}
	maps.DeleteFunc(work, func(key, _ string) bool {
		_, overridden := overrides[key]
		return overridden
	})
	if len(work) == 0 {
		return metadata, nil
	}
	if resolved == nil {
		err = errors.New("its provider does not resolve")
	} else {
		err = resolved.CheckWorkOptions(work)
	}
	if err != nil {
		return metadata, fmt.Errorf("the permission options its last launch took from its work: %w", err)
	}
	maps.Copy(work, overrides)
	merged, _ := json.Marshal(work)
	metadata = maps.Clone(metadata)
	metadata["template_overrides"] = string(merged)
	return metadata, nil
}

// PermittedCommand holds command, put together to start or resume a session with
// the given metadata, to the permission settings in force. One that may leave a
// setting more open than they do, such as a command stored before the config
// restricted it, gives way to the command they launch. The error is why the
// session must not be started: template overrides that cannot be read, or whose
// permission settings no launch can honor.
func PermittedCommand(cityPath string, resolved *config.ResolvedProvider, transport, command string, metadata map[string]string) (string, error) {
	overrides, err := ParseTemplateOverrides(metadata)
	if err != nil {
		return command, fmt.Errorf("reading template_overrides: %w", err)
	}
	if err := resolved.CheckPermissions(overrides); err != nil {
		return command, err
	}
	launch, err := config.BuildProviderLaunchCommand(cityPath, resolved, overrides, transport)
	if err != nil {
		// An option the provider does not take; what the config says still holds.
		launch, err = config.BuildProviderTemplateLaunchCommand(cityPath, resolved, transport, nil, nil)
	}
	if err != nil || !resolved.Looser(command, launch.Command) {
		return command, err
	}
	return launch.Command, nil
}

// PermittedResumeCommand returns the resume command info stored, for a provider
// that has none now. One that may leave a permission setting more open than
// command, the permitted start command, was completed for another config: it gives
// way to command, resumed the way the provider does.
func PermittedResumeCommand(resolved *config.ResolvedProvider, command string, info Info) string {
	if info.ResumeCommand == "" || !resolved.Looser(info.ResumeCommand, command) {
		return info.ResumeCommand
	}
	return BuildResumeCommand(Info{
		ID: info.ID, Provider: info.Provider, Command: command, SessionKey: "{{.SessionKey}}",
		ResumeFlag:  cmp.Or(resolved.ResumeFlag, info.ResumeFlag),
		ResumeStyle: cmp.Or(resolved.ResumeStyle, info.ResumeStyle),
	})
}

// MissingAgent is an agent session whose agent did not resolve, so that only the
// provider stored for the session says how to launch it.
type MissingAgent struct {
	// Err is why an agent the config still has does not resolve.
	Err error
	// Gone says that the config has the agent no longer.
	Gone bool
}

// StartRefusal is why the session must not be started with the commands composed
// for its provider alone, or nil: its agent may restrict more. For one that is
// gone only the stored commands can tell, and they are what a session runs whose
// provider does not resolve either (resolved is nil then).
func (a MissingAgent) StartRefusal(resolved *config.ResolvedProvider, info Info, command, resumeCommand string) error {
	if a.Err != nil {
		return fmt.Errorf("the settings of its agent %s are not known: %w", info.Template, a.Err)
	}
	if !a.Gone || resolved == nil {
		return nil
	}
	for _, c := range []struct{ stored, composed string }{{info.Command, command}, {info.ResumeCommand, resumeCommand}} {
		if flags := resolved.PermissionFlags(c.stored); flags != "" && resolved.Looser(c.composed, c.stored) {
			return fmt.Errorf("its agent %s is not configured any more, and without it the session would start with more access than %s gave it", info.Template, flags)
		}
	}
	return nil
}

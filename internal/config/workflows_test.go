package config

import "testing"

func TestParseWorkflowsFailHalts(t *testing.T) {
	cfg, err := Parse([]byte(`
[workflows]
fail_halts = true
`))
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	if !cfg.Workflows.FailHalts {
		t.Fatalf("Workflows.FailHalts = false, want true from [workflows] fail_halts = true")
	}
}

func TestParseWorkflowsFailHaltsDefaultsOff(t *testing.T) {
	for name, data := range map[string]string{
		"section absent": "[workspace]\nname = \"test\"\n",
		"key absent":     "[workflows]\n",
		"explicit false": "[workflows]\nfail_halts = false\n",
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := Parse([]byte(data))
			if err != nil {
				t.Fatalf("Parse returned error: %v", err)
			}
			if cfg.Workflows.FailHalts {
				t.Fatalf("Workflows.FailHalts = true, want false")
			}
		})
	}
}

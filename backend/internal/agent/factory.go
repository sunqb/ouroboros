package agent

import (
	"fmt"
	"strings"
)

var SupportedAdapters = []string{"claude", "codex", "pi", "dsh", "mock"}

type Options struct {
	ClaudeModel string
	CodexModel  string
	PiModel     string
	DSHProfile  string
}

func NewAdapter(kind string) (Adapter, error) {
	return NewAdapterWithOptions(kind, Options{})
}

func NewAdapterWithOptions(kind string, opts Options) (Adapter, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "claude":
		a := NewClaudeCodeAdapter()
		if v := strings.TrimSpace(opts.ClaudeModel); v != "" {
			a.Model = v
		}
		return a, nil
	case "codex":
		a := NewCodexAdapter()
		if v := strings.TrimSpace(opts.CodexModel); v != "" {
			a.Model = v
		}
		return a, nil
	case "pi":
		a := NewPiAdapter()
		if v := strings.TrimSpace(opts.PiModel); v != "" {
			a.Model = v
		}
		return a, nil
	case "dsh":
		a := NewDSHAdapter()
		if v := strings.TrimSpace(opts.DSHProfile); v != "" {
			a.Profile = v
		}
		return a, nil
	case "mock":
		return NewMockAdapter(), nil
	default:
		return nil, fmt.Errorf("unsupported agent adapter %q (supported: %s)", kind, strings.Join(SupportedAdapters, ", "))
	}
}

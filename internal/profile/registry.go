package profile

// Registry holds all known TUI profiles and auto-detects which applies.
type Registry struct {
	profiles []TUIProfile
}

// NewRegistry creates a registry with all built-in profiles.
func NewRegistry() *Registry {
	return &Registry{
		profiles: []TUIProfile{
			&ClaudeCode{},
			&Codex{},
		},
	}
}

// Detect returns the first profile that matches the capture output, or nil.
func (r *Registry) Detect(captureOutput string) TUIProfile {
	for _, p := range r.profiles {
		if p.DetectTUI(captureOutput) {
			return p
		}
	}
	return nil
}

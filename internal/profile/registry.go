package profile

// Registry holds all known TUI profiles and detects which profile matches a frame.
type Registry struct {
	profiles []TUIProfile
}

// NewRegistry creates a registry with all built-in profiles in precedence order.
func NewRegistry() *Registry {
	return &Registry{
		profiles: []TUIProfile{
			&ClaudeCode{},
			&Agy{},
			&Codex{},
		},
	}
}

// Detect returns the first profile whose Observe matches captureOutput, along with
// that profile's Observation. Returns (nil, zero) when no profile matches.
func (r *Registry) Detect(captureOutput string) (TUIProfile, Observation) {
	for _, p := range r.profiles {
		if obs, ok := p.Observe(captureOutput); ok {
			return p, obs
		}
	}
	return nil, Observation{}
}

// Names returns the identifier of each registered profile in precedence order.
func (r *Registry) Names() []string {
	names := make([]string, len(r.profiles))
	for i, p := range r.profiles {
		names[i] = p.Name()
	}
	return names
}

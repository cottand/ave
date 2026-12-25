package agent

import (
	"fmt"
	"strings"

	"github.com/cottand/ave/internal/guard"
)

// Registry holds an agent for each available kind, in preference order; the
// first is the default for chats that haven't picked a model.
type Registry struct {
	agents []*Agent
}

func NewRegistry(agents ...*Agent) (*Registry, error) {
	if len(agents) == 0 {
		return nil, fmt.Errorf("no agent kinds available")
	}
	return &Registry{agents: agents}, nil
}

func (r *Registry) All() []*Agent { return r.agents }

func (r *Registry) Default() *Agent { return r.agents[0] }

func (r *Registry) Get(kind string) (*Agent, bool) {
	for _, a := range r.agents {
		if a.Info().Kind == kind {
			return a, true
		}
	}
	return nil, false
}

// For returns the agent for a kind, or the default when it isn't available.
func (r *Registry) For(kind string) *Agent {
	if a, ok := r.Get(kind); ok {
		return a
	}
	return r.Default()
}

// Resolve fills in defaults and rejects a kind, model or effort that isn't
// available. An empty kind means the default kind.
func (r *Registry) Resolve(ch Choice) (Choice, error) {
	a := r.Default()
	if ch.Kind != "" {
		var ok bool
		if a, ok = r.Get(ch.Kind); !ok {
			return Choice{}, fmt.Errorf("agent %q is not available", ch.Kind)
		}
	}
	resolved, err := a.Catalog().Resolve(ch)
	resolved.Kind = a.Info().Kind
	return resolved, err
}

// FromSettings is the choice a chat's pickers are set to, as a message sent
// now would carry. Settings that are no longer available fall back to the
// defaults.
func (r *Registry) FromSettings(settings map[string]string) Choice {
	kind, model, _ := ParseSelectedModel(settings[ModelSetting])
	effort := ""
	if a, ok := r.Get(kind); ok {
		effort = settings[a.Catalog().EffortSetting()]
	}
	if ch, err := r.Resolve(Choice{Kind: kind, Model: model, Effort: effort}); err == nil {
		return ch
	}
	ch, _ := r.Resolve(Choice{})
	return ch
}

// ParseSelectedModel splits a ModelSetting value into kind and model ID.
func ParseSelectedModel(value string) (kind, id string, ok bool) {
	return strings.Cut(value, "/")
}

// ValidateSetting checks a chat setting the user may change.
func (r *Registry) ValidateSetting(key, value string) error {
	switch key {
	case ModelSetting:
		kind, id, ok := ParseSelectedModel(value)
		if !ok {
			return fmt.Errorf("model must be <kind>/<model id>")
		}
		a, found := r.Get(kind)
		if !found {
			return fmt.Errorf("agent %q is not available", kind)
		}
		_, err := a.Catalog().Resolve(Choice{Model: id})
		return err
	case guard.ModeSetting:
		if _, ok := guard.ParseMode(value); !ok {
			return fmt.Errorf("unknown approval mode %q", value)
		}
		return nil
	}
	for _, a := range r.agents {
		if c := a.Catalog(); key == c.EffortSetting() {
			return c.ValidateSetting(key, value)
		}
	}
	return fmt.Errorf("unknown setting %q", key)
}

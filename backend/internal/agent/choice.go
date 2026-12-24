package agent

import (
	"fmt"
	"slices"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cottand/ave/internal/guard"
)

// ModelChoice is a model the user can pick for a message.
type ModelChoice struct {
	// ID identifies the model within its agent kind, e.g. "opus-5-6".
	ID    string `json:"id"`
	Label string `json:"label"`
	// Model is the name the model is called with, e.g. "claude-opus-5-6".
	Model string `json:"-"`
}

// Catalog is what the user can pick from. An empty Efforts means the model has
// no effort setting.
type Catalog struct {
	Kind string `json:"kind"`
	// Label names the kind in the model picker, e.g. "Claude subscription";
	// ShortLabel tells kinds apart next to the selected model.
	Label         string        `json:"label"`
	ShortLabel    string        `json:"shortLabel"`
	Models        []ModelChoice `json:"models"`
	DefaultModel  string        `json:"defaultModel"`
	Efforts       []string      `json:"efforts"`
	DefaultEffort string        `json:"defaultEffort"`
}

// ModelSetting is the chat setting holding the selected model, as
// "<kind>/<model ID>": the selection may name another agent kind's model.
const ModelSetting = "model.selected"

// EffortSetting is the chat setting holding the selected effort, which is
// specific to the agent kind.
func (c Catalog) EffortSetting() string {
	return "models." + c.Kind + ".effort.selected"
}

// SelectedModel is the ModelSetting value for a model of this catalog.
func (c Catalog) SelectedModel(id string) string {
	return c.Kind + "/" + id
}

// ValidateSetting checks a chat setting the user may change.
func (c Catalog) ValidateSetting(key, value string) error {
	switch key {
	case ModelSetting:
		kind, id, ok := strings.Cut(value, "/")
		if !ok || kind != c.Kind {
			return fmt.Errorf("model must be one of %s's models, as %s/<id>", c.Kind, c.Kind)
		}
		_, err := c.Resolve(Choice{Model: id})
		return err
	case guard.ModeSetting:
		if _, ok := guard.ParseMode(value); !ok {
			return fmt.Errorf("unknown approval mode %q", value)
		}
		return nil
	case c.EffortSetting():
		if !slices.Contains(c.Efforts, value) {
			return fmt.Errorf("unknown effort %q", value)
		}
		return nil
	default:
		return fmt.Errorf("unknown setting %q", key)
	}
}

// ModelName is the name to call a catalog model with, or "" if it's unknown.
func (c Catalog) ModelName(id string) string {
	for _, m := range c.Models {
		if m.ID == id {
			return m.Model
		}
	}
	return ""
}

// Choice is the model and effort a message asked for. Empty fields mean the
// catalog's defaults.
type Choice struct {
	Kind   string
	Model  string
	Effort string
}

// Resolve fills in defaults and rejects anything not in the catalog.
func (c Catalog) Resolve(ch Choice) (Choice, error) {
	if ch.Model == "" {
		ch.Model = c.DefaultModel
	}
	if !slices.ContainsFunc(c.Models, func(m ModelChoice) bool { return m.ID == ch.Model }) {
		return Choice{}, fmt.Errorf("unknown model %q", ch.Model)
	}
	if len(c.Efforts) == 0 {
		ch.Effort = ""
		return ch, nil
	}
	if ch.Effort == "" {
		ch.Effort = c.DefaultEffort
	}
	if !slices.Contains(c.Efforts, ch.Effort) {
		return Choice{}, fmt.Errorf("unknown effort %q", ch.Effort)
	}
	return ch, nil
}

// ModelOptions are ave's per-call settings that Eino has no common option for.
type ModelOptions struct {
	Effort string
}

func WithEffort(effort string) model.Option {
	return model.WrapImplSpecificOptFn(func(o *ModelOptions) { o.Effort = effort })
}

func GetModelOptions(opts ...model.Option) ModelOptions {
	return *model.GetImplSpecificOptions(&ModelOptions{}, opts...)
}

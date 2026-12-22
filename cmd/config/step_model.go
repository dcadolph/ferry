package config

import (
	"strings"

	"github.com/spf13/pflag"
)

// KeyStepModel is the step-model flag name.
const KeyStepModel = "step-model"

// DefaultStepModel is empty, which runs every step on the --model model.
var DefaultStepModel []string

// FlagStepModel gives one step its own model. It can repeat, and one use can hold a
// comma-separated list.
var FlagStepModel = pflag.Flag{
	Name:     KeyStepModel,
	Usage:    "Model for one step, e.g. scout=claude-fable-5-2. It wins over --model. Repeat it or use commas.",
	Value:    &FlagSliceValue{},
	DefValue: strings.Join(DefaultStepModel, ","),
}

// StepModel returns the step=model pairs, in the order given.
func StepModel() []string { return loadStrings(KeyStepModel, DefaultStepModel) }

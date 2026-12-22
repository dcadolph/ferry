package config

import (
	"strconv"

	"github.com/spf13/pflag"
)

// KeyShowWork is the show-work flag name.
const KeyShowWork = "show-work"

// DefaultShowWork is false, meaning only the winning analogy is printed.
var DefaultShowWork = false

// FlagShowWork adds the skeleton, images, drafts, and rankings to the text output.
var FlagShowWork = pflag.Flag{
	Name:        KeyShowWork,
	Usage:       "Also print the skeleton, every image and draft, and the rankings.",
	Value:       &FlagValue{Val: strconv.FormatBool(DefaultShowWork), ValType: "bool"},
	DefValue:    strconv.FormatBool(DefaultShowWork),
	NoOptDefVal: "true",
}

// ShowWork reports whether the text output should include the skeleton, images, drafts, and rankings.
func ShowWork() bool { return loadBool(KeyShowWork, DefaultShowWork) }

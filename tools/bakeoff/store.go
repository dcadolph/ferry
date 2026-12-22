package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Names of the files a bake-off keeps in its folder.
const (
	// ledgerFile records every model call and its price.
	ledgerFile = "spending.jsonl"
	// skeletonsFile keeps the yardstick's skeletons, so tuning the gate pays for them once.
	skeletonsFile = "skeletons.json"
	// linesFile keeps the line each source gave for each situation.
	linesFile = "lines.json"
	// votesFile keeps the owner's answers.
	votesFile = "votes.json"
	// resultsDir holds the full result behind each line from the new ferry.
	resultsDir = "results"
)

// loadJSON reads the JSON file at path into out. A file that does not exist leaves out alone.
func loadJSON(path string, out any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStore, err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrStore, path, err)
	}
	return nil
}

// saveJSON writes v to path as indented JSON, creating its folder. It writes a new file and
// moves it into place, so a run that is stopped never leaves half a file.
func saveJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: %s: %w", ErrStore, path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("%w: %w", ErrStore, err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("%w: %w", ErrStore, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("%w: %w", ErrStore, err)
	}
	return nil
}

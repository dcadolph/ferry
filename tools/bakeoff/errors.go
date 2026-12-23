package main

import "errors"

var (
	// ErrUsage means the command line could not be used.
	ErrUsage = errors.New("usage")
	// ErrBudget means the next model call could pass the spending limit.
	ErrBudget = errors.New("spending limit reached")
	// ErrLedger means the record of what was spent could not be read or written.
	ErrLedger = errors.New("spending record")
	// ErrEntries means a file of situations or lines could not be read as entries.
	ErrEntries = errors.New("bad entries")
	// ErrSource means a source gave no line because something broke.
	ErrSource = errors.New("source failed")
	// ErrTaste means the gate or the judge missed its target on the yardstick.
	ErrTaste = errors.New("missed the yardstick's target")
	// ErrUnfinished means there is not enough saved work for the command to go on.
	ErrUnfinished = errors.New("unfinished")
	// ErrStore means a saved file could not be read or written.
	ErrStore = errors.New("saved file")
)

package config

import "strings"

// Issue describes one invalid or missing variable. It never carries the
// variable's value.
type Issue struct {
	Var  string
	Rule string
}

// Error lists every invalid or missing variable by name.
type Error struct {
	Issues []Issue
}

func (e *Error) Error() string {
	parts := make([]string, 0, len(e.Issues))
	for _, is := range e.Issues {
		parts = append(parts, is.Var+" ("+is.Rule+")")
	}
	return "config: invalid or missing env vars: " + strings.Join(parts, ", ")
}

// Vars returns the names of the offending variables.
func (e *Error) Vars() []string {
	names := make([]string, 0, len(e.Issues))
	for _, is := range e.Issues {
		names = append(names, is.Var)
	}
	return names
}

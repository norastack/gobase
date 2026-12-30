// Package cli wires explicit I/O streams and reviewed command identifiers
// into Cobra clients without reading process arguments or environment.
package cli

import (
	"errors"
	"io"
	"reflect"
	"regexp"

	"github.com/spf13/cobra"
)

var (
	ErrStreams = errors.New("cli: command and all streams are required")
	ErrCommand = errors.New("cli: invalid or unregistered command")
)

// Streams separates machine-readable output from diagnostics.
type Streams struct {
	In       io.Reader
	Out, Err io.Writer
}

func missing(v any) bool {
	if v == nil {
		return true
	}
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return r.IsNil()
	}
	return false
}

// Apply configures a command before execution. Descendants inherit streams
// unless they override them. Writers remain owned by the caller.
func (s Streams) Apply(cmd *cobra.Command) error {
	if cmd == nil || missing(s.In) || missing(s.Out) || missing(s.Err) {
		return ErrStreams
	}
	cmd.SetIn(s.In)
	cmd.SetOut(s.Out)
	cmd.SetErr(s.Err)
	return nil
}

// Commands maps trusted command instances to fixed, transport-safe identifiers.
type Commands struct{ names map[*cobra.Command]string }

var identifier = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,63}$`)

// NewCommands copies a nonempty command allowlist. Identifiers must be unique.
func NewCommands(names map[*cobra.Command]string) (*Commands, error) {
	if len(names) == 0 {
		return nil, ErrCommand
	}
	seen := make(map[string]bool, len(names))
	copied := make(map[*cobra.Command]string, len(names))
	for cmd, name := range names {
		if cmd == nil || !identifier.MatchString(name) || seen[name] {
			return nil, ErrCommand
		}
		seen[name] = true
		copied[cmd] = name
	}
	return &Commands{names: copied}, nil
}

// ID looks up the exact command without inspecting command paths, argv or
// flags. Concurrent lookups are safe. Unregistered subcommands do not inherit.
func (c Commands) ID(cmd *cobra.Command) (string, error) {
	name, ok := c.names[cmd]
	if !ok {
		return "", ErrCommand
	}
	return name, nil
}

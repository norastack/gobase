package cli_test

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"github.com/norastack/gobase/cli"
)

func ExampleStreams() {
	var output, diagnostics bytes.Buffer
	cmd := &cobra.Command{Use: "show", RunE: func(cmd *cobra.Command, _ []string) error {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), "ready"); err != nil {
			return err
		}
		_, err := fmt.Fprintln(cmd.ErrOrStderr(), "done")
		return err
	}}
	streams := cli.Streams{In: strings.NewReader(""), Out: &output, Err: &diagnostics}
	if err := streams.Apply(cmd); err != nil {
		panic(err)
	}
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		panic(err)
	}
	fmt.Print(output.String(), diagnostics.String())
	// Output:
	// ready
	// done
}

func TestStreams(t *testing.T) {
	root := &cobra.Command{Use: "root"}
	run := &cobra.Command{Use: "child", RunE: func(cmd *cobra.Command, _ []string) error {
		if _, err := fmt.Fprint(cmd.ErrOrStderr(), "diagnostic"); err != nil {
			return err
		}
		_, err := io.Copy(cmd.OutOrStdout(), cmd.InOrStdin())
		return err
	}}
	root.AddCommand(run)
	var out, diag bytes.Buffer
	var nilReader *bytes.Reader
	streams := cli.Streams{In: nilReader, Out: &out, Err: &diag}
	if err := streams.Apply(root); err != cli.ErrStreams {
		t.Fatal(err)
	}
	streams.In = strings.NewReader("data")
	if err := streams.Apply(root); err != nil {
		t.Fatal(err)
	}
	root.SetArgs([]string{"child"})
	if err := root.Execute(); err != nil || out.String() != "data" || diag.String() != "diagnostic" {
		t.Fatal(err, out.String(), diag.String())
	}
}

func TestCommands(t *testing.T) {
	a, b := &cobra.Command{Use: "name [secret]"}, &cobra.Command{Use: "name"}
	for _, invalid := range []map[*cobra.Command]string{nil, {nil: "bad"}, {a: "bad\nname"}, {a: "same", b: "same"}} {
		if _, err := cli.NewCommands(invalid); err != cli.ErrCommand {
			t.Fatal(err)
		}
	}
	names := map[*cobra.Command]string{a: "resource.show"}
	commands, err := cli.NewCommands(names)
	if err != nil {
		t.Fatal(err)
	}
	names[a] = "changed"
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			if name, err := commands.ID(a); err != nil || name != "resource.show" {
				t.Error(name, err)
			}
			if name, err := commands.ID(b); err != cli.ErrCommand || name != "" {
				t.Error(name, err)
			}
		})
	}
	wg.Wait()
}

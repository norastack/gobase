package app_test

import (
	"fmt"

	"github.com/norastack/gobase/app"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func ExampleNew() {
	var limit int
	cmd, err := app.New(app.Config{
		Use:      "list TEAM",
		Short:    "List a team's jobs",
		Args:     cobra.ExactArgs(1),
		NoConfig: true,
		Options: app.FlagsFunc(func(fs *pflag.FlagSet) {
			fs.IntVar(&limit, "limit", 20, "maximum jobs")
		}),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), args[0], limit)
			return err
		},
	})
	if err != nil {
		panic(err)
	}
	cmd.SetArgs([]string{"platform", "--limit=3"})
	if err := cmd.Execute(); err != nil {
		panic(err)
	}
	// Output: platform 3
}

package app

import (
	"fmt"

	"github.com/spf13/cobra"
)

// version is the running binary's release version, set by Run.
var version = "dev"

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the lydite version",
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "lydite v%s\n", version)
			return err
		},
	}
}

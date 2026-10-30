package version

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

func NewCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print build version information",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return write(cmd.OutOrStdout(), Get())
		},
	}
}

func write(out io.Writer, info Info) error {
	_, err := fmt.Fprintf(out,
		"GitVersion:   %s\nGitCommit:    %s\nGitTreeState: %s\nBuildDate:    %s\nGoVersion:    %s\nPlatform:     %s\n",
		info.GitVersion, info.GitCommit, info.GitTreeState, info.BuildDate, info.GoVersion, info.Platform)
	if err != nil {
		return fmt.Errorf("write version info: %w", err)
	}
	return nil
}

package cmd

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/suhlig/wtg/internal/state"
)

// PathCommand returns the `wtg path` command (hidden; used by shell wcd functions).
func PathCommand() *cli.Command {
	return &cli.Command{
		Name:      "path",
		Usage:     "print the root path of a workspace",
		ArgsUsage: "<workspace>",
		Description: `Prints the absolute root path of a workspace to stdout. This backs the
wcd shell helper, which uses it to cd into a workspace by name.`,
		Hidden:        true,
		ShellComplete: completeSpaces,
		Flags: []cli.Flag{
			outputFormatFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() == 0 {
				return fmt.Errorf("missing required argument: <workspace>")
			}
			if err := validateFormat(cmd.String("format")); err != nil {
				return err
			}
			// "." means the workspace containing the current directory.
			name, err := resolveSpaceArg(cmd.Args().First(), false)
			if err != nil {
				return err
			}
			return RunPath(name, cmd.String("format"), os.Stdout)
		},
	}
}

// RunPath prints the root path of the named workspace, as plain text or as a
// one-field JSON object.
func RunPath(name, format string, out io.Writer) error {
	if err := validateFormat(format); err != nil {
		return err
	}
	sp, err := state.Load(name)
	if err != nil {
		return err
	}
	if formatIsJSON(format) {
		return writeJSON(out, struct {
			SchemaVersion int    `json:"schema_version"`
			Path          string `json:"path"`
		}{SchemaVersion: jsonSchemaVersion, Path: sp.Path})
	}
	_, err = fmt.Fprintln(out, sp.Path)
	return err
}

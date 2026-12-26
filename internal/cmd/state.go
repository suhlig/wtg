package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
	"github.com/suhlig/wtg/internal/ui"
)

// StateCommand returns the `wtg state` command group (ADR 0045).
func StateCommand(fsys ...trace.FS) *cli.Command {
	return &cli.Command{
		Name:  "state",
		Usage: "inspect and manage workspace state",
		Description: `Workspace state lives with the workspace in <workspace>/.wtg/state.yaml.
A regenerable cache index at $XDG_STATE_HOME/wtg/index.yaml remembers where
workspaces are, including ones whose directory was removed outside wtg.`,
		Commands: []*cli.Command{
			{
				Name:          "show",
				Usage:         "show a workspace's state record",
				ArgsUsage:     "[<workspace>]",
				ShellComplete: completeSpaces,
				Description: `Prints the state record for a workspace and where it was loaded from.
Without an argument it uses the workspace containing the current directory.`,
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return RunStateShow(cmd.Args().Slice(), os.Stdout)
				},
			},
			{
				Name:      "migrate",
				Usage:     "move legacy XDG workspace state into each workspace",
				ArgsUsage: "",
				Description: `Copies every legacy $XDG_DATA_HOME/wtg/spaces/<name>.yaml file into
<workspace>/.wtg/state.yaml and updates the index. Legacy files are left in
place for one release. A workspace whose directory is missing keeps its
legacy file and is reported.`,
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if err := configureStateRoot(cmd); err != nil {
						return err
					}
					return RunStateMigrate(os.Stdout, fsys...)
				},
			},
			{
				Name:      "reindex",
				Usage:     "rebuild the workspace cache index from spaces.root_dir",
				ArgsUsage: "",
				Description: `Scans spaces.root_dir at depth 1 for .wtg/state.yaml and rewrites
$XDG_STATE_HOME/wtg/index.yaml. Reports duplicate workspace names.`,
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if err := configureStateRoot(cmd); err != nil {
						return err
					}
					return RunStateReindex(os.Stdout, fsys...)
				},
			},
			{
				Name:          "forget",
				Usage:         "drop a hand-deleted workspace from the index",
				ArgsUsage:     "<workspace>",
				ShellComplete: completeSpaces,
				Description: `Removes a workspace's entry from the cache index without touching
its files. Use it after removing a workspace directory outside wtg.`,
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.Args().Len() != 1 {
						return fmt.Errorf("usage: wtg state forget <workspace>")
					}
					return RunStateForget(cmd.Args().First(), os.Stdout, fsys...)
				},
			},
		},
	}
}

func configureStateRoot(cmd *cli.Command) error {
	cfg, err := config.Load(cmd.Root().String("config"))
	if err != nil {
		return err
	}
	state.SetSpacesRoot(cfg.Spaces.RootDir)
	return nil
}

// RunStateShow prints the state record of a workspace. When args is empty or
// ".", the workspace containing the current directory is used.
func RunStateShow(args []string, out io.Writer) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: wtg state show [<workspace>]")
	}
	name := ""
	if len(args) == 1 && !isDotArg(args[0]) {
		name = args[0]
	} else {
		entries, err := state.ListEntries()
		if err != nil {
			return fmt.Errorf("list spaces: %w", err)
		}
		if sp := entryContainingCWD(entries); sp != nil {
			name = sp.Name
		} else {
			return fmt.Errorf("no workspace found for current directory; specify one explicitly")
		}
	}
	info, err := state.LoadDetailed(name)
	if err != nil {
		return fmt.Errorf("load space %q: %w", name, err)
	}
	sp := info.Space
	var b strings.Builder
	fmt.Fprintf(&b, "name: %s\n", sp.Name)
	fmt.Fprintf(&b, "path: %s\n", sp.Path)
	fmt.Fprintf(&b, "branch: %s\n", sp.Branch)
	fmt.Fprintf(&b, "schema_version: %d\n", sp.SchemaVersion)
	fmt.Fprintf(&b, "created_at: %s\n", sp.CreatedAt.Format("2006-01-02T15:04:05Z07:00"))
	fmt.Fprintf(&b, "go_workspace: %v\n", sp.GoWorkspace)
	source := sp.Source()
	if source == "" {
		source = "local"
	}
	fmt.Fprintf(&b, "source: %s\n", source)
	fmt.Fprintf(&b, "state_file: %s\n", state.LocalStatePath(sp.Path))
	if len(sp.Repos) > 0 {
		b.WriteString("repos:\n")
		for _, r := range sp.Repos {
			kind := "worktree"
			switch {
			case r.Symlink:
				kind = "symlink"
			case r.ReadOnly:
				kind = "read-only @" + r.Ref
			}
			fmt.Fprintf(&b, "  %s  %s -> %s  (%s)\n", r.Name, r.RepoPath, r.WorktreePath, kind)
			if r.Base != "" {
				fmt.Fprintf(&b, "    base: %s\n", r.Base)
			}
		}
	}
	if info.Conflict {
		fmt.Fprintf(&b, "%s legacy state differs (%s); local state wins, run `wtg state migrate` to review\n",
			ui.SymWarn, state.DataDir())
	}
	_, err = fmt.Fprint(out, b.String())
	return err
}

// RunStateMigrate moves legacy state files into their workspaces.
func RunStateMigrate(out io.Writer, fsys ...trace.FS) error {
	report, err := state.Migrate(fsys...)
	if err != nil {
		return err
	}
	if len(report) == 0 {
		_, _ = fmt.Fprintln(out, "No legacy state files to migrate.")
		return nil
	}
	for _, e := range report {
		sym := ui.SymOK
		switch e.Outcome {
		case "failed", "missing directory", "conflict":
			sym = ui.SymWarn
		case "would migrate":
			sym = ui.SymPlan
		}
		line := fmt.Sprintf("%s %s: %s", sym, e.Name, e.Outcome)
		if e.Message != "" {
			line += " — " + e.Message
		}
		_, _ = fmt.Fprintln(out, line)
	}
	return nil
}

// RunStateReindex rebuilds the workspace index from spaces.root_dir.
func RunStateReindex(out io.Writer, fsys ...trace.FS) error {
	var f trace.FS = trace.NewOsFS(nil)
	if len(fsys) > 0 && fsys[0] != nil {
		f = fsys[0]
	}
	n, err := state.Reindex(fsys...)
	if err != nil {
		return err
	}
	if trace.IsDry(f) {
		_, _ = fmt.Fprintf(out, "%s would index %d workspace(s) in %s\n", ui.SymPlan, n, state.IndexPath())
		return nil
	}
	_, _ = fmt.Fprintf(out, "%s indexed %d workspace(s) in %s\n", ui.SymOK, n, state.IndexPath())
	return nil
}

// RunStateForget removes a workspace from the index and, when its workspace
// directory no longer exists, the stale legacy state file as well.
func RunStateForget(name string, out io.Writer, fsys ...trace.FS) error {
	res, err := state.Forget(name, fsys...)
	if err != nil {
		return err
	}
	var f trace.FS = trace.NewOsFS(nil)
	if len(fsys) > 0 && fsys[0] != nil {
		f = fsys[0]
	}
	dry := trace.IsDry(f)
	if !res.Index && !res.Legacy {
		_, _ = fmt.Fprintf(out, "%s %s was not in the index\n", ui.SymWarn, name)
	} else if dry {
		if res.Index {
			_, _ = fmt.Fprintf(out, "%s would forget %s\n", ui.SymPlan, name)
		}
		if res.Legacy {
			_, _ = fmt.Fprintf(out, "%s would remove the stale legacy state file\n", ui.SymPlan)
		}
	} else {
		if res.Index {
			_, _ = fmt.Fprintf(out, "%s forgot %s\n", ui.SymOK, name)
		}
		if res.Legacy {
			_, _ = fmt.Fprintf(out, "%s removed the stale legacy state file\n", ui.SymOK)
		}
	}
	if res.LegacyKept != "" {
		_, _ = fmt.Fprintf(out, "  %s legacy state kept: the workspace still exists; run wtg state migrate\n", ui.SymWarn)
	}
	return nil
}

// entryContainingCWD returns the entry whose path contains the current working
// directory, or nil.
func entryContainingCWD(entries []state.Entry) *state.Entry {
	cwd, err := os.Getwd()
	if err != nil {
		return nil
	}
	for i := range entries {
		if entries[i].Path == "" {
			continue
		}
		rel, err := filepath.Rel(entries[i].Path, cwd)
		if err == nil && !strings.HasPrefix(rel, "..") {
			return &entries[i]
		}
	}
	return nil
}

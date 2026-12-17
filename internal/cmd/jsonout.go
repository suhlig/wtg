package cmd

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/urfave/cli/v3"
)

// jsonSchemaVersion is the schema_version emitted by every --format=json
// command (ADR 0031 D2). Bump only with a documented schema change.
const jsonSchemaVersion = 1

// outputFormatFlag returns the per-command --format flag (ADR 0031 D1).
func outputFormatFlag() cli.Flag {
	return &cli.StringFlag{
		Name:  "format",
		Value: "table",
		Usage: "output format: table or json",
	}
}

func validateFormat(format string) error {
	switch format {
	case "", "table", "json":
		return nil
	default:
		return fmt.Errorf("invalid --format %q: use table or json", format)
	}
}

// writeJSON writes v to w as indented JSON with no HTML escaping and a trailing
// newline. Callers share their result structs between table and JSON renderers
// (ADR 0031 D3).
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func formatIsJSON(format string) bool { return format == "json" }

// RequestedJSON reports whether a raw CLI argument list asks for JSON output
// via --format=json or --format json. main uses it before the subcommand's
// flags are parsed, so dry-run headers and plans can stay off stdout
// (ADR 0031 D5).
func RequestedJSON(args []string) bool {
	for i, a := range args {
		if a == "--format=json" {
			return true
		}
		if a == "--format" && i+1 < len(args) && args[i+1] == "json" {
			return true
		}
	}
	return false
}

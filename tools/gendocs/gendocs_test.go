package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateDocs(t *testing.T) {
	tmpDir := t.TempDir()

	app := buildApp()
	cliPath := filepath.Join(tmpDir, "cli.md")
	if err := generateCLIReference(app, cliPath); err != nil {
		t.Fatalf("generateCLIReference failed: %v", err)
	}

	data, err := os.ReadFile(cliPath)
	if err != nil {
		t.Fatalf("read cli.md failed: %v", err)
	}

	content := string(data)
	if len(content) == 0 {
		t.Errorf("expected non-empty cli.md")
	}

	// Check that main commands and descriptions are included
	for _, expected := range []string{"wtg new", "wtg delete", "wtg land", "wtg repo", "wtg config"} {
		if !stringsContains(content, expected) {
			t.Errorf("expected %q in cli.md", expected)
		}
	}

	configPath := filepath.Join(tmpDir, "config.md")
	if err := generateConfigReference(configPath); err != nil {
		t.Fatalf("generateConfigReference failed: %v", err)
	}

	readOnlyPath := filepath.Join(tmpDir, "read-only.md")
	if err := generateReadOnlyReference(readOnlyPath); err != nil {
		t.Fatalf("generateReadOnlyReference failed: %v", err)
	}
}

func TestEscapeText(t *testing.T) {
	for in, want := range map[string]string{
		"see wtg <cmd> --help":          "see wtg &lt;cmd&gt; --help",
		"keep `<repo>` as it is":        "keep `<repo>` as it is",
		"<a> and `<b>` and <c>":         "&lt;a&gt; and `<b>` and &lt;c&gt;",
		"no placeholders":               "no placeholders",
		"unbalanced ` <x> stays inside": "unbalanced ` <x> stays inside",
	} {
		if got := escapeText(in); got != want {
			t.Errorf("escapeText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReferenceHasNoRawPlaceholders(t *testing.T) {
	cliPath := filepath.Join(t.TempDir(), "cli.md")
	if err := generateCLIReference(buildApp(), cliPath); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(cliPath)
	if err != nil {
		t.Fatal(err)
	}
	inFence := false
	for n, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		outside := strings.Split(line, "`")
		for i := 0; i < len(outside); i += 2 {
			if strings.ContainsAny(outside[i], "<>") {
				t.Errorf("cli.md line %d has a raw < or > outside code: %q", n+1, line)
			}
		}
	}
}

func stringsContains(s, substr string) bool {
	return len(s) >= len(substr) && filepath.Join(s, "") != "" && (s == substr || len(s) > 0 && filepath.Base(s) != "" && (s != "" && contains(s, substr)))
}

func contains(s, substr string) bool {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type TranscriptData struct {
	ID    string `json:"id"`
	Steps []struct {
		Index       int    `json:"index"`
		Command     string `json:"command"`
		OutputRaw   string `json:"output_raw"`
		OutputPlain string `json:"output_plain"`
	} `json:"steps"`
}

// shortcodeRegex matches the Hugo shortcode that renders a transcript step
// (ADR 0028 D4): {{< transcript id="new-workspace" step="2" >}}.
var shortcodeRegex = regexp.MustCompile(`\{\{<\s*transcript\s+id="([^"]+)"\s+step="(\d+)"\s*>\}\}`)

// strayTranscriptRegex finds anything that mentions the transcript shortcode
// but is not in the form above, such as a misspelt attribute. Hugo would fail
// on it too, but this reports the page and all of them at once.
var strayTranscriptRegex = regexp.MustCompile(`\{\{<?\s*/?transcript\b[^}]*\}\}`)

// zolaSyntaxRegex finds Tera tags left over from the Zola site. Hugo renders
// them as literal text without a warning, so the content check is the only
// thing that catches them (ADR 0028 D4).
var zolaSyntaxRegex = regexp.MustCompile(`\{%|\]\(@/`)

// shellBlocks returns the lines inside fenced code blocks that are marked sh,
// bash or zsh, or not marked at all. A regular expression cannot do this: it
// takes a closing fence followed by prose for an opening one.
func shellBlocks(content string) []string {
	var lines []string
	inBlock, shell := false, false
	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if inBlock {
				inBlock = false
				continue
			}
			inBlock = true
			switch strings.TrimPrefix(trimmed, "```") {
			case "", "sh", "bash", "zsh":
				shell = true
			default:
				shell = false
			}
			continue
		}
		if inBlock && shell {
			lines = append(lines, line)
		}
	}
	return lines
}

// handTypedAllowed lists the pages that may show a `wtg` command that no
// transcript produced. Keep it empty unless a page has a reason that is written
// down here; each entry is a place where the ADR 0027 D2 guarantee does not hold.
var handTypedAllowed = map[string]bool{}

// allowedHandTypedCommand covers commands that cannot run in the sandbox:
// shell integration is installed into the user's own shell, not run by wtg.
func allowedHandTypedCommand(line string) bool {
	return strings.Contains(line, "completion")
}

func main() {
	contentDir := "site/content"
	dataDir := "site/data/transcripts"

	if err := checkTranscripts(dataDir); err != nil {
		fmt.Fprintf(os.Stderr, "transcript check error: %v\n", err)
		os.Exit(1)
	}

	if err := checkContent(contentDir, dataDir); err != nil {
		fmt.Fprintf(os.Stderr, "content check error: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("Documentation and transcripts checks passed successfully.")
}

func checkTranscripts(dataDir string) error {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return fmt.Errorf("read transcripts dir: %w", err)
	}

	tempPatterns := []string{
		"/var/folders",
		"/private/var",
		"/tmp/wtg-acceptance",
		"wtg-acceptance-",
		"/Users/",
		"/home/",
	}

	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dataDir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		var t TranscriptData
		if err := json.Unmarshal(data, &t); err != nil {
			return fmt.Errorf("invalid json in %s: %w", path, err)
		}

		for _, step := range t.Steps {
			for _, pat := range tempPatterns {
				if strings.Contains(step.OutputPlain, pat) || strings.Contains(step.OutputRaw, pat) {
					return fmt.Errorf("path leak found in %s step %d: contains %q", path, step.Index, pat)
				}
			}
		}
	}
	return nil
}

func checkContent(contentDir, dataDir string) error {
	loadedTranscripts := make(map[string]map[int]bool)

	// Load available transcripts
	entries, _ := os.ReadDir(dataDir)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		data, err := os.ReadFile(filepath.Join(dataDir, e.Name()))
		if err != nil {
			continue
		}
		var t TranscriptData
		if err := json.Unmarshal(data, &t); err == nil {
			steps := make(map[int]bool)
			for _, s := range t.Steps {
				steps[s.Index] = true
			}
			loadedTranscripts[id] = steps
		}
	}

	var errors []string

	err := filepath.Walk(contentDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".md") {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		content := string(data)

		// Check for shortcode targets
		matches := shortcodeRegex.FindAllStringSubmatch(content, -1)
		for _, m := range matches {
			id, stepStr := m[1], m[2]
			var step int
			_, _ = fmt.Sscanf(stepStr, "%d", &step)
			steps, exists := loadedTranscripts[id]
			if !exists {
				errors = append(errors, fmt.Sprintf("%s: referenced transcript %q not found", path, id))
			} else if !steps[step] {
				errors = append(errors, fmt.Sprintf("%s: step %d in transcript %q not found", path, step, id))
			}
		}
		if zolaSyntaxRegex.MatchString(content) {
			errors = append(errors, fmt.Sprintf("%s: Zola syntax ({%% … %%} or an @/ link) is not rendered by Hugo; use the transcript shortcode and relative .md links", path))
		}
		if strays := len(strayTranscriptRegex.FindAllString(content, -1)); strays != len(matches) {
			errors = append(errors, fmt.Sprintf("%s: %d transcript call(s) not in the form {{< transcript id=\"…\" step=\"N\" >}}", path, strays-len(matches)))
		}

		// D2: commands and output on the site come from transcripts. Every
		// guide and the FAQ is checked; only the pages in handTypedAllowed may
		// show a hand-typed `wtg` command.
		rel, _ := filepath.Rel(contentDir, path)
		rel = filepath.ToSlash(rel)
		if (strings.HasPrefix(rel, "guides/") || strings.HasPrefix(rel, "faq/")) && !handTypedAllowed[rel] {
			for _, line := range shellBlocks(content) {
				line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "$ "))
				if strings.HasPrefix(line, "wtg ") && !allowedHandTypedCommand(line) {
					errors = append(errors, fmt.Sprintf("%s: found hand-typed command block %q instead of transcript shortcode", path, line))
				}
			}
		}

		return nil
	})

	if err != nil {
		return err
	}

	if len(errors) > 0 {
		return fmt.Errorf("check failed:\n%s", strings.Join(errors, "\n"))
	}

	return nil
}

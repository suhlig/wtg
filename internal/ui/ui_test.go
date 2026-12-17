package ui

import (
	"strings"
	"testing"
)

func TestAutoColor(t *testing.T) {
	getenv := func(m map[string]string) func(string) string {
		return func(key string) string { return m[key] }
	}

	tests := []struct {
		name string
		env  map[string]string
		tty  bool
		want bool
	}{
		{"tty uses color", nil, true, true},
		{"pipe does not", nil, false, false},
		{"NO_COLOR disables even on a tty", map[string]string{"NO_COLOR": "1"}, true, false},
		{"empty NO_COLOR is ignored", map[string]string{"NO_COLOR": ""}, true, true},
		{"TERM=dumb disables even on a tty", map[string]string{"TERM": "dumb"}, true, false},
		{"TERM=DUMB is case-insensitive", map[string]string{"TERM": "DUMB"}, true, false},
		{"CLICOLOR_FORCE enables on a pipe", map[string]string{"CLICOLOR_FORCE": "1"}, false, true},
		{"CLICOLOR_FORCE=0 does not force", map[string]string{"CLICOLOR_FORCE": "0"}, false, false},
		{"CLICOLOR_FORCE beats NO_COLOR", map[string]string{"CLICOLOR_FORCE": "1", "NO_COLOR": "1"}, false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := autoColor(getenv(tt.env), tt.tty); got != tt.want {
				t.Errorf("autoColor() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestConfigure(t *testing.T) {
	old := Color
	t.Cleanup(func() {
		if old {
			_ = Configure("always")
		} else {
			_ = Configure("never")
		}
	})

	t.Run("always enables styles and decoration", func(t *testing.T) {
		if err := Configure("always"); err != nil {
			t.Fatalf("Configure(always): %v", err)
		}
		if !Color {
			t.Fatal("Color = false, want true")
		}
		if got := OK.Render("x"); !strings.Contains(got, "\x1b[") {
			t.Errorf("OK.Render(x) = %q, want ANSI", got)
		}
		if got := SectionHeader("REPOS"); !strings.Contains(got, "─") {
			t.Errorf("SectionHeader(REPOS) = %q, want rule", got)
		}
	})

	t.Run("never disables styles and decoration", func(t *testing.T) {
		if err := Configure("never"); err != nil {
			t.Fatalf("Configure(never): %v", err)
		}
		if Color {
			t.Fatal("Color = true, want false")
		}
		if got := OK.Render("x"); got != "x" {
			t.Errorf("OK.Render(x) = %q, want plain x", got)
		}
		if got := SectionHeader("REPOS"); got != "REPOS" {
			t.Errorf("SectionHeader(REPOS) = %q, want plain REPOS", got)
		}
	})

	t.Run("auto honours NO_COLOR", func(t *testing.T) {
		t.Setenv("NO_COLOR", "1")
		t.Setenv("CLICOLOR_FORCE", "")
		if err := Configure("auto"); err != nil {
			t.Fatalf("Configure(auto): %v", err)
		}
		if Color {
			t.Fatal("Color = true with NO_COLOR, want false")
		}
	})

	t.Run("auto honours CLICOLOR_FORCE", func(t *testing.T) {
		t.Setenv("NO_COLOR", "")
		t.Setenv("CLICOLOR_FORCE", "1")
		if err := Configure("auto"); err != nil {
			t.Fatalf("Configure(auto): %v", err)
		}
		if !Color {
			t.Fatal("Color = false with CLICOLOR_FORCE, want true")
		}
	})

	t.Run("invalid mode", func(t *testing.T) {
		if err := Configure("sometimes"); err == nil {
			t.Fatal("Configure(sometimes) succeeded, want error")
		}
	})
}

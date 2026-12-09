package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MihkelHunter/GOCompileXpp/internal/ax"
)

func TestParseAxArgs(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		dir      string
		elements []string
		note     string
	}{
		{"no args", nil, "", nil, ""},
		{"folder first", []string{"proj", "-note", "why"}, "proj", nil, "why"},
		{"flags first", []string{"-note", "why", "proj"}, "proj", nil, "why"},
		{"elements around folder", []string{"-element", `\Classes\A`, "proj", "-element", `\Classes\B`}, "proj",
			[]string{`\Classes\A`, `\Classes\B`}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o, help, err := parseAxArgs(tc.args)
			if err != nil || help {
				t.Fatalf("got help=%v err=%v", help, err)
			}
			if o.ProjectDir != tc.dir || o.Note != tc.note || !reflect.DeepEqual([]string(o.Elements), tc.elements) {
				t.Errorf("got dir=%q note=%q elements=%q", o.ProjectDir, o.Note, o.Elements)
			}
			if o.Timeout != 900*time.Second {
				t.Errorf("default timeout %v, want 900s", o.Timeout)
			}
		})
	}
}

func TestParseAxArgsFlags(t *testing.T) {
	o, _, err := parseAxArgs([]string{"-noimport", "-raw", "-timeout", "30", "-xpo", "a.xpo", "-config", "c.axc",
		"-runner", "R", "-logdir", "L", "-ax32", "X.exe"})
	if err != nil {
		t.Fatal(err)
	}
	want := ax.Options{NoImport: true, Raw: true, Timeout: 30 * time.Second, Xpo: "a.xpo", Config: "c.axc",
		Runner: "R", LogDir: "L", Ax32: "X.exe"}
	if !reflect.DeepEqual(o, want) {
		t.Errorf("got %+v\nwant %+v", o, want)
	}
}

func TestParseAxArgsHelp(t *testing.T) {
	for _, args := range [][]string{{"-h"}, {"-help"}, {"proj", "-h"}, {"a", "b", "-h"}} {
		if _, help, err := parseAxArgs(args); !help || err != nil {
			t.Errorf("%q: help=%v err=%v, want help", args, help, err)
		}
	}
}

func TestParseAxArgsErrors(t *testing.T) {
	for _, args := range [][]string{
		{"a", "b"},
		{"-nosuchflag"},
		{"-timeout", "soon"},
		{"-timeout", "0"},
		{"-timeout", "-5"},
		{"-note"},
	} {
		if _, _, err := parseAxArgs(args); err == nil {
			t.Errorf("%q: expected an error", args)
		}
	}
}

// existingFile makes an empty file, to stand in for a config or Ax32.exe that must exist.
func existingFile(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// Usage and setup failures must exit with ExitSetup, never ExitErrors (compile errors),
// and must not start Ax32.
func TestRunAxSetupExitCode(t *testing.T) {
	cfg, ax32 := existingFile(t, "dev.axc"), existingFile(t, "Ax32.exe")
	missing := filepath.Join(t.TempDir(), "missing")
	tests := []struct {
		name, args, wantErr string
	}{
		{"two folders", "a b", "one project folder"},
		{"unknown flag", "-nosuchflag", "not defined"},
		{"bad timeout", "-timeout soon", "invalid value"},
		{"config not found", "-config " + missing + " -noimport -element X", "config not found"},
		{"ax32 not found", "-config " + cfg + " -ax32 " + missing + " -noimport -element X", "Ax32.exe not found"},
		{"xpo not found", "-config " + cfg + " -ax32 " + ax32 + " -xpo " + missing + ".xpo", "xpo not found"},
		{"nothing to compile", "-config " + cfg + " -ax32 " + ax32 + " -noimport", "nothing to compile"},
		{"project does not exist", "-config " + cfg + " -ax32 " + ax32 + " " + missing, "build failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			code := runAx(strings.Fields(tc.args), &out, &errb)
			if code != ax.ExitSetup {
				t.Errorf("exit code %d, want %d (ExitSetup)\n%s", code, ax.ExitSetup, errb.String())
			}
			if !strings.Contains(errb.String(), tc.wantErr) {
				t.Errorf("stderr does not mention %q:\n%s", tc.wantErr, errb.String())
			}
		})
	}
}

func TestRunAxHelp(t *testing.T) {
	var out, errb bytes.Buffer
	if code := runAx([]string{"-h"}, &out, &errb); code != ax.ExitOK {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(out.String(), "Exit code:") || errb.Len() != 0 {
		t.Errorf("help should go to stdout only\nstdout: %s\nstderr: %s", out.String(), errb.String())
	}
}

func TestExitCodesDistinct(t *testing.T) {
	codes := map[int]bool{}
	for _, c := range []int{ax.ExitOK, ax.ExitErrors, ax.ExitNoHelper, ax.ExitSetup} {
		if codes[c] {
			t.Fatalf("exit code %d used twice", c)
		}
		codes[c] = true
	}
}

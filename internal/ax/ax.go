// Package ax imports an xppc project into an AX 2012 AOS and compiles it headlessly, by running
// Ax32.exe with an autorun script (XpoImport, then a helper class that compiles each element and
// writes the compiler output to a file). Every run is logged with the exact .xpo imported.
package ax

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/MihkelHunter/GOCompileXpp/internal/xppc"
)

// Exit codes.
const (
	ExitOK        = 0
	ExitErrors    = 1 // compile errors
	ExitNoHelper  = 2 // the helper class did not run
	ExitSetup     = 3 // bad arguments or setup: the run did not start
	DefaultRunner = "XppcCompileRunner"
	DefaultAx32   = `C:\Program Files (x86)\Microsoft Dynamics AX\60\Client\Bin\Ax32.exe`
)

// Options for one run. Empty Config, Runner, LogDir and Ax32 come from the XPPC_AX_* settings.
type Options struct {
	ProjectDir string   // xppc project: built, imported and its elements compiled
	Xpo        string   // .xpo to import (default: the project's build output)
	Elements   []string // AOT paths to compile (default: the project's elements)
	NoImport   bool     // compile only
	Note       string   // why: written to the import log
	Config     string   // .axc client config
	Runner     string   // helper class name in the AOT
	LogDir     string
	Ax32       string
	Timeout    time.Duration
	Raw        bool // print the full AX logs
	Out, Err   io.Writer
}

// AOT root of each xppc type folder.
var aotRoots = map[string]string{
	"Classes": `\Classes`, "Jobs": `\Jobs`, "Forms": `\Forms`, "Queries": `\Queries`, "Macros": `\Macros`,
	"Tables": `\Data Dictionary\Tables`, "Maps": `\Data Dictionary\Maps`, "Views": `\Data Dictionary\Views`,
	"ExtendedDataTypes": `\Data Dictionary\Extended Data Types`, "BaseEnums": `\Data Dictionary\Base Enums`,
	"SSRSReports": `\SSRS Reports\Reports`,
}

// Run does one import+compile (or compile-only) run and returns the exit code.
// An error means the run could not start; the code is then ExitSetup.
func Run(o Options) (int, error) {
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.Err == nil {
		o.Err = os.Stderr
	}
	if o.Timeout <= 0 {
		o.Timeout = 900 * time.Second
	}
	o.Config = setting(o.Config, EnvConfig, "")
	o.Runner = setting(o.Runner, EnvRunner, DefaultRunner)
	o.LogDir = setting(o.LogDir, EnvLogDir, filepath.Join(os.Getenv("USERPROFILE"), ".xppc", "ax-import-log"))
	o.Ax32 = setting(o.Ax32, EnvAx32, DefaultAx32)

	if o.Config == "" {
		return ExitSetup, errors.New("no AX client config: pass -config <file.axc> or set " + EnvConfig + " (use a DEV environment)")
	}
	if !exists(o.Config) {
		return ExitSetup, fmt.Errorf("AX client config not found: %s", o.Config)
	}
	if !exists(o.Ax32) {
		return ExitSetup, fmt.Errorf("Ax32.exe not found: %s (set %s)", o.Ax32, EnvAx32)
	}
	if o.ProjectDir == "" && o.Xpo == "" && len(o.Elements) == 0 && exists("xppproj.json") {
		o.ProjectDir = "."
	}

	runName := ""
	if o.ProjectDir != "" {
		dir, err := filepath.Abs(o.ProjectDir)
		if err != nil {
			return ExitSetup, err
		}
		if err := (&xppc.Tool{Out: o.Out, Err: o.Err}).Build(dir, ""); err != nil {
			return ExitSetup, fmt.Errorf("xppc build failed: %w", err)
		}
		info, err := xppc.LoadProjectInfo(dir)
		if err != nil {
			return ExitSetup, err
		}
		runName = info.Name
		if o.Xpo == "" {
			o.Xpo = info.Output
		}
		if len(o.Elements) == 0 {
			o.Elements = aotPaths(info.Elements, func(typeDir string) {
				fmt.Fprintf(o.Err, "warning: not compiling %s elements (no AOT path mapping)\n", typeDir)
			})
		}
	}
	if !o.NoImport && o.Xpo == "" {
		return ExitSetup, errors.New("give a project folder or -xpo (or run in an xppc project folder), or use -noimport -element")
	}
	if o.NoImport && len(o.Elements) == 0 {
		return ExitSetup, errors.New("nothing to compile: give -element, or a project folder")
	}
	if o.Xpo != "" {
		abs, err := filepath.Abs(o.Xpo)
		if err != nil || !exists(abs) {
			return ExitSetup, fmt.Errorf("xpo not found: %s", o.Xpo)
		}
		o.Xpo = abs
	}
	if runName == "" {
		if o.Xpo != "" {
			runName = strings.TrimSuffix(filepath.Base(o.Xpo), filepath.Ext(o.Xpo))
		} else {
			runName = "compile-only"
		}
	}

	r := &run{o: o, start: time.Now(), runName: runName}
	return r.execute()
}

// aotPaths maps element folders ("Classes/Foo") to AOT paths, reporting unmapped type folders once.
func aotPaths(elements []string, unmapped func(string)) []string {
	var paths []string
	seen := map[string]bool{}
	for _, rel := range elements {
		typeDir, name, ok := strings.Cut(rel, "/")
		root := aotRoots[typeDir]
		if !ok || root == "" {
			if !seen[typeDir] {
				seen[typeDir] = true
				unmapped(typeDir)
			}
			continue
		}
		paths = append(paths, root+`\`+name)
	}
	return paths
}

type run struct {
	o         Options
	start     time.Time
	runName   string
	jobDir    string
	sourceXpo string
	xpoHash   string
}

func (r *run) execute() (int, error) {
	o := r.o
	r.jobDir = filepath.Join(o.LogDir, "runs", r.start.Format("20060102-150405")+"_"+r.runName)
	if err := os.MkdirAll(r.jobDir, 0o755); err != nil {
		return ExitSetup, err
	}
	if !o.NoImport {
		// Import the archived copy, so the log holds exactly what went into AX.
		data, err := os.ReadFile(o.Xpo)
		if err != nil {
			return ExitSetup, err
		}
		archived := filepath.Join(r.jobDir, filepath.Base(o.Xpo))
		if err := os.WriteFile(archived, data, 0o644); err != nil {
			return ExitSetup, err
		}
		sum := sha256.Sum256(data)
		r.xpoHash = strings.ToUpper(hex.EncodeToString(sum[:]))[:16]
		r.sourceXpo = o.Xpo
		o.Xpo = archived
	}

	var elems strings.Builder
	for _, e := range o.Elements {
		elems.WriteString(e + "\r\n")
	}
	if err := os.WriteFile(filepath.Join(r.jobDir, "elements.txt"), []byte(elems.String()), 0o644); err != nil {
		return ExitSetup, err
	}
	autorunXML := filepath.Join(r.jobDir, "autorun.xml")
	if err := os.WriteFile(autorunXML, []byte(autorunScript(o.Xpo, o.NoImport, o.Runner, filepath.Join(r.jobDir, "autorun.log"))), 0o644); err != nil {
		return ExitSetup, err
	}

	fmt.Fprintf(o.Out, "Run folder: %s\n", r.jobDir)
	fmt.Fprintf(o.Out, "Starting Ax32 (%d elements, timeout %ds)...\n", len(o.Elements), int(o.Timeout.Seconds()))
	elapsed, err := r.runAx32(autorunXML)
	if err != nil {
		return ExitSetup, err
	}
	fmt.Fprintf(o.Out, "Ax32 finished in %.0fs\n", elapsed.Seconds())

	axLog := r.readLog("autorun.log")
	if o.Raw && len(axLog) > 0 {
		fmt.Fprintln(o.Out, "--- autorun.log")
	}
	for _, l := range axLog {
		if o.Raw {
			fmt.Fprintln(o.Out, l)
		} else if reLogInteresting.MatchString(l) {
			fmt.Fprintln(o.Out, reLogTags.ReplaceAllString(l, ""))
		}
	}

	if !exists(filepath.Join(r.jobDir, "result.txt")) {
		r.logEntry(axLog, "helper did not run", 0, 0)
		fmt.Fprintf(o.Err, "error: no result.txt: %s did not run (not in the AOT, does not compile, or the import blocked). See %s\n", o.Runner, r.jobDir)
		return ExitNoHelper, nil
	}
	lines := r.readLog("result.txt")
	if o.Raw {
		fmt.Fprintln(o.Out, "--- result.txt")
		for _, l := range lines {
			fmt.Fprintln(o.Out, l)
		}
	}
	res := parseResult(lines)
	fmt.Fprintln(o.Out, "--- compiler output")
	for _, l := range res.output {
		fmt.Fprintln(o.Out, l)
	}
	if !res.finished {
		fmt.Fprintln(o.Err, "warning: result.txt has no END line; the run did not complete")
	}
	status := "ok"
	switch {
	case !res.finished:
		status = "incomplete"
	case res.errors > 0:
		status = "compile errors"
	}
	r.logEntry(axLog, status, res.errors, res.warnings)
	fmt.Fprintf(o.Out, "%d elements, %d errors, %d warnings  (log: %s)\n", len(o.Elements), res.errors, res.warnings, r.jobDir)
	if res.errors > 0 {
		return ExitErrors, nil
	}
	return ExitOK, nil
}

var (
	reLogInteresting = regexp.MustCompile(`<Error>|Imported AOT element|\d+ (errors|warnings)`)
	reLogTags        = regexp.MustCompile(`</?(Info|Error)>`)
	reImported       = regexp.MustCompile(`Imported AOT element: (.+?)</Info>`)
	reAos            = regexp.MustCompile(`^\s*aos2,Text,(.*)$`)
	reSeverity       = regexp.MustCompile(`\((\d+)\)$`)
)

func autorunScript(xpo string, noImport bool, runner, logFile string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\r\n")
	b.WriteString(`<AxaptaAutoRun exitWhenDone="true" logFile="` + xmlEscape(logFile) + `">` + "\r\n")
	if !noImport {
		b.WriteString(`  <XpoImport file="` + xmlEscape(xpo) + `" />` + "\r\n")
	}
	b.WriteString(`  <Run type="class" name="` + xmlEscape(runner) + `" method="main" />` + "\r\n")
	b.WriteString(`</AxaptaAutoRun>` + "\r\n")
	return b.String()
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
}

// runAx32 starts the client with the autorun script and waits for the helper's done.txt,
// the client exiting, or the timeout.
func (r *run) runAx32(autorunXML string) (time.Duration, error) {
	o := r.o
	cmd := exec.Command(o.Ax32, o.Config, "-development", "-internal=noModalBoxes", "-lazyclassloading",
		"-lazytableloading", "-StartupCmd=autorun_"+autorunXML)
	jobDirEnv := r.jobDir + `\`
	// CLAUDE_AX_JOBDIR is read by helper versions installed before the rename.
	cmd.Env = append(os.Environ(), "XPPC_AX_JOBDIR="+jobDirEnv, "CLAUDE_AX_JOBDIR="+jobDirEnv)
	begin := time.Now()
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("starting Ax32: %w", err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()

	done := filepath.Join(r.jobDir, "done.txt")
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-exited:
			return time.Since(begin), nil
		case <-tick.C:
		}
		if exists(done) {
			select {
			case <-exited:
			case <-time.After(60 * time.Second):
				cmd.Process.Kill()
				<-exited
			}
			return time.Since(begin), nil
		}
		if time.Since(begin) > o.Timeout {
			fmt.Fprintf(o.Err, "warning: timed out after %ds; killing Ax32 (a dialog probably blocked it)\n", int(o.Timeout.Seconds()))
			cmd.Process.Kill()
			<-exited
			return time.Since(begin), nil
		}
	}
}

// readLog reads a text file from the run folder as lines (UTF-8 or UTF-16, BOM removed).
func (r *run) readLog(name string) []string {
	b, err := os.ReadFile(filepath.Join(r.jobDir, name))
	if err != nil {
		return nil
	}
	s := strings.ReplaceAll(decodeText(b), "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// decodeText decodes UTF-16 (with BOM) or UTF-8 bytes and drops the BOM.
func decodeText(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}), bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		le := b[0] == 0xFF
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			if le {
				u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
			} else {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			}
		}
		return string(utf16.Decode(u))
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		return string(b[3:])
	}
	return string(b)
}

type result struct {
	output           []string
	errors, warnings int
	finished         bool
}

var severityNames = map[string]string{"0": "error", "1": "warning"}

// parseResult turns the helper's result.txt lines into readable compiler output.
func parseResult(lines []string) result {
	var res result
	for _, line := range lines {
		f := strings.Split(line, "\t")
		field := func(i int) string {
			if i < len(f) {
				return f[i]
			}
			return ""
		}
		switch f[0] {
		case "MSG":
			sev := "?"
			if m := reSeverity.FindStringSubmatch(field(1)); m != nil {
				sev = m[1]
			}
			name := severityNames[sev]
			if name == "" {
				name = "severity " + sev
			}
			switch sev {
			case "0":
				res.errors++
			case "1":
				res.warnings++
			}
			res.output = append(res.output, fmt.Sprintf("%s(%s,%s): %s: %s [code %s]", field(2), field(3), field(4), name, field(5), field(6)))
		case "ELEMENT":
			if field(2) == "NOTFOUND" {
				res.output = append(res.output, field(1)+": NOT FOUND in AOT")
				res.errors++
			}
		case "INFOLOG":
			res.output = append(res.output, "infolog: "+field(1))
		case "FATAL":
			res.output = append(res.output, "FATAL: "+field(1))
			res.errors++
		case "END":
			res.finished = true
		}
	}
	if !res.finished {
		res.errors++
	}
	return res
}

var logColumns = []string{"Time", "By", "Machine", "Aos", "Action", "Project", "SourceXpo", "XpoSha256",
	"ImportedElements", "Compiled", "Status", "Errors", "Warnings", "Note", "RunFolder"}

// logEntry appends a row to <LogDir>\imports.csv (same format as PowerShell's Export-Csv).
func (r *run) logEntry(axLog []string, status string, errCount, warnCount int) {
	o := r.o
	var imported []string
	for _, l := range axLog {
		if m := reImported.FindStringSubmatch(l); m != nil {
			imported = append(imported, m[1])
		}
	}
	by := os.Getenv("USERNAME")
	if os.Getenv("CLAUDECODE") != "" {
		by = "Claude (" + by + ")"
	}
	action := "import+compile"
	if o.NoImport {
		action = "compile"
	}
	row := []string{r.start.Format("2006-01-02 15:04:05"), by, os.Getenv("COMPUTERNAME"), aosOf(o.Config), action,
		r.runName, r.sourceXpo, r.xpoHash, strings.Join(imported, "; "), strings.Join(o.Elements, "; "), status,
		fmt.Sprint(errCount), fmt.Sprint(warnCount), o.Note, r.jobDir}

	csvPath := filepath.Join(o.LogDir, "imports.csv")
	var b strings.Builder
	if !exists(csvPath) {
		b.WriteString(csvLine(logColumns))
	}
	b.WriteString(csvLine(row))
	f, err := os.OpenFile(csvPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintf(o.Err, "warning: could not write import log %s: %v\n", csvPath, err)
		return
	}
	defer f.Close()
	if _, err := f.WriteString(b.String()); err != nil {
		fmt.Fprintf(o.Err, "warning: could not write import log %s: %v\n", csvPath, err)
	}
}

func csvLine(fields []string) string {
	q := make([]string, len(fields))
	for i, f := range fields {
		q[i] = `"` + strings.ReplaceAll(f, `"`, `""`) + `"`
	}
	return strings.Join(q, ",") + "\r\n"
}

// aosOf reads the AOS (aos2 line) from an .axc client config.
func aosOf(config string) string {
	b, err := os.ReadFile(config)
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(strings.ReplaceAll(decodeText(b), "\r\n", "\n"), "\n") {
		if m := reAos.FindStringSubmatch(l); m != nil {
			return m[1]
		}
	}
	return ""
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

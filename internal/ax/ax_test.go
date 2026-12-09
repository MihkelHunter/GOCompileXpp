package ax

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// When run as a fake Ax32.exe (FAKE_AX32 set), the test binary plays the AX client plus the helper:
// it checks the autorun script and writes autorun.log, result.txt and done.txt into XPPC_AX_JOBDIR.
func TestMain(m *testing.M) {
	if mode := os.Getenv("FAKE_AX32"); mode != "" {
		os.Exit(fakeAx32(mode))
	}
	os.Exit(m.Run())
}

func fakeAx32(mode string) int {
	dir := os.Getenv("XPPC_AX_JOBDIR")
	if dir == "" || os.Getenv("CLAUDE_AX_JOBDIR") != dir {
		return 3
	}
	var script string
	for _, a := range os.Args[1:] {
		if strings.HasPrefix(a, "-StartupCmd=autorun_") {
			b, _ := os.ReadFile(strings.TrimPrefix(a, "-StartupCmd=autorun_"))
			script = string(b)
		}
	}
	log := "<AxaptaAutoRun>\r\n<Info>Launching command: Run</Info>\r\n"
	if strings.Contains(script, "<XpoImport") {
		log += "<XpoImport>\r\n<Info>Imported AOT element: \\Jobs\\TestJob</Info>\r\n<Error>1 errors</Error>\r\n</XpoImport>\r\n"
	}
	log += "</AxaptaAutoRun>\r\n"
	os.WriteFile(filepath.Join(dir, "autorun.log"), []byte(log), 0o644)
	switch mode {
	case "nohelper":
		return 0
	case "hang":
		time.Sleep(time.Minute)
		return 0
	}
	result := "\ufeffSTART\t" + dir + "\r\n" +
		"ELEMENT\t\\Jobs\\TestJob\tCOMPILE\r\n" +
		"MSG\t(1)\t\\Jobs\\TestJob\t8\t9\tAssignment or comparison loses precision.\t4\r\n" +
		"MSG\t(0)\t\\Jobs\\TestJob\t10\t5\tVariable x has not been declared.\t9\r\n" +
		"ROWS\t\\Jobs\\TestJob\t2\r\nEND\r\n"
	os.WriteFile(filepath.Join(dir, "result.txt"), []byte(result), 0o644)
	os.WriteFile(filepath.Join(dir, "done.txt"), []byte("done"), 0o644)
	return 0
}

func fakeSetup(t *testing.T, mode string) (Options, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	t.Setenv("FAKE_AX32", mode)
	lookupEnv = func(string) string { return "" }
	t.Cleanup(func() { lookupEnv = func(n string) string { return os.Getenv(n) } })
	tmp := t.TempDir()
	cfg := filepath.Join(tmp, "dev.axc")
	os.WriteFile(cfg, utf16File("Configuration export file\r\n    aos2,Text,AX_DEV@devhost:2712\r\n"), 0o644)
	xpo := filepath.Join(tmp, "Test.xpo")
	os.WriteFile(xpo, []byte("\ufeffExportfile\r\n"), 0o644)
	var out, errb bytes.Buffer
	return Options{Xpo: xpo, Elements: []string{`\Jobs\TestJob`}, Note: `why "quoted"`, Config: cfg,
		LogDir: filepath.Join(tmp, "log"), Ax32: os.Args[0], Timeout: 20 * time.Second, Out: &out, Err: &errb}, &out, &errb
}

func utf16File(s string) []byte {
	b := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

func TestRunEndToEnd(t *testing.T) {
	o, out, errb := fakeSetup(t, "ok")
	code, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	if code != ExitErrors {
		t.Errorf("exit code %d, want %d\n%s\n%s", code, ExitErrors, out, errb)
	}
	for _, want := range []string{
		`\Jobs\TestJob(8,9): warning: Assignment or comparison loses precision. [code 4]`,
		`\Jobs\TestJob(10,5): error: Variable x has not been declared. [code 9]`,
		`Imported AOT element: \Jobs\TestJob`,
		"1 elements, 1 errors, 1 warnings",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	csv, err := os.ReadFile(filepath.Join(o.LogDir, "imports.csv"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(csv), "\r\n"), "\r\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], `"Time","By","Machine","Aos"`) {
		t.Fatalf("unexpected csv:\n%s", csv)
	}
	for _, want := range []string{`"AX_DEV@devhost:2712"`, `"import+compile"`, `"Test"`, `"\Jobs\TestJob"`,
		`"compile errors","1","1","why ""quoted"""`} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("csv row lacks %s:\n%s", want, lines[1])
		}
	}
	runs, _ := filepath.Glob(filepath.Join(o.LogDir, "runs", "*_Test", "Test.xpo"))
	if len(runs) != 1 {
		t.Errorf("imported .xpo not archived in the run folder")
	}
	script, _ := filepath.Glob(filepath.Join(o.LogDir, "runs", "*_Test", "autorun.xml"))
	if b, _ := os.ReadFile(script[0]); !strings.Contains(string(b), `<Run type="class" name="XppcCompileRunner" method="main" />`) {
		t.Errorf("autorun.xml does not call the default runner:\n%s", b)
	}
}

func TestRunNoHelper(t *testing.T) {
	o, _, errb := fakeSetup(t, "nohelper")
	o.NoImport, o.Xpo = true, ""
	code, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	if code != ExitNoHelper || !strings.Contains(errb.String(), "did not run") {
		t.Errorf("code %d, stderr:\n%s", code, errb)
	}
	csv, _ := os.ReadFile(filepath.Join(o.LogDir, "imports.csv"))
	if !strings.Contains(string(csv), `"compile","compile-only"`) || !strings.Contains(string(csv), `"helper did not run"`) {
		t.Errorf("unexpected csv:\n%s", csv)
	}
}

func TestRunTimeout(t *testing.T) {
	o, _, errb := fakeSetup(t, "hang")
	o.Timeout = 2 * time.Second
	start := time.Now()
	code, _ := Run(o)
	if time.Since(start) > 15*time.Second {
		t.Error("timeout did not kill the client")
	}
	if code != ExitNoHelper || !strings.Contains(errb.String(), "timed out") {
		t.Errorf("code %d, stderr:\n%s", code, errb)
	}
}

func TestRunNeedsConfig(t *testing.T) {
	o, _, _ := fakeSetup(t, "ok")
	o.Config = ""
	code, err := Run(o)
	if err == nil || !strings.Contains(err.Error(), EnvConfig) {
		t.Errorf("expected a missing-config error, got %v", err)
	}
	if code != ExitSetup {
		t.Errorf("exit code %d, want %d (ExitSetup)", code, ExitSetup)
	}
}

func TestSettingOrder(t *testing.T) {
	lookupEnv = func(n string) string {
		if n == "SET" {
			return "from-env"
		}
		return ""
	}
	t.Cleanup(func() { lookupEnv = func(n string) string { return os.Getenv(n) } })
	if setting("flag", "SET", "def") != "flag" || setting("", "SET", "def") != "from-env" || setting("", "UNSET", "def") != "def" {
		t.Error("setting must prefer flag, then environment, then default")
	}
}

func TestAotPaths(t *testing.T) {
	var unmapped []string
	got := aotPaths([]string{"Classes/Foo", "Tables/Bar", "MenuItems/X", "MenuItems/Y", "ExtendedDataTypes/E"},
		func(s string) { unmapped = append(unmapped, s) })
	want := []string{`\Classes\Foo`, `\Data Dictionary\Tables\Bar`, `\Data Dictionary\Extended Data Types\E`}
	if strings.Join(got, "|") != strings.Join(want, "|") || strings.Join(unmapped, "|") != "MenuItems" {
		t.Errorf("got %v (unmapped %v)", got, unmapped)
	}
}

func TestAutorunScriptEscapes(t *testing.T) {
	s := autorunScript(`C:\a&b\x.xpo`, false, "R", `C:\log<1>\autorun.log`)
	for _, want := range []string{`file="C:\a&amp;b\x.xpo"`, `logFile="C:\log&lt;1&gt;\autorun.log"`, `name="R" method="main"`} {
		if !strings.Contains(s, want) {
			t.Errorf("script lacks %s:\n%s", want, s)
		}
	}
	if strings.Contains(autorunScript("x", true, "R", "l"), "XpoImport") {
		t.Error("compile-only script must not import")
	}
}

func TestParseResultIncomplete(t *testing.T) {
	res := parseResult([]string{"START\tx", "ELEMENT\t\\Classes\\Gone\tNOTFOUND", "MSG\t(3)\t\\Classes\\A\t1\t2\tsomething\t7"})
	if res.finished || res.errors != 2 || res.warnings != 0 {
		t.Errorf("unexpected %+v", res)
	}
	if !strings.Contains(strings.Join(res.output, "\n"), `\Classes\A(1,2): severity 3: something [code 7]`) {
		t.Errorf("unexpected output %v", res.output)
	}
}

package xppc

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixture = "testdata/XppcCompileRunner.xpo"

func quiet() (*Tool, *bytes.Buffer) {
	var errb bytes.Buffer
	return &Tool{Out: &bytes.Buffer{}, Err: &errb}, &errb
}

func TestRoundtripFixture(t *testing.T) {
	x, _ := quiet()
	if err := x.Roundtrip(fixture); err != nil {
		t.Fatal(err)
	}
}

func TestUnpackLayout(t *testing.T) {
	x, _ := quiet()
	dir := t.TempDir()
	if err := x.Unpack(fixture, dir); err != nil {
		t.Fatal(err)
	}
	el := filepath.Join(dir, "src", "Classes", "XppcCompileRunner")
	for _, f := range []string{metaFile, "classDeclaration.xpp", "run.xpp", "runFromEnv.xpp"} {
		if !exists(filepath.Join(el, f)) {
			t.Errorf("missing %s", f)
		}
	}
	proj, err := loadProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if proj.name != "XppcCompileRunner" || proj.output != "build/XppcCompileRunner.xpo" ||
		len(proj.elements) != 1 || proj.elements[0] != "Classes/XppcCompileRunner" {
		t.Errorf("unexpected project: %+v", proj)
	}
}

func TestBuildPicksUpNewAndDeletedMethods(t *testing.T) {
	x, warns := quiet()
	dir := t.TempDir()
	if err := x.Unpack(fixture, dir); err != nil {
		t.Fatal(err)
	}
	el := filepath.Join(dir, "src", "Classes", "XppcCompileRunner")
	os.WriteFile(filepath.Join(el, "zzNew.xpp"), []byte("void zzNew()\n{\n}\n"), 0o644)
	os.WriteFile(filepath.Join(el, "aaNew.xpp"), []byte("void aaNew()\n{\n}\n"), 0o644)
	os.Remove(filepath.Join(el, "clean.xpp"))
	out := filepath.Join(dir, "out.xpo")
	if err := x.Build(dir, out); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	s := string(b)
	if strings.Contains(s, "SOURCE #clean") {
		t.Error("deleted method still built")
	}
	ia, iz := strings.Index(s, "SOURCE #aaNew"), strings.Index(s, "SOURCE #zzNew")
	if ia < 0 || iz < 0 || ia > iz {
		t.Errorf("new methods missing or out of order (aaNew at %d, zzNew at %d)", ia, iz)
	}
	if !strings.Contains(s, "      #void aaNew()\r\n") {
		t.Error("method code not prefixed/indented as expected")
	}
	if !strings.Contains(warns.String(), "warning: Classes/XppcCompileRunner: method clean.xpp deleted") {
		t.Errorf("missing deletion warning, got:\n%s", warns)
	}
}

func TestNewAndInit(t *testing.T) {
	x, _ := quiet()
	dir := filepath.Join(t.TempDir(), "P")
	if err := x.Init("P", dir); err != nil {
		t.Fatal(err)
	}
	if err := x.New("class", "MyClass", dir); err != nil {
		t.Fatal(err)
	}
	if err := x.New("job", "MyJob", dir); err != nil {
		t.Fatal(err)
	}
	if err := x.New("class", "MyClass", dir); err == nil {
		t.Error("expected error for existing element")
	}
	if err := x.Build(dir, ""); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "build", "P.xpo"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	// classes before jobs, and both get project nodes
	if ic, ij := strings.Index(s, "***Element: CLS"), strings.Index(s, "***Element: JOB"); ic < 0 || ij < ic {
		t.Error("expected the class before the job")
	}
	for _, want := range []string{"NAME #MyClass", "NAME #MyJob", "UTILTYPE 45", "UTILTYPE 5", "***Element: END"} {
		if !strings.Contains(s, want) {
			t.Errorf("built file lacks %q", want)
		}
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"Foo": "Foo", "a/b": "a_b", `a:b*c?`: "a_b_c_", "name. ": "name_", "": "_", "...": "_", "x\x01y": "x_y",
	} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJSToNumber(t *testing.T) {
	for in, want := range map[string]float64{"45": 45, " 12 ": 12, "": 0, "0x1F": 31, "1e3": 1000, "-3.5": -3.5, ".5": 0.5} {
		if got := jsToNumber(in); !got.defined || got.v != want {
			t.Errorf("jsToNumber(%q) = %v, want %v", in, got, want)
		}
	}
	for _, in := range []string{"abc", "12abc", "inf", "NaN", "0x", "1_000"} {
		if got := jsToNumber(in); !math.IsNaN(got.v) {
			t.Errorf("jsToNumber(%q) = %v, want NaN", in, got.v)
		}
	}
	if (jsNum{}).eq(num(math.NaN())) || num(math.NaN()).eq(num(math.NaN())) || !(jsNum{}).eq(jsNum{}) {
		t.Error("jsNum equality does not follow ===")
	}
}

func TestJSWhitespace(t *testing.T) {
	if jsTrim("\u00a0 x \ufeff") != "x" {
		t.Error("jsTrim should strip NBSP and BOM like JS trim()")
	}
	if !jsRe(`^\s*x$`).MatchString("\u3000x") {
		t.Error(`jsRe \s should match U+3000 like JS`)
	}
}

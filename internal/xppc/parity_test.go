package xppc

// Parity tests against the original Node implementation (xppc.js).
//
//   XPPC_JS=C:\path\to\xppc.js  XPPC_PARITY_CORPUS=C:\path\to\xpo-exports  go test ./internal/xppc -run Parity -v
//
// Every .xpo under the corpus folder is unpacked and built by both implementations, unchanged and
// after a set of edits; folders, built files and warnings must be identical. The corpus is not part
// of this repository (AX exports are company code).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func parityEnv(t *testing.T) (js string, corpus string) {
	js, corpus = os.Getenv("XPPC_JS"), os.Getenv("XPPC_PARITY_CORPUS")
	if js == "" || corpus == "" {
		t.Skip("set XPPC_JS and XPPC_PARITY_CORPUS to run parity tests")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	return js, corpus
}

func runJS(t *testing.T, js string, args ...string) (string, string) {
	t.Helper()
	cmd := exec.Command("node", append([]string{js}, args...)...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("node xppc %v: %v\n%s", args, err, errb.String())
	}
	return out.String(), errb.String()
}

func runGo(t *testing.T, f func(*Tool) error) string {
	t.Helper()
	var errb bytes.Buffer
	if err := f(&Tool{Out: &bytes.Buffer{}, Err: &errb}); err != nil {
		t.Fatalf("go xppc: %v", err)
	}
	return errb.String()
}

func corpusFiles(t *testing.T, corpus string) []string {
	var files []string
	filepath.WalkDir(corpus, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "build" || d.Name() == "src" || d.Name() == "runs" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".xpo") && !strings.EqualFold(d.Name(), prnFile) {
			files = append(files, p)
		}
		return nil
	})
	if len(files) == 0 {
		t.Fatalf("no .xpo files under %s", corpus)
	}
	return files
}

// readTree returns relative path -> content for every file under dir.
func readTree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	m := map[string][]byte{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		b, _ := os.ReadFile(p)
		m[filepath.ToSlash(rel)] = b
		return nil
	})
	return m
}

func compareTrees(t *testing.T, label, a, b string) {
	t.Helper()
	ta, tb := readTree(t, a), readTree(t, b)
	var keys []string
	for k := range ta {
		keys = append(keys, k)
	}
	for k := range tb {
		if _, ok := ta[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	bad := 0
	for _, k := range keys {
		x, okx := ta[k]
		y, oky := tb[k]
		switch {
		case !okx:
			t.Errorf("%s: only in Go: %s", label, k)
		case !oky:
			t.Errorf("%s: only in JS: %s", label, k)
		case !bytes.Equal(x, y):
			t.Errorf("%s: %s differs\n%s", label, k, firstDiff(x, y))
		default:
			continue
		}
		if bad++; bad > 10 {
			t.Fatalf("%s: too many differences", label)
		}
	}
}

func firstDiff(a, b []byte) string {
	la, lb := splitLines(string(a)), splitLines(string(b))
	for i := 0; i < max(len(la), len(lb)); i++ {
		var x, y string
		if i < len(la) {
			x = la[i]
		}
		if i < len(lb) {
			y = lb[i]
		}
		if i >= len(la) || i >= len(lb) || x != y {
			return fmt.Sprintf("  line %d\n  JS: %q\n  Go: %q", i+1, x, y)
		}
	}
	return "  (line endings or BOM)"
}

func copyDir(t *testing.T, from, to string) {
	t.Helper()
	for rel, b := range readTree(t, from) {
		p := filepath.Join(to, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParityCorpus(t *testing.T) {
	js, corpus := parityEnv(t)
	for _, xpo := range corpusFiles(t, corpus) {
		xpo := xpo
		t.Run(filepath.Base(xpo), func(t *testing.T) {
			tmp := t.TempDir()
			dJS, dGo := filepath.Join(tmp, "js"), filepath.Join(tmp, "go")

			// unpack
			runJS(t, js, "unpack", xpo, dJS)
			runGo(t, func(x *Tool) error { return x.Unpack(xpo, dGo) })
			compareTrees(t, "unpack", dJS, dGo)

			// build (from the JS-unpacked folder, so only the build is compared)
			oJS, oGo := filepath.Join(tmp, "js.xpo"), filepath.Join(tmp, "go.xpo")
			_, wJS := runJS(t, js, "build", dJS, "-o", oJS)
			wGo := runGo(t, func(x *Tool) error { return x.Build(dJS, oGo) })
			compareFiles(t, "build", oJS, oGo)
			if wJS != wGo {
				t.Errorf("build warnings differ\nJS:\n%s\nGo:\n%s", wJS, wGo)
			}
			orig, _ := os.ReadFile(xpo)
			built, _ := os.ReadFile(oGo)
			if !bytes.Equal(orig, built) {
				t.Logf("note: rebuilt file is not byte-identical to the export (same in JS and Go)")
			}

			// edits: same changes in two copies, scaffolded by each implementation, then built by each
			eJS, eGo := filepath.Join(tmp, "ejs"), filepath.Join(tmp, "ego")
			copyDir(t, dJS, eJS)
			copyDir(t, dJS, eGo)
			for _, d := range []string{eJS, eGo} {
				editProject(t, d)
			}
			runJS(t, js, "new", "class", "ZzParityClass", eJS)
			runJS(t, js, "new", "job", "AaParityJob", eJS)
			runGo(t, func(x *Tool) error { return x.New("class", "ZzParityClass", eGo) })
			runGo(t, func(x *Tool) error { return x.New("job", "AaParityJob", eGo) })
			compareTrees(t, "edited folders", eJS, eGo)

			oJS, oGo = filepath.Join(tmp, "ejs.xpo"), filepath.Join(tmp, "ego.xpo")
			_, wJS = runJS(t, js, "build", eJS, "-o", oJS)
			wGo = runGo(t, func(x *Tool) error { return x.Build(eJS, oGo) })
			compareFiles(t, "edited build", oJS, oGo)
			if wJS != wGo {
				t.Errorf("edited build warnings differ\nJS:\n%s\nGo:\n%s", wJS, wGo)
			}
		})
	}
}

func compareFiles(t *testing.T, label, a, b string) {
	t.Helper()
	x, err := os.ReadFile(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := os.ReadFile(b)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(x, y) {
		t.Errorf("%s: output differs (JS %d bytes, Go %d bytes)\n%s", label, len(x), len(y), firstDiff(x, y))
	}
}

// editProject makes the same deterministic edits in a project folder: in the first element with a
// METHODS marker it adds methods that test sort order, deletes a listed method, drops a stray .xpp
// where no marker covers it, and deletes the last element folder.
func editProject(t *testing.T, dir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, projectFile))
	if err != nil {
		t.Fatal(err)
	}
	var proj struct{ Elements []string }
	json.Unmarshal(bytes.TrimPrefix(data, []byte(bom)), &proj)
	src := filepath.Join(dir, "src")
	done := false
	for _, rel := range proj.Elements {
		el := filepath.Join(src, filepath.FromSlash(rel))
		meta, err := os.ReadFile(filepath.Join(el, metaFile))
		if err != nil {
			continue
		}
		for _, line := range splitLines(string(meta)) {
			tr := jsTrim(line)
			if !strings.HasPrefix(tr, markMethods) {
				continue
			}
			m := reMarkerBody.FindStringSubmatch(tr[len(markMethods):])
			listed := jsSplitWS(m[2])
			folder := filepath.Join(el, filepath.FromSlash(m[1]))
			for _, n := range []string{"zz_parity", "Aa_parity", "_parity", "Ä_parity", "parity2", "parity10"} {
				os.WriteFile(filepath.Join(folder, n+".xpp"), []byte("void "+n+"()\r\n{\r\n}\r\n"), 0o644)
			}
			if len(listed) > 1 {
				os.Remove(filepath.Join(folder, listed[len(listed)-1]+".xpp"))
			}
			os.MkdirAll(filepath.Join(el, "NoMarkerHere"), 0o755)
			os.WriteFile(filepath.Join(el, "NoMarkerHere", "stray.xpp"), []byte("x\r\n"), 0o644)
			done = true
			break
		}
		if done {
			break
		}
	}
	if len(proj.Elements) > 1 {
		os.RemoveAll(filepath.Join(src, filepath.FromSlash(proj.Elements[len(proj.Elements)-1])))
	}
}

// TestParityLocaleCompare checks the collation used for ordering new methods matches Node.
func TestParityLocaleCompare(t *testing.T) {
	parityEnv(t)
	words := []string{"zz", "Aa", "_x", "x_", "ä", "a", "B", "b10", "b2", "~x", "-x", "x-y", "xy", "x y", "Ünd", "und", "1a", "a1", "ÄÖ", "ao", "é", "e", "f"}
	args := append([]string{"-e", `const w=process.argv.slice(1);console.log(JSON.stringify(w.sort((a,b)=>a.toLowerCase().localeCompare(b.toLowerCase()))))`}, words...)
	out, err := exec.Command("node", args...).Output()
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatal(err)
	}
	got := append([]string(nil), words...)
	sort.SliceStable(got, func(i, j int) bool { return localeCompare(lower(got[i]), lower(got[j])) < 0 })
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("order differs\nNode: %v\nGo:   %v", want, got)
	}
}

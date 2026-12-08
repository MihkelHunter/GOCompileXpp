package xppc

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Tool runs xppc commands, printing progress to Out and warnings to Err.
type Tool struct {
	Out io.Writer
	Err io.Writer
}

func (t *Tool) printf(format string, a ...any) { fmt.Fprintf(t.Out, format+"\n", a...) }
func (t *Tool) warn(format string, a ...any)   { fmt.Fprintf(t.Err, "warning: "+format+"\n", a...) }

// ---------------------------------------------------------------- unpack

// Unpack splits an exported .xpo into a project folder. outDir defaults to the file name.
func (t *Tool) Unpack(xpoFile, outDir string) error {
	if xpoFile == "" {
		return fmt.Errorf("usage: xppc unpack <file.xpo> [outDir]")
	}
	text, err := readText(xpoFile)
	if err != nil {
		return err
	}
	elements := splitElements(text)
	if len(elements) == 0 {
		return fmt.Errorf("%s: no ***Element sections found", xpoFile)
	}
	if outDir == "" {
		base := filepath.Base(xpoFile)
		outDir = strings.TrimSuffix(base, filepath.Ext(base))
	}
	srcDir := filepath.Join(outDir, "src")
	if es, err := os.ReadDir(srcDir); err == nil && len(es) > 0 {
		return fmt.Errorf("%s is not empty; unpack into a new folder", srcDir)
	}

	proj := &project{nodeTypes: newNodeTypes()}
	byName := map[string][]string{}
	var prn *element

	for _, el := range elements {
		if el.code == "END" {
			continue
		}
		if el.code == "PRN" {
			prn = el
			continue
		}
		name := elementName(el.lines)
		if name == "" {
			return fmt.Errorf("could not find element name in ***Element: %s", el.code)
		}
		rel := typeFolder(el.code) + "/" + safeName(name)
		meta, files, err := unpackElement(el, rel)
		if err != nil {
			return err
		}
		if err := writeText(filepath.Join(srcDir, rel, metaFile), strings.Join(meta, crlf)); err != nil {
			return err
		}
		for _, f := range files {
			if err := writeMethodFile(filepath.Join(srcDir, rel, f.rel), f.code); err != nil {
				return err
			}
		}
		proj.elements = append(proj.elements, rel)
		byName[lower(name)] = append(byName[lower(name)], nodeKey(el.code, el.lines))
		t.printf("  %s  (%d methods)", rel, len(files))
	}

	if prn != nil {
		for _, l := range prn.lines {
			if m := jsRe(`^\s*PROJECT #(.+?)\s*$`).FindStringSubmatch(l); m != nil {
				proj.name = m[1]
				break
			}
		}
		if err := writeText(filepath.Join(outDir, prnFile), strings.Join(prn.lines, crlf)); err != nil {
			return err
		}
		// Learn node types the defaults don't cover. Names can repeat across types (a role and a
		// privilege both called X), so only learn when exactly one unknown type has that name.
		for _, n := range parseNodes(prn.lines) {
			if !n.utilType.defined || keyForNode(n, nil) != "" {
				continue
			}
			var unknown []string
			for _, k := range byName[lower(n.name)] {
				_, isDefault := defaultNodeTypes.get(k)
				_, isLearned := proj.nodeTypes.get(k)
				if !isDefault && !isLearned {
					unknown = append(unknown, k)
				}
			}
			if len(unknown) == 1 {
				proj.nodeTypes.set(unknown[0], nodeType{n.utilType, n.nodeType})
			}
		}
	}
	if proj.name == "" {
		proj.name = filepath.Base(outDir)
	}
	proj.output = "build/" + proj.name + ".xpo"
	if err := writeText(filepath.Join(outDir, projectFile), proj.marshal()); err != nil {
		return err
	}
	t.printf("unpacked %d elements into %s", len(proj.elements), outDir)
	return nil
}

// ---------------------------------------------------------------- build

// discoverElements finds every element folder (one holding _meta.xpo) under src.
func discoverElements(srcDir string) ([]string, error) {
	var found []string
	var walk func(d string) error
	walk = func(d string) error {
		es, err := readDir(d)
		if err != nil {
			return err
		}
		for _, e := range es {
			p := filepath.Join(d, e.Name())
			if !e.IsDir() {
				continue
			}
			if exists(filepath.Join(p, metaFile)) {
				rel, _ := filepath.Rel(srcDir, p)
				found = append(found, filepath.ToSlash(rel))
			} else if err := walk(p); err != nil {
				return err
			}
		}
		return nil
	}
	if exists(srcDir) {
		if err := walk(srcDir); err != nil {
			return nil, err
		}
	}
	return found, nil
}

func absLower(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		a = p
	}
	return lower(a)
}

var reMarkerBody = jsRe(`^\s*(.*?)\s*\|\s*(.*)$`)

func (t *Tool) buildElement(elDir, rel string) ([]string, error) {
	text, err := readText(filepath.Join(elDir, metaFile))
	if err != nil {
		return nil, err
	}
	var out []string
	used := map[string]bool{}
	srcBlock := func(ind int, name string, code []string) {
		out = append(out, spaces(ind)+"SOURCE #"+name)
		for _, c := range code {
			out = append(out, spaces(ind+2)+"#"+c)
		}
		out = append(out, spaces(ind)+"ENDSOURCE")
	}
	for _, line := range splitLines(text) {
		tr := jsTrim(line)
		switch {
		case strings.HasPrefix(tr, markMethods):
			m := reMarkerBody.FindStringSubmatch(tr[len(markMethods):])
			if m == nil {
				return nil, fmt.Errorf("%s: bad marker: %s", rel, tr)
			}
			folder := m[1]
			listed := jsSplitWS(m[2])
			dir := filepath.Join(elDir, folder)
			var onDisk []string
			if exists(dir) {
				es, err := readDir(dir)
				if err != nil {
					return nil, err
				}
				for _, e := range es {
					if fi, err := os.Stat(filepath.Join(dir, e.Name())); err == nil && fi.Mode().IsRegular() &&
						strings.HasSuffix(lower(e.Name()), ".xpp") {
						onDisk = append(onDisk, e.Name()[:len(e.Name())-4])
					}
				}
			}
			byLower := map[string]string{}
			for _, n := range onDisk {
				byLower[lower(n)] = n
			}
			var names []string
			listedSet := map[string]bool{}
			for _, n := range listed {
				listedSet[lower(n)] = true
				if real, ok := byLower[lower(n)]; ok {
					names = append(names, real)
				}
			}
			for _, n := range listed {
				if _, ok := byLower[lower(n)]; !ok {
					prefix := ""
					if folder != "" {
						prefix = folder + "/"
					}
					t.warn("%s: method %s%s.xpp deleted (import does not delete it from the AOT)", rel, prefix, n)
				}
			}
			var added []string
			for _, n := range onDisk {
				if !listedSet[lower(n)] {
					added = append(added, n)
				}
			}
			sort.SliceStable(added, func(i, j int) bool { return localeCompare(lower(added[i]), lower(added[j])) < 0 })
			ind := strings.Index(line, "%")
			for _, n := range append(names, added...) {
				f := filepath.Join(dir, n+".xpp")
				used[absLower(f)] = true
				code, err := readMethodFile(f)
				if err != nil {
					return nil, err
				}
				srcBlock(ind, n, code)
			}
		case strings.HasPrefix(tr, markSource):
			relFile := jsTrim(tr[len(markSource):])
			f := filepath.Join(elDir, relFile)
			if !exists(f) {
				return nil, fmt.Errorf("%s: missing %s", rel, relFile)
			}
			used[absLower(f)] = true
			ind := strings.Index(line, "%")
			code, err := readMethodFile(f)
			if err != nil {
				return nil, err
			}
			// The SOURCE line itself is kept in meta; just emit the code.
			for _, c := range code {
				out = append(out, spaces(ind)+"#"+c)
			}
		default:
			out = append(out, line)
		}
	}
	// Report .xpp files that no marker picked up (e.g. a new folder without a METHODS block).
	var walk func(d string) error
	walk = func(d string) error {
		es, err := readDir(d)
		if err != nil {
			return err
		}
		for _, e := range es {
			p := filepath.Join(d, e.Name())
			if e.IsDir() {
				if err := walk(p); err != nil {
					return err
				}
			} else if strings.HasSuffix(lower(e.Name()), ".xpp") && !used[absLower(p)] {
				r, _ := filepath.Rel(elDir, p)
				t.warn("%s: %s is not part of any METHODS block and was ignored", rel, filepath.ToSlash(r))
			}
		}
		return nil
	}
	if err := walk(elDir); err != nil {
		return nil, err
	}
	return out, nil
}

type included struct {
	rel, code, key, name string
}

// winDirLast and winBase mimic Node's path.dirname(r).split('/').pop() and path.basename(r) on Windows.
func winDirLast(r string) string {
	trimmed := strings.TrimRight(r, `/\`)
	i := strings.LastIndexAny(trimmed, `/\`)
	dir := "."
	if i == 0 {
		dir = trimmed[:1]
	} else if i > 0 {
		dir = strings.TrimRight(trimmed[:i], `/\`)
	}
	parts := strings.Split(dir, "/")
	return parts[len(parts)-1]
}

func winBase(r string) string {
	trimmed := strings.TrimRight(r, `/\`)
	return trimmed[strings.LastIndexAny(trimmed, `/\`)+1:]
}

func (t *Tool) buildProjectElement(proj *project, dir string, incl []included) ([]string, error) {
	prnPath := filepath.Join(dir, prnFile)
	nodeTypeFor := func(key string) (nodeType, bool) {
		if nt, ok := proj.nodeTypes.get(key); ok {
			return nt, true
		}
		return defaultNodeTypes.get(key)
	}

	var lines []string
	if exists(prnPath) {
		text, err := readText(prnPath)
		if err != nil {
			return nil, err
		}
		lines = splitLines(text)
	} else {
		lines = []string{"***Element: PRN", "", "; Microsoft Dynamics AX Project : " + proj.name + " unloaded",
			"; --------------------------------------------------------------------------------", "  PROJECTVERSION 2", "  ",
			"  PROJECT #" + proj.name, "  SHARED", "  PROPERTIES", "    Name                #" + proj.name, "  ENDPROPERTIES", "  ",
			"    PROJECTCLASS ProjectNode", "  ENDPROJECT", "  ", "", ""}
	}

	// Match nodes to elements by type folder + name (names repeat across types). A node whose ids
	// aren't known matches by name alone.
	id := func(folder, name string) string { return lower(folder) + ":" + lower(name) }
	includedIDs := map[string]bool{}
	includedNames := map[string]bool{}
	for _, e := range incl {
		includedIDs[id(typeFolder(e.code), e.name)] = true
		includedNames[lower(e.name)] = true
	}
	// Elements listed in xppproj.json are "ours": deleting their folder removes their project node.
	// (typeFolder also maps old raw-code folders such as DBE/ to their current name.)
	knownBefore := map[string]bool{}
	var knownList []string
	for _, r := range proj.elements {
		k := id(typeFolder(winDirLast(r)), winBase(r))
		if !knownBefore[k] {
			knownBefore[k] = true
			knownList = append(knownList, k)
		}
	}
	nodeID := func(n *node) string {
		if k := keyForNode(n, proj.nodeTypes); k != "" {
			return id(keyFolder(k), n.name)
		}
		return ""
	}

	remove := map[int]bool{}
	present := map[string]bool{}
	for _, n := range parseNodes(lines) {
		nid := nodeID(n)
		nm := lower(n.name)
		if nid != "" {
			present[nid] = true
		} else {
			present[nm] = true
		}
		var gone bool
		if nid != "" {
			gone = knownBefore[nid] && !includedIDs[nid]
		} else {
			some := false
			for _, k := range knownList {
				if strings.HasSuffix(k, ":"+nm) {
					some = true
					break
				}
			}
			gone = some && !includedNames[nm]
		}
		if gone {
			for k := n.start; k <= n.end; k++ {
				remove[k] = true
			}
		}
	}
	kept := lines[:0:0]
	for k, l := range lines {
		if !remove[k] {
			kept = append(kept, l)
		}
	}
	lines = kept

	for _, el := range incl {
		eid := id(typeFolder(el.code), el.name)
		if present[eid] || present[lower(el.name)] {
			continue
		}
		nt, ok := nodeTypeFor(el.key)
		if !ok {
			t.warn(`no project node type known for %s (%s); add "nodeTypes": {"%s": {"utilType": N, "nodeType": N}} to %s. It is still imported, just not listed in the project.`,
				el.key, el.name, el.key, projectFile)
			continue
		}
		// Put it after the last node of the same type, so it lands in that type's project group.
		var sibling *node
		for _, n := range parseNodes(lines) {
			if n.utilType.eq(nt.utilType) && n.nodeType.eq(nt.nodeType) {
				sibling = n
			}
		}
		var at, ind int
		if sibling != nil {
			at, ind = sibling.end+1, sibling.indent
		} else {
			at = -1
			for k, l := range lines {
				if jsTrim(l) == "ENDPROJECT" {
					at = k
					break
				}
			}
			if at < 0 {
				return nil, fmt.Errorf("%s: no ENDPROJECT line", prnFile)
			}
			ind = 4
		}
		p, q := spaces(ind), spaces(ind+2)
		ins := []string{p + "BEGINNODE", q + "FILETYPE 0", q + "UTILTYPE " + nt.utilType.String(), q + "UTILOBJECTID 0",
			q + "NODETYPE " + nt.nodeType.String(), q + "NAME #" + el.name, p + "ENDNODE"}
		at = min(at, len(lines))
		lines = append(lines[:at:at], append(ins, lines[at:]...)...)
		present[eid] = true
	}
	return lines, nil
}

// Build turns a project folder into one .xpo. outFile defaults to xppproj.json "output".
func (t *Tool) Build(dir, outFile string) error {
	if dir == "" {
		dir = "."
	}
	proj, err := loadProject(dir)
	if err != nil {
		return err
	}
	srcDir := filepath.Join(dir, "src")
	onDisk, err := discoverElements(srcDir)
	if err != nil {
		return err
	}
	onDiskSet := map[string]bool{}
	for _, r := range onDisk {
		onDiskSet[lower(r)] = true
	}
	var ordered []string
	orderedSet := map[string]bool{}
	for _, r := range proj.elements {
		if onDiskSet[lower(r)] {
			ordered = append(ordered, r)
			orderedSet[lower(r)] = true
		}
	}
	for _, r := range proj.elements {
		if !onDiskSet[lower(r)] {
			t.warn("element %s was removed (import does not delete it from the AOT)", r)
		}
	}

	type part struct {
		rel, code string
		lines     []string
	}
	var incl []included
	build := func(rel string) (*part, error) {
		lines, err := t.buildElement(filepath.Join(srcDir, filepath.FromSlash(rel)), rel)
		if err != nil {
			return nil, err
		}
		m := reElementCode.FindStringSubmatch(lines[0])
		if m == nil {
			return nil, fmt.Errorf("%s/%s: first line must be '***Element: <TYPE>'", rel, metaFile)
		}
		name := elementName(lines)
		if name == "" {
			name = winBase(rel)
		}
		incl = append(incl, included{rel: rel, code: m[1], key: nodeKey(m[1], lines), name: name})
		return &part{rel: rel, code: m[1], lines: lines}, nil
	}
	var parts []*part
	for _, rel := range ordered {
		p, err := build(rel)
		if err != nil {
			return err
		}
		parts = append(parts, p)
	}
	var fresh []*part
	for _, rel := range onDisk {
		if !orderedSet[lower(rel)] {
			p, err := build(rel)
			if err != nil {
				return err
			}
			fresh = append(fresh, p)
		}
	}
	sort.SliceStable(fresh, func(i, j int) bool {
		if ri, rj := typeRank(fresh[i].code), typeRank(fresh[j].code); ri != rj {
			return ri < rj
		}
		return localeCompare(fresh[i].rel, fresh[j].rel) < 0
	})
	parts = append(parts, fresh...)

	var out strings.Builder
	out.WriteString(bom + xpoHeader)
	for _, p := range parts {
		out.WriteString(strings.Join(p.lines, crlf) + crlf)
	}
	prnLines, err := t.buildProjectElement(proj, dir, incl)
	if err != nil {
		return err
	}
	out.WriteString(strings.Join(prnLines, crlf) + crlf)
	out.WriteString("***Element: END" + crlf)

	if outFile == "" {
		output := proj.output
		if output == "" {
			output = "build/" + proj.name + ".xpo"
		}
		outFile = filepath.Join(dir, output)
	}
	if err := writeText(outFile, out.String()); err != nil {
		return err
	}
	methods := 0
	for _, p := range parts {
		for _, l := range p.lines {
			if reSourceLine.MatchString(l) {
				methods++
			}
		}
	}
	t.printf("built %s: %d elements, %d methods", outFile, len(parts), methods)
	return nil
}

// ---------------------------------------------------------------- init, new

// Init starts an empty project folder.
func (t *Tool) Init(name, dir string) error {
	if name == "" {
		return fmt.Errorf("usage: xppc init <ProjectName> [dir]")
	}
	if dir == "" {
		dir = name
	}
	if exists(filepath.Join(dir, projectFile)) {
		return fmt.Errorf("%s already has a %s", dir, projectFile)
	}
	proj := &project{name: name, output: "build/" + name + ".xpo", nodeTypes: newNodeTypes()}
	if err := writeText(filepath.Join(dir, projectFile), proj.marshal()); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		return err
	}
	t.printf("created %s/%s", dir, projectFile)
	return nil
}

type template struct {
	folder string
	meta   []string
	files  [][2]string // file name, code (joined by \n)
}

var templateKinds = []string{"class", "job"}

func newTemplate(kind, n string) *template {
	switch kind {
	case "class":
		return &template{folder: "Classes",
			meta: []string{"***Element: CLS", "", "; Microsoft Dynamics AX Class: " + n + " unloaded",
				"; --------------------------------------------------------------------------------", "  CLSVERSION 1", "  ",
				"  CLASS #" + n, "    PROPERTIES", "      Name                #" + n, "      Extends             #",
				"      RunOn               #Called from", "    ENDPROPERTIES", "    ", "    METHODS",
				"      " + markMethods + "  | classDeclaration", "    ENDMETHODS", "  ENDCLASS", "", ""},
			files: [][2]string{{"classDeclaration.xpp", "class " + n + "\n{\n}"}, {"run.xpp", "public void run()\n{\n}"}},
		}
	case "job":
		return &template{folder: "Jobs",
			meta: []string{"***Element: JOB", "", "; Microsoft Dynamics AX Job: " + n + " unloaded",
				"; --------------------------------------------------------------------------------", "  JOBVERSION 1", "  ",
				"  SOURCE #" + n, "    " + markSource + " " + n + ".xpp", "  ENDSOURCE", "  PROPERTIES",
				"  ENDPROPERTIES", "  ", "", ""},
			files: [][2]string{{n + ".xpp", "static void " + n + "(Args _args)\n{\n}"}},
		}
	}
	return nil
}

// New scaffolds a new element in a project.
func (t *Tool) New(kind, name, dir string) error {
	tpl := newTemplate(kind, name)
	if tpl == nil || name == "" {
		return fmt.Errorf("usage: xppc new <%s> <Name> [projectDir]", strings.Join(templateKinds, "|"))
	}
	if dir == "" {
		dir = "."
	}
	if _, err := loadProject(dir); err != nil {
		return err
	}
	elDir := filepath.Join(dir, "src", tpl.folder, safeName(name))
	if exists(elDir) {
		return fmt.Errorf("%s already exists", elDir)
	}
	if err := writeText(filepath.Join(elDir, metaFile), strings.Join(tpl.meta, crlf)); err != nil {
		return err
	}
	for _, f := range tpl.files {
		if err := writeMethodFile(filepath.Join(elDir, f[0]), strings.Split(f[1], "\n")); err != nil {
			return err
		}
	}
	t.printf("created %s", elDir)
	return nil
}

// ---------------------------------------------------------------- roundtrip

// ErrRoundtripDiffers is returned by Roundtrip when the rebuilt file is not identical.
var ErrRoundtripDiffers = fmt.Errorf("roundtrip differs")

// Roundtrip unpacks and rebuilds a file in a temp folder and checks the result is byte-identical.
func (t *Tool) Roundtrip(xpoFile string) error {
	if xpoFile == "" {
		return fmt.Errorf("usage: xppc roundtrip <file.xpo>")
	}
	tmp, err := os.MkdirTemp("", "xppc-")
	if err != nil {
		return err
	}
	quiet := &Tool{Out: io.Discard, Err: t.Err}
	proj := filepath.Join(tmp, "p")
	if err := quiet.Unpack(xpoFile, proj); err != nil {
		return err
	}
	out := filepath.Join(tmp, "out.xpo")
	if err := quiet.Build(proj, out); err != nil {
		return err
	}
	a, err := os.ReadFile(xpoFile)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(out)
	if err != nil {
		return err
	}
	if bytes.Equal(a, b) {
		os.RemoveAll(tmp)
		t.printf("roundtrip OK: output is byte-identical")
		return nil
	}
	la, lb := splitLines(strings.TrimPrefix(string(a), bom)), splitLines(strings.TrimPrefix(string(b), bom))
	t.printf("roundtrip DIFFERS (sizes %d vs %d)", len(a), len(b))
	for k := 0; k < max(len(la), len(lb)); k++ {
		var x, y string
		if k < len(la) {
			x = la[k]
		}
		if k < len(lb) {
			y = lb[k]
		}
		if k >= len(la) || k >= len(lb) || x != y {
			t.printf("first difference at line %d:\n  original: %s\n  rebuilt : %s", k+1, jsonString(x), jsonString(y))
			break
		}
		if k == max(len(la), len(lb))-1 {
			t.printf("the lines are equal: the files differ in BOM or line endings")
		}
	}
	t.printf("temp files kept in %s", tmp)
	return ErrRoundtripDiffers
}

package xppc

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	crlf        = "\r\n"
	bom         = "\ufeff"
	xpoHeader   = "Exportfile for AOT version 1.0 or later" + crlf + "Formatversion: 1" + crlf + crlf
	metaFile    = "_meta.xpo"
	projectFile = "xppproj.json"
	prnFile     = "project.prn.xpo"
	markMethods = "%%XPP-METHODS"
	markSource  = "%%XPP-SOURCE"
)

// Element type code (***Element: XXX) -> folder name. All UT? codes (EDTs) go to ExtendedDataTypes.
// Unknown codes use the code itself.
var typeFolders = map[string]string{
	"DBE": "BaseEnums", "DBT": "Tables", "VIE": "Views", "MAP": "Maps",
	"MCR": "Macros", "CLS": "Classes", "QUE": "Queries", "FRM": "Forms", "JOB": "Jobs", "FTM": "MenuItems", "MNU": "Menus",
	"SRP": "SSRSReports", "SPV": "SecurityPrivileges", "SDT": "SecurityDuties", "SRO": "SecurityRoles",
}

var reEDTCode = regexp.MustCompile(`^UT[A-Z]$`)

func typeFolder(code string) string {
	if f, ok := typeFolders[code]; ok {
		return f
	}
	if reEDTCode.MatchString(code) {
		return "ExtendedDataTypes"
	}
	return code
}

// Build order for elements not in xppproj.json: enums and EDTs, tables, code, UI, then security
// (privileges point at menu items, duties at privileges, roles at duties). Others go after.
var typeOrder = []string{"DBE", "UT", "DBT", "MAP", "VIE", "MCR", "CLS", "QUE", "SRP", "FRM", "FTM", "MNU", "SPV", "SDT", "SRO", "JOB"}

func typeRank(code string) int {
	if reEDTCode.MatchString(code) {
		code = "UT"
	}
	for i, c := range typeOrder {
		if c == code {
			return i
		}
	}
	return len(typeOrder)
}

// Block keyword -> folder used for methods nested inside a named block.
var blockFolders = map[string]string{"DATASOURCE": "DataSources", "CONTROL": "Controls", "FIELD": "Fields", "DATAFIELD": "Fields"}

// Named blocks left out of method folder paths (a form datasource's OBJECTPOOL repeats its name).
var pathSkip = map[string]bool{"OBJECTPOOL": true}

var (
	reElementLine = jsRe(`^\*\*\*Element: (\w+)\s*$`)
	reElementCode = regexp.MustCompile(`^\*\*\*Element: (\w+)`)
	reElementName = jsRe(`^\s*[A-Z]+ #(.+?)\s*$`)
	reFirstToken  = jsRe(`^\s*([A-Z][A-Z_0-9]*)\b`)
	reMenuType    = jsRe(`^\s*Type:\s*(\d+)\s*$`)
	reSourceName  = regexp.MustCompile(`SOURCE #(.*)$`)
	reNameProp    = jsRe(`^\s*Name\s+#(.+?)\s*$`)
	reDataField   = jsRe(`^\s*DATAFIELD\s+(\S.*?)\s*$`)
	reUnsafe      = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
	reTrailDots   = regexp.MustCompile(`[. ]+$`)
	reTildeXpp    = regexp.MustCompile(`(~\d+)?\.xpp$`)
	reSourceLine  = jsRe(`^\s*SOURCE #`)
)

// ---------------------------------------------------------------- helpers

// readText reads a UTF-8 file without its BOM. Unlike Node, invalid UTF-8 bytes are kept as they are.
func readText(f string) (string, error) {
	b, err := os.ReadFile(f)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(string(b), bom), nil
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.Split(s, "\n")
}

func writeText(f, s string) error {
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	return os.WriteFile(f, []byte(s), 0o644)
}

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

func firstToken(l string) string {
	if m := reFirstToken.FindStringSubmatch(l); m != nil {
		return m[1]
	}
	return ""
}

func safeName(n string) string {
	s := reTrailDots.ReplaceAllString(reUnsafe.ReplaceAllString(n, "_"), "_")
	if s == "" {
		return "_"
	}
	return s
}

func lower(s string) string { return strings.ToLower(s) }

func spaces(n int) string {
	if n < 0 {
		n = 0
	}
	return strings.Repeat(" ", n)
}

// nodeKey is the key into node types: the element code, except menu items, which split by their 'Type: N' line.
func nodeKey(code string, lines []string) string {
	if code != "FTM" {
		return code
	}
	for _, l := range lines {
		if m := reMenuType.FindStringSubmatch(l); m != nil {
			return "FTM" + m[1]
		}
	}
	return "FTM"
}

// Method files contain code lines without the XPO '#' prefix.
func readMethodFile(f string) ([]string, error) {
	s, err := readText(f)
	if err != nil {
		return nil, err
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n"), nil
}

func writeMethodFile(f string, code []string) error {
	return writeText(f, strings.Join(code, crlf)+crlf)
}

// readDir lists a directory in NTFS order (case-insensitive), as Node's readdirSync does on Windows.
func readDir(d string) ([]os.DirEntry, error) {
	es, err := os.ReadDir(d)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(es, func(i, j int) bool { return strings.ToUpper(es[i].Name()) < strings.ToUpper(es[j].Name()) })
	return es, nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// ---------------------------------------------------------------- XPO parsing

type element struct {
	code  string
	lines []string // including the ***Element line
}

func splitElements(text string) []*element {
	var els []*element
	var cur *element
	for _, line := range splitLines(strings.TrimPrefix(text, bom)) {
		if m := reElementLine.FindStringSubmatch(line); m != nil {
			cur = &element{code: m[1], lines: []string{line}}
			els = append(els, cur)
		} else if cur != nil {
			cur.lines = append(cur.lines, line)
		}
	}
	return els
}

func elementName(lines []string) string {
	for _, l := range lines[min(1, len(lines)):] {
		if m := reElementName.FindStringSubmatch(l); m != nil {
			return m[1]
		}
	}
	return ""
}

type source struct {
	name string
	code []string
	end  int // index of ENDSOURCE
}

func parseSource(lines []string, i int, ctx string) (*source, error) {
	name := jsTrimEnd(reSourceName.FindStringSubmatch(lines[i])[1])
	prefix := spaces(indentOf(lines[i])+2) + "#"
	var code []string
	j := i + 1
	for ; j < len(lines); j++ {
		l := lines[j]
		if jsTrim(l) == "ENDSOURCE" && indentOf(l) == indentOf(lines[i]) {
			break
		}
		if !strings.HasPrefix(l, prefix) {
			return nil, fmt.Errorf("%s: unexpected line %d inside SOURCE #%s: %s", ctx, j+1, name, jsonString(l))
		}
		code = append(code, l[len(prefix):])
	}
	if j >= len(lines) {
		return nil, fmt.Errorf("%s: SOURCE #%s has no ENDSOURCE", ctx, name)
	}
	return &source{name: name, code: code, end: j}, nil
}

func isSourceLine(l string) bool { return firstToken(l) == "SOURCE" && strings.Contains(l, "SOURCE #") }

type methodFile struct {
	rel  string
	code []string
}

type block struct {
	kw   string
	name string // "" when unnamed
}

// unpackElement turns an element into a skeleton (_meta.xpo lines) plus method files.
func unpackElement(el *element, ctx string) ([]string, []methodFile, error) {
	lines := el.lines
	endKeywords := map[string]bool{}
	for _, l := range lines {
		if t := firstToken(l); strings.HasPrefix(t, "END") {
			endKeywords[t[3:]] = true
		}
	}

	var meta []string
	var files []methodFile
	usedFolders := map[string]bool{}
	var stack []*block

	folderFor := func() string {
		var named []*block
		if len(stack) > 1 {
			for _, b := range stack[1:] {
				if b.name != "" && !pathSkip[b.kw] {
					named = append(named, b)
				}
			}
		}
		// Controls are nested deeply but names are unique per form: keep only the innermost.
		lastControl := -1
		for i, b := range named {
			if b.kw == "CONTROL" {
				lastControl = i
			}
		}
		var segs []string
		for i, b := range named {
			if b.kw == "CONTROL" && i != lastControl {
				continue
			}
			f, ok := blockFolders[b.kw]
			if !ok {
				f = b.kw
			}
			segs = append(segs, f, safeName(b.name))
		}
		folder := strings.Join(segs, "/")
		candidate := folder
		for n := 2; usedFolders[lower(candidate)]; n++ {
			candidate = fmt.Sprintf("%s~%d", folder, n)
		}
		usedFolders[lower(candidate)] = true
		return candidate
	}
	relIn := func(folder, file string) string {
		if folder != "" {
			return folder + "/" + file
		}
		return file
	}

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		tok := firstToken(line)

		// Name property inside PROPERTIES names the enclosing block (and OBJECTPOOL names its DATASOURCE).
		if m := reNameProp.FindStringSubmatch(line); m != nil && len(stack) >= 2 && stack[len(stack)-1].kw == "PROPERTIES" {
			owner := stack[len(stack)-2]
			if owner.name == "" {
				owner.name = m[1]
			}
			if owner.kw == "OBJECTPOOL" && len(stack) >= 3 && stack[len(stack)-3].name == "" {
				stack[len(stack)-3].name = m[1]
			}
		}

		if tok == "METHODS" {
			// Collect SOURCE blocks; if the block holds nothing else, replace it with a folder marker.
			ind := indentOf(line)
			var methods []*source
			j, pure := i+1, true
			for ; j < len(lines); j++ {
				l := lines[j]
				if jsTrim(l) == "ENDMETHODS" && indentOf(l) == ind {
					break
				}
				if isSourceLine(l) {
					s, err := parseSource(lines, j, ctx)
					if err != nil {
						return nil, nil, err
					}
					methods = append(methods, s)
					j = s.end
				} else {
					pure = false
					break
				}
			}
			if pure && j < len(lines) {
				folder := folderFor()
				seen := map[string]bool{}
				for _, m := range methods {
					key := lower(m.name)
					if seen[key] || safeName(m.name) != m.name {
						pure = false
						break
					}
					seen[key] = true
				}
				if pure {
					names := make([]string, len(methods))
					for k, m := range methods {
						names[k] = m.name
					}
					meta = append(meta, line,
						spaces(ind+2)+jsTrimEnd(fmt.Sprintf("%s %s | %s", markMethods, folder, strings.Join(names, " "))),
						lines[j])
					for _, m := range methods {
						files = append(files, methodFile{rel: relIn(folder, m.name+".xpp"), code: m.code})
					}
					i = j
					continue
				}
				delete(usedFolders, lower(folder))
			}
			// fall through: treat as a normal block, SOURCE handled individually below
		}

		if isSourceLine(line) {
			s, err := parseSource(lines, i, ctx)
			if err != nil {
				return nil, nil, err
			}
			folder := folderFor()
			delete(usedFolders, lower(folder))
			name := s.name
			if name == "" {
				name = "_"
			}
			rel := relIn(folder, safeName(name)+".xpp")
			taken := func(r string) bool {
				for _, f := range files {
					if lower(f.rel) == lower(r) {
						return true
					}
				}
				return false
			}
			for n := 2; taken(rel); n++ {
				rel = reTildeXpp.ReplaceAllLiteralString(rel, fmt.Sprintf("~%d.xpp", n))
			}
			meta = append(meta, line, spaces(indentOf(line)+2)+markSource+" "+rel, lines[s.end])
			files = append(files, methodFile{rel: rel, code: s.code})
			i = s.end
			continue
		}

		meta = append(meta, line)
		// An END pops back to its matching block: some blocks never close (a DATASOURCE inside LINKTYPES).
		open := -1
		if strings.HasPrefix(tok, "END") {
			for k := len(stack) - 1; k >= 0; k-- {
				if stack[k].kw == tok[3:] {
					open = k
					break
				}
			}
		}
		if open >= 0 {
			stack = stack[:open]
		} else if tok != "" && endKeywords[tok] {
			// Form datasource fields carry their name on the keyword line: 'DATAFIELD ItemId'.
			name := ""
			if tok == "DATAFIELD" {
				if m := reDataField.FindStringSubmatch(line); m != nil {
					name = m[1]
				}
			}
			stack = append(stack, &block{kw: tok, name: name})
		}
	}
	return meta, files, nil
}

// ---------------------------------------------------------------- project nodes

type node struct {
	start, end, indent int
	utilType, nodeType jsNum
	name               string
}

var reNodeField = jsRe(`^(UTILTYPE|NODETYPE|NAME)\s+#?(.*)$`)

func parseNodes(prn []string) []*node {
	var nodes []*node
	for i := 0; i < len(prn); i++ {
		if jsTrim(prn[i]) != "BEGINNODE" {
			continue
		}
		n := &node{start: i, indent: indentOf(prn[i])}
		j := i + 1
		for ; j < len(prn) && jsTrim(prn[j]) != "ENDNODE"; j++ {
			m := reNodeField.FindStringSubmatch(jsTrim(prn[j]))
			if m == nil {
				continue
			}
			switch m[1] {
			case "UTILTYPE":
				n.utilType = jsToNumber(m[2])
			case "NODETYPE":
				n.nodeType = jsToNumber(m[2])
			case "NAME":
				n.name = m[2]
			}
		}
		n.end = j
		nodes = append(nodes, n)
		i = j
	}
	return nodes
}

// keyForNode is the node key (DBT, FTM1, ...) whose ids match a project node, or "".
func keyForNode(n *node, projTypes *nodeTypes) string {
	all := newNodeTypes()
	for _, k := range defaultNodeTypes.keys {
		all.set(k, defaultNodeTypes.m[k])
	}
	if projTypes != nil {
		for _, k := range projTypes.keys {
			all.set(k, projTypes.m[k])
		}
	}
	for _, k := range all.keys {
		if all.m[k].utilType.eq(n.utilType) && all.m[k].nodeType.eq(n.nodeType) {
			return k
		}
	}
	return ""
}

var reFTMKey = regexp.MustCompile(`^FTM\d$`)

func keyFolder(key string) string { return typeFolder(reFTMKey.ReplaceAllString(key, "FTM")) }

package xppc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// nodeType holds the project node ids of one element kind.
type nodeType struct {
	utilType jsNum
	nodeType jsNum
}

// nodeTypes is an insertion-ordered map, like a JS object with non-numeric keys.
type nodeTypes struct {
	keys []string
	m    map[string]nodeType
}

func newNodeTypes() *nodeTypes { return &nodeTypes{m: map[string]nodeType{}} }

func (n *nodeTypes) get(k string) (nodeType, bool) { v, ok := n.m[k]; return v, ok }

func (n *nodeTypes) set(k string, v nodeType) {
	if _, ok := n.m[k]; !ok {
		n.keys = append(n.keys, k)
	}
	n.m[k] = v
}

// Project node ids by node key (element code; menu items are FTM1 display, FTM2 output, FTM3 action).
// All taken from a real AX2012 export. Override or extend in xppproj.json "nodeTypes".
var defaultNodeTypes = func() *nodeTypes {
	n := newNodeTypes()
	add := func(k string, u, t float64) { n.set(k, nodeType{num(u), num(t)}) }
	add("DBE", 40, 209)
	add("UTS", 41, 234)
	add("UTR", 41, 233)
	add("UTE", 41, 228)
	add("UTZ", 41, 256)
	add("DBT", 44, 204)
	add("MAP", 44, 236)
	add("VIE", 44, 243)
	add("MCR", 4, 218)
	add("CLS", 45, 329)
	add("FRM", 11, 201)
	add("SRP", 85, 1439)
	add("FTM1", 1, 296)
	add("FTM2", 2, 296)
	add("FTM3", 3, 296)
	add("MNU", 16, 205)
	add("SPV", 134, 1628)
	add("SDT", 135, 1630)
	add("SRO", 133, 1626)
	add("JOB", 5, 215)
	return n
}()

// project is the content of xppproj.json.
type project struct {
	name      string
	output    string // "" when missing
	elements  []string
	nodeTypes *nodeTypes
}

// marshal is JSON.stringify(proj, null, 2) + '\n' for the fields xppc writes.
func (p *project) marshal() string {
	var b strings.Builder
	b.WriteString("{\n")
	b.WriteString(`  "name": ` + jsonString(p.name) + ",\n")
	b.WriteString(`  "output": ` + jsonString(p.output) + ",\n")
	if len(p.elements) == 0 {
		b.WriteString(`  "elements": [],` + "\n")
	} else {
		b.WriteString(`  "elements": [` + "\n")
		for i, e := range p.elements {
			b.WriteString("    " + jsonString(e))
			if i < len(p.elements)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString("  ],\n")
	}
	if len(p.nodeTypes.keys) == 0 {
		b.WriteString(`  "nodeTypes": {}` + "\n")
	} else {
		b.WriteString(`  "nodeTypes": {` + "\n")
		for i, k := range p.nodeTypes.keys {
			nt := p.nodeTypes.m[k]
			var fields []string
			if nt.utilType.defined {
				fields = append(fields, `      "utilType": `+jsonNumber(nt.utilType))
			}
			if nt.nodeType.defined {
				fields = append(fields, `      "nodeType": `+jsonNumber(nt.nodeType))
			}
			b.WriteString("    " + jsonString(k) + ": ")
			if len(fields) == 0 {
				b.WriteString("{}")
			} else {
				b.WriteString("{\n" + strings.Join(fields, ",\n") + "\n    }")
			}
			if i < len(p.nodeTypes.keys)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString("  }\n")
	}
	b.WriteString("}\n")
	return b.String()
}

func loadProject(dir string) (*project, error) {
	f := filepath.Join(dir, projectFile)
	if _, err := os.Stat(f); err != nil {
		return nil, fmt.Errorf("%s not found (run 'xppc unpack' or 'xppc init' first)", f)
	}
	text, err := readText(f)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil, fmt.Errorf("%s: invalid JSON: %v", f, err)
	}
	p := &project{name: "undefined", nodeTypes: newNodeTypes()} // JS would print 'undefined' for a missing name
	if v, ok := raw["name"]; ok {
		_ = json.Unmarshal(v, &p.name)
	}
	if v, ok := raw["output"]; ok {
		_ = json.Unmarshal(v, &p.output)
	}
	if v, ok := raw["elements"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.elements); err != nil {
			return nil, fmt.Errorf("%s: \"elements\" must be a list of strings", f)
		}
	}
	if v, ok := raw["nodeTypes"]; ok && string(v) != "null" {
		if err := parseNodeTypes(v, p.nodeTypes); err != nil {
			return nil, fmt.Errorf("%s: \"nodeTypes\": %v", f, err)
		}
	}
	return p, nil
}

// parseNodeTypes reads {"KEY": {"utilType": N, "nodeType": N}, ...} keeping key order.
func parseNodeTypes(data []byte, into *nodeTypes) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return fmt.Errorf("must be an object")
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		key := t.(string)
		var v map[string]any
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("%s: %v", key, err)
		}
		into.set(key, nodeType{utilType: anyNum(v["utilType"]), nodeType: anyNum(v["nodeType"])})
	}
	return nil
}

func anyNum(x any) jsNum {
	switch n := x.(type) {
	case nil:
		return jsNum{}
	case float64:
		return num(n)
	}
	return num(math.NaN()) // a non-number never equals a node id
}

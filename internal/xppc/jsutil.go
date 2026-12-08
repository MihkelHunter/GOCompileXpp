package xppc

// Helpers that reproduce JavaScript semantics the original xppc.js relied on, so the Go port
// produces byte-identical output: JS whitespace (\s, trim), number parsing (+str),
// String.prototype.localeCompare ordering and JSON.stringify formatting.

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// jsSpace is the set of characters JS treats as whitespace in \s and trim().
const jsSpace = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

const jsSpaceClass = `\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

func isJSSpace(r rune) bool { return strings.ContainsRune(jsSpace, r) }

func jsTrim(s string) string    { return strings.TrimFunc(s, isJSSpace) }
func jsTrimEnd(s string) string { return strings.TrimRightFunc(s, isJSSpace) }

// jsSplitWS is s.split(/\s+/).filter(Boolean).
func jsSplitWS(s string) []string { return strings.FieldsFunc(s, isJSSpace) }

// jsRe compiles a JS-style pattern, mapping \s and \S to JS's whitespace set
// (Go's \s is ASCII only).
func jsRe(p string) *regexp.Regexp {
	p = strings.ReplaceAll(p, `\s`, "["+jsSpaceClass+"]")
	p = strings.ReplaceAll(p, `\S`, "[^"+jsSpaceClass+"]")
	return regexp.MustCompile(p)
}

// jsNum is a JS value used as a number: undefined, or a float64 (possibly NaN).
type jsNum struct {
	defined bool
	v       float64
}

func num(v float64) jsNum { return jsNum{defined: true, v: v} }

// eq is JS ===: undefined equals undefined, NaN equals nothing.
func (a jsNum) eq(b jsNum) bool {
	if !a.defined || !b.defined {
		return a.defined == b.defined
	}
	return a.v == b.v
}

// String is JS String(x).
func (a jsNum) String() string {
	switch {
	case !a.defined:
		return "undefined"
	case math.IsNaN(a.v):
		return "NaN"
	case math.IsInf(a.v, 1):
		return "Infinity"
	case math.IsInf(a.v, -1):
		return "-Infinity"
	}
	return strconv.FormatFloat(a.v, 'f', -1, 64)
}

var reJSDecimal = regexp.MustCompile(`^[+-]?(\d+\.?\d*([eE][+-]?\d+)?|\.\d+([eE][+-]?\d+)?)$`)

// jsToNumber is JS +str.
func jsToNumber(s string) jsNum {
	t := jsTrim(s)
	if t == "" {
		return num(0)
	}
	switch t {
	case "Infinity", "+Infinity":
		return num(math.Inf(1))
	case "-Infinity":
		return num(math.Inf(-1))
	}
	if len(t) > 2 && t[0] == '0' {
		base := 0
		switch t[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			if strings.ContainsAny(t[2:], "_+-") {
				return num(math.NaN())
			}
			if v, err := strconv.ParseUint(t[2:], base, 64); err == nil {
				return num(float64(v))
			}
			return num(math.NaN())
		}
	}
	if !reJSDecimal.MatchString(t) {
		return num(math.NaN())
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil && !math.IsInf(v, 0) {
		return num(math.NaN())
	}
	return num(v)
}

var collator = collate.New(language.Und)

// localeCompare is a.localeCompare(b) with the default (root) collation.
func localeCompare(a, b string) int { return collator.CompareString(a, b) }

// jsonString is JSON.stringify of a string.
func jsonString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(`\u00`)
				b.WriteString(strconv.FormatInt(int64(r)>>4, 16))
				b.WriteString(strconv.FormatInt(int64(r)&15, 16))
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// jsonNumber is JSON.stringify of a number value (NaN and infinities become null).
func jsonNumber(n jsNum) string {
	if math.IsNaN(n.v) || math.IsInf(n.v, 0) {
		return "null"
	}
	return n.String()
}

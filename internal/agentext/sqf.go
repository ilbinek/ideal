// Package agentext is the server add-on's extension library without the C
// bridge: everything the library does, as ordinary Go that tests can run. The
// bridge in agent/ext only moves bytes between the game's calling convention
// and Handle.
package agentext

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The game hands an extension its arguments as text, each one written the way
// the script language writes values: 12.5, "text with ""doubled"" quotes",
// true, [1,"a",[false]]. ParseValue reads that back into Go values (float64,
// string, bool, []any, nil); FormatValue writes Go values in the subset the
// game's parseSimpleArray accepts, which takes data and never runs code.

// maxDepth bounds how deeply arrays may nest.
const maxDepth = 32

var errSyntax = errors.New("not a script value")

type sqfParser struct {
	s     string
	i     int
	depth int
}

// ParseValue reads one script value. Anything after it other than blanks is an error.
func ParseValue(s string) (any, error) {
	p := &sqfParser{s: s}
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	p.blanks()
	if p.i != len(p.s) {
		return nil, fmt.Errorf("%w: unexpected %q at %d", errSyntax, p.s[p.i], p.i)
	}
	return v, nil
}

// ParseArray reads a script array.
func ParseArray(s string) ([]any, error) {
	v, err := ParseValue(s)
	if err != nil {
		return nil, err
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: not an array", errSyntax)
	}
	return arr, nil
}

func (p *sqfParser) blanks() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n' || p.s[p.i] == '\r') {
		p.i++
	}
}

func (p *sqfParser) value() (any, error) {
	p.blanks()
	if p.i >= len(p.s) {
		return nil, fmt.Errorf("%w: empty", errSyntax)
	}
	switch c := p.s[p.i]; {
	case c == '[':
		return p.array()
	case c == '"' || c == '\'':
		return p.str(c)
	default:
		return p.word()
	}
}

func (p *sqfParser) array() (any, error) {
	if p.depth++; p.depth > maxDepth {
		return nil, fmt.Errorf("%w: nested too deeply", errSyntax)
	}
	defer func() { p.depth-- }()
	p.i++ // [
	out := []any{}
	p.blanks()
	if p.i < len(p.s) && p.s[p.i] == ']' {
		p.i++
		return out, nil
	}
	for {
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		p.blanks()
		if p.i >= len(p.s) {
			return nil, fmt.Errorf("%w: array not closed", errSyntax)
		}
		switch p.s[p.i] {
		case ',':
			p.i++
		case ']':
			p.i++
			return out, nil
		default:
			return nil, fmt.Errorf("%w: unexpected %q at %d", errSyntax, p.s[p.i], p.i)
		}
	}
}

// str reads a string. A quote inside it is written twice.
func (p *sqfParser) str(quote byte) (any, error) {
	p.i++
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == quote {
			if p.i+1 < len(p.s) && p.s[p.i+1] == quote {
				b.WriteByte(quote)
				p.i += 2
				continue
			}
			p.i++
			return b.String(), nil
		}
		b.WriteByte(c)
		p.i++
	}
	return nil, fmt.Errorf("%w: string not closed", errSyntax)
}

// word reads a number, true, false, or one of the ways the game writes
// "nothing" (any, nil, <null>, objNull and its kin), which all become nil.
func (p *sqfParser) word() (any, error) {
	start := p.i
	for p.i < len(p.s) && p.s[p.i] != ',' && p.s[p.i] != ']' && p.s[p.i] != '[' {
		p.i++
	}
	w := strings.TrimSpace(p.s[start:p.i])
	switch strings.ToLower(w) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "any", "nil", "<null>", "null", "objnull", "grpnull", "<null-object>", "<null-group>", "scalar nan", "nan":
		return nil, nil
	}
	if w == "" {
		return nil, fmt.Errorf("%w: empty value at %d", errSyntax, start)
	}
	// The game writes large and small numbers as 1.23457e+006.
	f, err := strconv.ParseFloat(w, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil, fmt.Errorf("%w: %q", errSyntax, clip(w))
	}
	return f, nil
}

func clip(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}

// FormatValue writes a value for parseSimpleArray. It takes what JSON decoding
// produces (float64, string, bool, nil, []any, and maps, which have no place
// in a script array and are refused) plus Go's integer types.
//
// Nothing in the result can be code: a string is quoted with its quotes
// doubled, and every other value is written from a fixed alphabet.
func FormatValue(v any) (string, error) {
	var b strings.Builder
	if err := formatInto(&b, v, 0); err != nil {
		return "", err
	}
	return b.String(), nil
}

func formatInto(b *strings.Builder, v any, depth int) error {
	if depth > maxDepth {
		return errors.New("nested too deeply")
	}
	switch x := v.(type) {
	case nil:
		// parseSimpleArray has no "nothing"; an empty string is the nearest
		// thing a script can test for.
		b.WriteString(`""`)
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		if !utf8.ValidString(x) {
			return errors.New("string is not valid UTF-8")
		}
		if strings.IndexByte(x, 0) >= 0 {
			return errors.New("string contains a NUL byte")
		}
		b.WriteByte('"')
		b.WriteString(strings.ReplaceAll(x, `"`, `""`))
		b.WriteByte('"')
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return errors.New("number is not finite")
		}
		b.WriteString(strconv.FormatFloat(x, 'f', -1, 64))
	case int:
		b.WriteString(strconv.Itoa(x))
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case uint64:
		b.WriteString(strconv.FormatUint(x, 10))
	case []any:
		b.WriteByte('[')
		for i, el := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := formatInto(b, el, depth+1); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	default:
		return fmt.Errorf("a %T cannot be written as a script value", v)
	}
	return nil
}

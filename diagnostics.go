package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"text/scanner"
	"unicode"
)

// Keep the one-line error contract for compiler clients. Only the CLI prints
// excerpts, taken from the exact input that produced the tokens.
type diagnostic struct {
	pos     scanner.Position
	message string
	line    *string
	related *diagnostic
}

func (d diagnostic) Error() string { return d.pos.String() + ": " + d.message }

func (t token) fail(msg string, args ...any) {
	panic(diagnostic{pos: t.pos, message: fmt.Sprintf(msg, args...)})
}

func (t token) failRelated(at token, note, msg string, args ...any) {
	panic(diagnostic{pos: t.pos, message: fmt.Sprintf(msg, args...), related: &diagnostic{pos: at.pos, message: "注：" + note}})
}

func (d *diagnostic) capture(src string) {
	off := d.pos.Offset
	if !d.pos.IsValid() || off < 0 || off > len(src) {
		return
	}
	start := strings.LastIndexByte(src[:off], '\n') + 1
	line, _, _ := strings.Cut(src[start:], "\n")
	line = strings.Clone(strings.TrimSuffix(line, "\r"))
	d.line = &line
}

func (d *diagnostic) attach(modules *moduleSet) {
	if modules == nil {
		return
	}
	for ; d != nil; d = d.related {
		if d.line != nil {
			continue
		}
		for _, m := range modules.OrderedModules() {
			if m.Path == d.pos.Filename {
				d.capture(m.Source)
				if m.Kind == moduleUser && m.PrivatePrefix != "" {
					d.message = strings.ReplaceAll(d.message, m.PrivatePrefix+"_", "_")
				}
				break
			}
		}
	}
}

func writeDiagnostic(w io.Writer, err error) {
	fmt.Fprintln(w, err)
	var d diagnostic
	if !errors.As(err, &d) {
		return
	}
	for cur := &d; cur != nil; cur = cur.related {
		if cur != &d {
			fmt.Fprintln(w, cur)
		}
		if cur.line == nil {
			continue
		}
		text, caret := diagnosticLine(*cur.line, cur.pos.Column)
		label := fmt.Sprint(cur.pos.Line)
		fmt.Fprintf(w, " %s | %s\n %s | %s^\n", label, text, strings.Repeat(" ", len(label)), strings.Repeat(" ", caret))
	}
}

// scanner counts runes. Expand tabs at four-column stops and account for
// common wide characters and combining marks in terminal output.
func diagnosticLine(line string, column int) (string, int) {
	var b strings.Builder
	width, caret := 0, 0
	for _, r := range line {
		switch {
		case r == '\t':
			n := 4 - width%4
			b.WriteString(strings.Repeat(" ", n))
			width += n
		case unicode.IsControl(r):
			b.WriteRune('�')
			width++
		default:
			b.WriteRune(r)
			switch {
			case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
			case unicode.In(r, unicode.Han, unicode.Hangul, unicode.Hiragana, unicode.Katakana) || r >= 0x3000 && r <= 0x303f || r >= 0xff01 && r <= 0xff60 || r >= 0x1f300 && r <= 0x1faff:
				width += 2
			default:
				width++
			}
		}
		column--
		if column > 0 {
			caret = width
		}
	}
	return b.String(), caret
}

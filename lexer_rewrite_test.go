package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// goLexerDump formats the existing Go lexer as the machine-readable token dump
// consumed by the Qiu lexer differential test.
func goLexerDump(path, src string) (out string, status int, diagnosticText string) {
	defer func() {
		if x := recover(); x != nil {
			d, ok := x.(diagnostic)
			if !ok {
				panic(x)
			}
			out = fmt.Sprintf("E\t%d\t%d\t%d\t%s\n", d.pos.Line, d.pos.Column, d.pos.Offset, d.message)
			status = 1
			diagnosticText = d.pos.String() + ": " + d.message + "\n"
		}
	}()
	var b strings.Builder
	for _, tok := range lex(path, src) {
		fmt.Fprintf(&b, "T\t%d\t%d\t%d\t%d\t%s\n", tok.kind, tok.pos.Line, tok.pos.Column, tok.pos.Offset, hex.EncodeToString([]byte(tok.text)))
	}
	return b.String(), 0, ""
}

func runQiuLexerDump(t *testing.T, bin, path string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run lexer dump: %v", err)
		}
		code = exit.ExitCode()
	}
	return stdout.String(), stderr.String(), code
}

func compareLexerSource(t *testing.T, bin, path string, src []byte) {
	t.Helper()
	if err := os.WriteFile(path, src, 0644); err != nil {
		t.Fatal(err)
	}
	wantOut, wantStatus, wantDiag := goLexerDump(path, string(src))
	gotOut, gotDiag, gotStatus := runQiuLexerDump(t, bin, path)
	if gotStatus != wantStatus || gotOut != wantOut || gotDiag != wantDiag {
		t.Fatalf("lexer mismatch for %q\nwant status=%d stdout=%q stderr=%q\ngot  status=%d stdout=%q stderr=%q", src, wantStatus, wantOut, wantDiag, gotStatus, gotOut, gotDiag)
	}
}

func unicodeBoundarySource() string {
	var b strings.Builder
	var digits []rune
	in := false
	var start rune
	for r := rune(0); r <= unicode.MaxRune; r++ {
		cur := unicode.IsLetter(r) || unicode.IsDigit(r)
		if cur && !in {
			start = r
			in = true
		}
		if !cur && in {
			for _, edge := range []rune{start, r - 1} {
				b.WriteRune(edge)
				b.WriteByte(' ')
				if unicode.IsDigit(edge) {
					digits = append(digits, edge)
				}
			}
			in = false
		}
	}
	if in {
		b.WriteRune(start)
		b.WriteByte(' ')
		b.WriteRune(unicode.MaxRune)
		b.WriteByte(' ')
	}
	// Digits are valid identifier runes only after the leading rune.
	for _, r := range digits {
		b.WriteByte('a')
		b.WriteRune(r)
		b.WriteByte(' ')
	}
	// Combining marks, symbols and non-ASCII spaces are not identifier runes.
	b.WriteString("e\u0301 \u00a0 \u2160 \u0663 \uff11 a\uff11")
	return b.String()
}

func TestLexerRewriteDifferential(t *testing.T) {
	if _, ok := hostNativeTarget(); !ok {
		t.Skip("requires native host")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "lexer-dump")
	if err := cli([]string{"build", "compiler/lexer_dump.qiu", "-o", bin}); err != nil {
		t.Fatal(err)
	}

	var files []string
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".qiu") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no Qiu sources found")
	}
	path := filepath.Join(dir, "input.qiu")
	for _, file := range files {
		t.Run("file/"+filepath.ToSlash(file), func(t *testing.T) {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			compareLexerSource(t, bin, path, src)
		})
	}

	cases := []struct {
		name string
		src  []byte
	}{
		{"empty", []byte("")},
		{"space", []byte(" ")},
		{"newline", []byte("\n")},
		{"newline-space", []byte("\n ")},
		{"ident", []byte("a")},
		{"ident-newline", []byte("a\n")},
		{"bom-first", []byte("\ufeffvoid")},
		{"bom-space", []byte("\ufeff void")},
		{"bom-only", []byte("\ufeff")},
		{"bom-middle", []byte("a\ufeffb")},
		{"bom-invalid", []byte{0xef, 0xbb, 0xbf, 0xff}},
		{"nul-whitespace", []byte("  \x00")},
		{"nul-after-comment", []byte("/*x*/ \x00")},
		{"nul-after-two-comments", []byte("/*x*/ //y\n\x00")},
		{"nul-in-ident", []byte("a\x00")},
		{"nul-in-string", []byte("\"a\x00\"")},
		{"nul-in-block-comment", []byte("/*\x00*/")},
		{"nul-in-line-comment", []byte("//x\x00\n")},
		{"invalid-leading", []byte{0xff}},
		{"invalid-after-space", []byte("  \xff")},
		{"invalid-in-ident", []byte("a\xffb")},
		{"invalid-after-digits", []byte{49, 50, 255}},
		{"invalid-after-first-digit", []byte{49, 255}},
		{"invalid-after-operator", []byte("==\xff")},
		{"invalid-after-comment", []byte("/*x*/\xff")},
		{"invalid-after-comment-digit", []byte("/*x*/1\xff")},
		{"invalid-after-space-digit", []byte("1 \xff")},
		{"nul-after-bom", []byte("\ufeff\x00")},
		{"invalid-after-string", []byte("\"a\"\xff")},
		{"invalid-after-ident", []byte("a\xff")},
		{"bad-escape", []byte("\"\\q\"")},
		{"short-octal", []byte("\"\\12\"")},
		{"short-hex", []byte("\"\\x4\"")},
		{"short-u", []byte("\"\\u123\"")},
		{"eight-digit-u", []byte("\"\\U00110000\"")},
		{"valid-escapes", []byte("\"\\x41\\u4e2d\\U0001f600\\a\\b\\f\\n\\r\\t\\v\\\\\\\"\"")},
		{"escaped-newline", []byte("\"a\nb\"")},
		{"raw-cr-in-string", []byte("\"a\rb\"")},
		{"open-comment", []byte("/*")},
		{"open-comment-slash", []byte("/*/")},
		{"empty-comment", []byte("/**/")},
		{"star-comment", []byte("/***/")},
		{"line-comment-eof", []byte("//")},
		{"line-comment-newline", []byte("//\n")},
		{"slash", []byte("/")},
		{"numbers", []byte("1 12 123a 1_2")},
		{"operators", []byte("== === <=> &&& ||| != !")},
		{"adjacent-operators", []byte("a!=b<=c>=d&&e||f")},
		{"char-and-backtick", []byte("'a' `raw`")},
		{"dots-and-prefixes", []byte(".5 0x10 1.2")},
		{"crlf", []byte("\r\n a")},
		{"crlf-ident", []byte("a\r\nb")},
		{"block-comment-lines", []byte("/*\n*/x")},
		{"unicode-identifiers", []byte("é 中文 Ⅳ ٣ １ a１ e\u0301 \u00a0x")},
		{"utf8-min-max", []byte("\u0080 \u07ff \u0800 \ud7ff \ue000 \uffff \U00010000 \U0010ffff")},
		{"invalid-overlong-c0", []byte{0xc0, 0xaf}},
		{"invalid-overlong-e0", []byte{0xe0, 0x80, 0xaf}},
		{"invalid-surrogate", []byte{0xed, 0xa0, 0x80}},
		{"invalid-overlong-f0", []byte{0xf0, 0x80, 0x80, 0xaf}},
		{"invalid-too-high", []byte{0xf4, 0x90, 0x80, 0x80}},
		{"invalid-leading-f5", []byte{0xf5, 0x80, 0x80, 0x80}},
		{"invalid-truncated-3", []byte{0xe4, 0xb8}},
		{"invalid-truncated-2", []byte{0xc2}},
		{"invalid-continuation", []byte{0xe4, 0x41, 0x80}},
		{"invalid-continuation-4", []byte{0xf0, 0x9f, 0x98}},
		{"invalid-lone-continuation", []byte{0x80}},
		{"invalid-lone-continuation-bf", []byte{0xbf}},
		{"valid-emoji", []byte("\U0001f600")},
		{"unicode-boundaries", []byte(unicodeBoundarySource())},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compareLexerSource(t, bin, path, tc.src)
		})
	}
}

func TestLexerRewriteQiuTests(t *testing.T) {
	if _, ok := hostNativeTarget(); !ok {
		t.Skip("requires native host")
	}
	var status int
	out, stderr, _ := captureCLIOutput(t, func() error {
		status = runCLI([]string{"test", "compiler/lexer_test.qiu"})
		return nil
	})
	if status != 0 || stderr != "" || !strings.HasSuffix(out, "7 passed, 0 failed\n") {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out, stderr)
	}
}

package tui

import (
	"errors"
	"testing"
)

func TestParseExAddressesAndRanges(t *testing.T) {
	tests := []struct {
		input     string
		kind      ExParseKind
		all       bool
		single    bool
		start     ExAddress
		end       ExAddress
		separator rune
	}{
		{input: ":42", kind: ExParseAddress, single: true, start: ExAddress{Kind: ExAddressLine, Line: 42}, end: ExAddress{Kind: ExAddressLine, Line: 42}},
		{input: ":$", kind: ExParseAddress, single: true, start: ExAddress{Kind: ExAddressLast}, end: ExAddress{Kind: ExAddressLast}},
		{input: ":.+2", kind: ExParseAddress, single: true, start: ExAddress{Kind: ExAddressCurrent, Offset: 2}, end: ExAddress{Kind: ExAddressCurrent, Offset: 2}},
		{input: ":-", kind: ExParseAddress, single: true, start: ExAddress{Kind: ExAddressCurrent, Offset: -1}, end: ExAddress{Kind: ExAddressCurrent, Offset: -1}},
		{input: ":1,3", kind: ExParseAddress, start: ExAddress{Kind: ExAddressLine, Line: 1}, end: ExAddress{Kind: ExAddressLine, Line: 3}, separator: ','},
		{input: ":.,.+2", kind: ExParseAddress, start: ExAddress{Kind: ExAddressCurrent}, end: ExAddress{Kind: ExAddressCurrent, Offset: 2}, separator: ','},
		{input: ":%", kind: ExParseAddress, all: true},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got := ParseEx(tc.input)
			if got.Kind != tc.kind {
				t.Fatalf("kind = %v, want %v (%#v)", got.Kind, tc.kind, got)
			}
			if got.Err != nil {
				t.Fatalf("unexpected error: %v", got.Err)
			}
			if got.Range.All != tc.all || got.Range.Single != tc.single || got.Range.Start != tc.start || got.Range.End != tc.end || got.Range.Separator != tc.separator {
				t.Fatalf("range = %#v, want all=%t single=%t start=%#v end=%#v separator=%q", got.Range, tc.all, tc.single, tc.start, tc.end, tc.separator)
			}
		})
	}

	got := ParseEx(":%s/foo/bar/g")
	if got.Kind != ExParseSubstitute || !got.Range.All || got.Substitute == nil || got.Substitute.Pattern != "foo" {
		t.Fatalf("substitute range = %#v", got)
	}
}

func TestParseExRejectsMalformedRanges(t *testing.T) {
	for _, input := range []string{":,3", ":1,", ":1,,3", ":%,3", ":%+1", ":1,2,3"} {
		got := ParseEx(input)
		if got.Kind != ExParseError || got.Err == nil || !errors.Is(got.Err, ErrExMalformed) {
			t.Errorf("ParseEx(%q) = %#v, want malformed error", input, got)
		}
	}
}

func TestParseExCommandsTakePrecedenceOverNotesNames(t *testing.T) {
	tests := []struct {
		input, command, alias, args string
		bang                        bool
	}{
		{input: ":e", command: "edit", alias: "e"},
		{input: ":edit work/B.md", command: "edit", alias: "edit", args: "work/B.md"},
		{input: ":su/foo/bar/g", command: "substitute", alias: "su", args: "/foo/bar/g"},
		{input: ":sub#foo#bar#", command: "substitute", alias: "sub", args: "#foo#bar#"},
		{input: ":x", command: "xit", alias: "x"},
		{input: ":wa", command: "wall", alias: "wa"},
		{input: ":up!", command: "update", alias: "up", bang: true},
		{input: ":q!", command: "quit", alias: "q", bang: true},
		{input: ":colo nord", command: "colorscheme", alias: "colo", args: "nord"},
		{input: ":set number", command: "set", alias: "set", args: "number"},
		{input: ":find", command: "find", alias: "find"},
		{input: ":find B", command: "find", alias: "find", args: "B"},
		{input: ":editor", command: "editor", alias: "editor"},
		{input: ":search", command: "search", alias: "search"},
		{input: ":warnings", command: "warnings", alias: "warnings"},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got := ParseEx(tc.input)
			wantKind := ExParseCommand
			if tc.command == "substitute" {
				wantKind = ExParseSubstitute
			}
			if got.Kind != wantKind || got.Err != nil || got.Command != tc.command || got.Alias != tc.alias || got.Args != tc.args || got.Bang != tc.bang {
				t.Fatalf("ParseEx(%q) = %#v", tc.input, got)
			}
		})
	}
}

func TestParseExPlainTextAndUnsupportedCommands(t *testing.T) {
	for _, input := range []string{"", ":", "scan warnings", ":scan warnings", "does not exist", ":does-not-exist"} {
		got := ParseEx(input)
		if got.Kind != ExParsePlain || got.Err != nil {
			t.Errorf("ParseEx(%q) = %#v, want plain input", input, got)
		}
	}
	for _, input := range []string{":r", ":read file", ":g/pat/d", ":sp", ":!echo hi", ":map x y", ":term"} {
		got := ParseEx(input)
		if got.Kind != ExParseUnsupported || got.Err == nil || !errors.Is(got.Err, ErrExUnsupported) {
			t.Errorf("ParseEx(%q) = %#v, want unsupported command", input, got)
		}
	}
}

func TestParseExValidatesBangAndArguments(t *testing.T) {
	for _, input := range []string{":q! now", ":e! B", ":q now", ":w file", ":noh now", ":1q", ":1,3e B"} {
		got := ParseEx(input)
		if got.Kind != ExParseError || got.Err == nil || !errors.Is(got.Err, ErrExArguments) {
			t.Errorf("ParseEx(%q) = %#v, want argument error", input, got)
		}
	}
}

func TestParseExSubstituteDelimitersFlagsAndEscapes(t *testing.T) {
	tests := []struct {
		input, pattern, replacement        string
		global, ignore, sensitive, confirm bool
	}{
		{input: ":s/foo/bar/", pattern: "foo", replacement: "bar"},
		{input: ":s/foo/bar", pattern: "foo", replacement: "bar"},
		{input: `:s#foo\#bar#baz\#qux#gic`, pattern: `foo\#bar`, replacement: `baz\#qux`, global: true, ignore: true, confirm: true},
		{input: `:s/foo/\1-&/I`, pattern: "foo", replacement: `\1-&`, sensitive: true},
		{input: ":s//bar/", pattern: "", replacement: "bar"},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got := ParseEx(tc.input)
			if got.Kind != ExParseSubstitute || got.Substitute == nil || got.Err != nil {
				t.Fatalf("ParseEx(%q) = %#v", tc.input, got)
			}
			sub := got.Substitute
			if sub.Pattern != tc.pattern || sub.Replacement != tc.replacement || sub.Flags.Global != tc.global || sub.Flags.IgnoreCase != tc.ignore || sub.Flags.CaseSensitive != tc.sensitive || sub.Flags.Confirm != tc.confirm {
				t.Fatalf("substitute = %#v", sub)
			}
		})
	}
	if got := ParseEx(":&"); got.Kind != ExParseSubstitute || got.Substitute == nil || !got.Substitute.Repeat {
		t.Fatalf("repeat substitute = %#v", got)
	}
}

func TestParseExRejectsMalformedSubstitutions(t *testing.T) {
	for _, input := range []string{":s/foo", `:s/foo/bar\`, ":s/foo/bar/x", ":s/foo/bar/gg", ":s/foo/bar/iI", ":s/foo/bar/cx", ":s/foo/bar/ z"} {
		got := ParseEx(input)
		if got.Kind != ExParseError || got.Err == nil || !errors.Is(got.Err, ErrExMalformed) {
			t.Errorf("ParseEx(%q) = %#v, want malformed substitute", input, got)
		}
	}
}

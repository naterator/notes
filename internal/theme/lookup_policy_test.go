package theme

import (
	"reflect"
	"testing"
)

func TestThemeLookupAcceptsCanonicalAndHistoricalIDs(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{name: Default, want: Default},
		{name: "mocha", want: "mocha"},
		{name: "catppuccin-mocha", want: "mocha"},
		{name: "frappe", want: "frappe"},
		{name: "catppuccin-frappe", want: "frappe"},
		{name: "history", want: "history"},
		{name: "terminal-native", want: "terminal-native"},
	}
	for _, test := range tests {
		got, ok := Lookup(test.name)
		if !ok {
			t.Fatalf("Lookup(%q) did not find a scheme", test.name)
		}
		if got.ID != test.want {
			t.Errorf("Lookup(%q).ID = %q, want %q", test.name, got.ID, test.want)
		}
		if palette := Get(test.name); !reflect.DeepEqual(palette, got.Palette) {
			t.Errorf("Get(%q) differs from Lookup(%q).Palette", test.name, test.name)
		}
	}

	if _, ok := Lookup("not-a-theme"); ok {
		t.Fatal("Lookup(not-a-theme) unexpectedly found a scheme")
	}
	if _, ok := Lookup("MOCHA"); ok {
		t.Fatal("Lookup(MOCHA) unexpectedly accepted a case-folded ID")
	}

	wantFallback := Get(Default)
	if got := Get("not-a-theme"); !reflect.DeepEqual(got, wantFallback) {
		t.Fatalf("Get(unknown) = %#v, want default palette %#v", got, wantFallback)
	}
}

func TestThemeNamesAndAcceptedNames(t *testing.T) {
	names := Names()
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if seen[name] {
			t.Fatalf("Names contains duplicate %q", name)
		}
		seen[name] = true
		if scheme, ok := Lookup(name); !ok || scheme.ID != name {
			t.Errorf("Names includes %q but Lookup does not return that canonical ID", name)
		}
	}

	accepted := AcceptedNames()
	acceptedSeen := make(map[string]bool, len(accepted))
	for _, name := range accepted {
		if acceptedSeen[name] {
			t.Fatalf("AcceptedNames contains duplicate %q", name)
		}
		acceptedSeen[name] = true
	}
	for _, name := range names {
		if !acceptedSeen[name] {
			t.Errorf("AcceptedNames omitted canonical ID %q", name)
		}
	}
	for _, alias := range []string{"catppuccin-mocha", "catppuccin-frappe"} {
		if !acceptedSeen[alias] {
			t.Errorf("AcceptedNames omitted historical alias %q", alias)
		}
	}
	if acceptedSeen["not-a-theme"] {
		t.Error("AcceptedNames included an unknown ID")
	}

	// The returned slices are caller-owned; changing one must not mutate the
	// package catalogue used by later lookups or completion.
	names[0] = "changed"
	accepted[0] = "changed"
	if Names()[0] == "changed" || AcceptedNames()[0] == "changed" {
		t.Fatal("theme name lists are not defensive copies")
	}
}

func TestEnabledColorPolicy(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")

	for _, test := range []struct {
		mode     string
		terminal bool
		want     bool
	}{
		{mode: "never", terminal: true, want: false},
		{mode: "never", terminal: false, want: false},
		{mode: "always", terminal: true, want: true},
		{mode: "always", terminal: false, want: true},
		{mode: "auto", terminal: true, want: true},
		{mode: "auto", terminal: false, want: false},
	} {
		if got := Enabled(test.mode, test.terminal); got != test.want {
			t.Errorf("Enabled(%q, terminal=%t) = %t, want %t", test.mode, test.terminal, got, test.want)
		}
	}

	t.Setenv("NO_COLOR", "1")
	if Enabled("auto", true) {
		t.Error("Enabled(auto, terminal=true) ignored NO_COLOR")
	}
	if !Enabled("always", false) {
		t.Error("Enabled(always, terminal=false) was disabled by NO_COLOR")
	}

	t.Setenv("NO_COLOR", "")
	for _, term := range []string{"dumb", "DUMB"} {
		t.Setenv("TERM", term)
		if Enabled("auto", true) {
			t.Errorf("Enabled(auto, terminal=true) enabled colors for TERM=%q", term)
		}
	}
}

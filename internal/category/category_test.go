package category

import "testing"

func TestNormalize(t *testing.T) {
	for _, test := range []struct {
		input, want string
	}{
		{".", "."},
		{"./", "."},
		{"work/", "work"},
		{"work/projects///", "work/projects"},
	} {
		got, err := Normalize(test.input)
		if err != nil || got != test.want {
			t.Fatalf("Normalize(%q) = %q, %v, want %q", test.input, got, err, test.want)
		}
	}
	for _, input := range []string{"", "/work", "../work", "work//projects", ".hidden", "work/.hidden", "work\\projects", "work\nprojects"} {
		if _, err := Normalize(input); err == nil {
			t.Fatalf("Normalize(%q) accepted unsafe category", input)
		}
	}
}

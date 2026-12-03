// Package category validates and canonicalizes notebook category paths.
package category

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

// Normalize returns the canonical slash-separated category. The repository
// root is represented by "." and a trailing slash is ignored.
func Normalize(value string) (string, error) {
	if value == "" || filepath.IsAbs(value) || strings.Contains(value, "\\") {
		return "", fmt.Errorf("invalid category %q", value)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("invalid category %q", value)
		}
	}
	value = strings.TrimRight(value, "/")
	if value == "" || value == "." {
		return ".", nil
	}
	parts := strings.Split(value, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return "", fmt.Errorf("invalid category %q", value)
		}
	}
	return strings.Join(parts, "/"), nil
}

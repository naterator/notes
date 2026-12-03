//go:build !plan9

package tui

import (
	"strings"
	"testing"
)

func TestTagRemovalPreviewUsesManagedRange(t *testing.T) {
	content := []byte("# Note\n\nTags: #red, prose\n\nBody\nTags: #red prose\n")
	got := tagRemovalPreview(content, []string{"red"})
	if !strings.Contains(got, "line 3 (managed: remove token)") {
		t.Fatalf("managed tag missing from preview: %q", got)
	}
	if !strings.Contains(got, "line 6 (prose: remove #)") {
		t.Fatalf("prose tag misclassified in preview: %q", got)
	}
}

//go:build !plan9

package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/naterator/notes/pkg/notebook"
)

// nbmBenchmarkNotes builds a synthetic notebook with varied metadata and
// bodies. Every title starts with "Synthetic" so a "synthetic" query is the
// metadata-only path (no body is folded), while the last note carries a
// body-only phrase at the very end so a body query scans every note.
func nbmBenchmarkNotes(count, bodySize int) []notebook.Note {
	line := "Representative synthetic body line for search benchmarks.\n"
	notes := make([]notebook.Note, count)
	for i := range count {
		body := strings.Repeat(line, bodySize/len(line)+1)[:bodySize]
		if i == count-1 {
			body += "\nrollback procedure\n"
		}
		notes[i] = notebook.Note{
			ID:         fmt.Sprintf("synthetic/note-%04d.md", i),
			Path:       fmt.Sprintf("/fixture/synthetic/note-%04d.md", i),
			Title:      fmt.Sprintf("Synthetic note %04d overview", i),
			Category:   "synthetic",
			Tags:       []string{"projects", "synthetic"},
			ModifiedAt: nbmDay(1 + i%27),
			Content:    []byte(body),
		}
	}
	return notes
}

// nbmBenchmarkRepeatedNotes builds notes whose bodies are one repeated
// character, an adversarial input for naive substring loops.
func nbmBenchmarkRepeatedNotes(count, bodySize int) []notebook.Note {
	body := []byte(strings.Repeat("a", bodySize))
	notes := make([]notebook.Note, count)
	for i := range count {
		notes[i] = notebook.Note{
			ID:         fmt.Sprintf("repeat/note-%04d.md", i),
			Path:       fmt.Sprintf("/fixture/repeat/note-%04d.md", i),
			Title:      fmt.Sprintf("Repeated note %04d", i),
			Tags:       []string{"projects"},
			ModifiedAt: nbmDay(1 + i%27),
			Content:    body,
		}
	}
	return notes
}

func BenchmarkNotebookMatcher(b *testing.B) {
	small := nbmBenchmarkNotes(25, 2<<10)
	large := nbmBenchmarkNotes(1000, 4<<10)
	queries := []struct {
		name         string
		query, order string
	}{
		{"empty", "", notebookOrderBest},
		// title-prefix matches every title and finds "synthetic" on the first
		// body line, so the bounded metadata excerpt exits early.
		{"title-prefix", "synthetic", notebookOrderBest},
		// metadata-no-excerpt matches every title but no content line, so each
		// metadata hit scans the full 4 KiB excerpt prefix and keeps the path.
		{"metadata-no-excerpt", "overview", notebookOrderBest},
		{"body-only", `"rollback procedure"`, notebookOrderBest},
		{"no-match", `"nonexistent phrase"`, notebookOrderBest},
		{"all-results-title-sort", "synthetic", notebookOrderTitle},
		{"all-results-modified-sort", "synthetic", notebookOrderModified},
	}
	for _, group := range []struct {
		name  string
		notes []notebook.Note
	}{
		{"small", small},
		{"large", large},
	} {
		for _, tc := range queries {
			b.Run(group.name+"/"+tc.name, func(b *testing.B) {
				ctx := context.Background()
				matches, total, err := matchNotebook(ctx, group.notes, allGroupKey, tc.query, tc.order)
				if err != nil {
					b.Fatal(err)
				}
				b.ReportAllocs()
				b.ReportMetric(float64(len(matches)), "matches")
				b.ReportMetric(float64(total), "total")
				for b.Loop() {
					if _, _, err := matchNotebook(ctx, group.notes, allGroupKey, tc.query, tc.order); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func BenchmarkNotebookMatcherAdversarialBody(b *testing.B) {
	const notes, bodySize = 16, 64 << 10
	snapshot := nbmBenchmarkRepeatedNotes(notes, bodySize)
	query := strings.Repeat("a", 1024) + "b"
	ctx := context.Background()
	matches, total, err := matchNotebook(ctx, snapshot, allGroupKey, query, notebookOrderBest)
	if err != nil || total != notes || len(matches) != 0 {
		b.Fatalf("adversarial fixture: matches=%d total=%d err=%v", len(matches), total, err)
	}
	b.SetBytes(notes * bodySize)
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := matchNotebook(ctx, snapshot, allGroupKey, query, notebookOrderBest); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNotebookMatcherTerms(b *testing.B) {
	for _, tc := range []struct {
		name  string
		query string
	}{
		{"empty", ""},
		{"words", "release migration"},
		{"mixed-and-unclosed", `release "rollback procedure" "desktop app`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = notebookTerms(tc.query)
			}
		})
	}
}

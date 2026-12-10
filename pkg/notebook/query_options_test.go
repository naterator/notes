package notebook

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestQueryRejectsInvalidSortAndLimit(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(root, nil, 0600); err != nil {
		t.Fatal(err)
	}
	store := New(root, t.TempDir())
	for _, tc := range []struct {
		name  string
		query Query
	}{
		{"unknown sort", Query{Sort: "unknown"}},
		{"negative limit", Query{Limit: -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := FilterNotes(ctx, []Note{{ID: "a.md"}}, tc.query); !errors.Is(err, ErrInvalidInput) {
				t.Errorf("FilterNotes: expected invalid input, got %v", err)
			}
			if _, err := store.Query(ctx, tc.query); !errors.Is(err, ErrInvalidInput) {
				t.Errorf("Store.Query: expected invalid input before scanning, got %v", err)
			}
		})
	}
}

func TestQueryDefaultSortAndLimit(t *testing.T) {
	notes := []Note{{ID: "b.md"}, {ID: "a.md"}}
	for _, q := range []Query{{}, {Sort: "path"}} {
		got, err := FilterNotes(context.Background(), notes, q)
		if err != nil || len(got) != 2 || got[0].ID != "a.md" || got[1].ID != "b.md" {
			t.Fatalf("FilterNotes sort %q: got %v, error %v", q.Sort, got, err)
		}
	}
}

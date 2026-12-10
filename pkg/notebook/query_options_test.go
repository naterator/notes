package notebook

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

func TestQueryCaseInsensitiveTitleSort(t *testing.T) {
	notes := []Note{
		{ID: "z.md", Title: "Éclair"},
		{ID: "b.md", Title: "Zebra"},
		{ID: "c.md", Title: "éclair"},
		{ID: "a.md", Title: "apple"},
	}
	for _, test := range []struct {
		query Query
		want  []string
	}{
		{Query{Sort: "title"}, []string{"b.md", "a.md", "z.md", "c.md"}},
		{Query{Sort: "title-ignore-case"}, []string{"a.md", "b.md", "c.md", "z.md"}},
		{Query{Sort: "title-ignore-case", Reverse: true, Limit: 2}, []string{"z.md", "c.md"}},
	} {
		results, err := FilterNotes(t.Context(), notes, test.query)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(results))
		for _, n := range results {
			ids = append(ids, n.ID)
		}
		if !slices.Equal(ids, test.want) {
			t.Errorf("query %+v = %v, want %v", test.query, ids, test.want)
		}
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

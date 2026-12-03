package notebook

import (
	"context"
	"testing"
)

func TestCategoryRootAndTrailingSlashPolicy(t *testing.T) {
	s := New(t.TempDir(), t.TempDir())
	root, err := s.Create(context.Background(), NewOptions{Title: "Root", Category: ".", Path: "root.md"})
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.Create(context.Background(), NewOptions{Title: "Work", Category: "work/", Path: "work/work.md"})
	if err != nil {
		t.Fatal(err)
	}
	if root.Category != "." || work.Category != "work" {
		t.Fatalf("categories = %q, %q", root.Category, work.Category)
	}
	got, err := s.Query(context.Background(), Query{Category: "."})
	if err != nil || len(got) != 1 || got[0].ID != root.ID {
		t.Fatalf("root query = %#v, %v", got, err)
	}
	got, err = s.Query(context.Background(), Query{Category: "work/"})
	if err != nil || len(got) != 1 || got[0].ID != work.ID {
		t.Fatalf("trailing slash query = %#v, %v", got, err)
	}
	if _, err = s.Query(context.Background(), Query{Category: "../work"}); err == nil {
		t.Fatal("unsafe category query accepted")
	}
}

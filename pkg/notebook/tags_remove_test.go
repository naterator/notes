package notebook

import (
	"bytes"
	"testing"
)

func TestRemoveTagsManagedLinePreservesProseAndPunctuation(t *testing.T) {
	input := []byte("# Note\r\n\r\nTags: #red, #blue and red\r\nBody #red and #blue\r\n")
	want := []byte("# Note\r\n\r\nTags: , #blue and red\r\nBody red and #blue\r\n")
	got, err := RemoveTags(input, []string{"red"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("RemoveTags = %q, want %q", got, want)
	}
}

func TestRemoveTagsDropsEmptyManagedLine(t *testing.T) {
	input := []byte("# Note\r\n\r\nTags: #red\r\n\r\nBody\r\n")
	want := []byte("# Note\r\n\r\nBody\r\n")
	got, err := RemoveTags(input, []string{"red"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("RemoveTags = %q, want %q", got, want)
	}
}

func TestRemoveTagsAbsentIsNoOpForEmptyManagedLine(t *testing.T) {
	input := []byte("# Note\n\nTags:\n\nBody\n")
	got, err := RemoveTags(input, []string{"red"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("RemoveTags changed absent tag: got %q, want %q", got, input)
	}
}

func TestRemoveTagsPreservesUnterminatedManagedLine(t *testing.T) {
	input := []byte("# Note\n\nTags: #red #blue")
	want := []byte("# Note\n\nTags: #blue")
	got, err := RemoveTags(input, []string{"red"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("RemoveTags = %q, want %q", got, want)
	}
}

func TestReplaceTagsUsesManagedSpans(t *testing.T) {
	input := []byte("# Note\n\nTags: #red, #blue and red\nInline #red\n")
	want := []byte("# Note\n\nTags: , #blue and red\nInline red\n")
	got, removed, err := ReplaceTags(input, []string{"blue"})
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0] != "red" {
		t.Fatalf("removed = %q, want [red]", removed)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("ReplaceTags = %q, want %q", got, want)
	}
}

//go:build !plan9

package tui

import "testing"

func TestDeferredMarkdownDropsStaleCompileAndKeepsLatestRevision(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.deferMarkdown = true
	e := m.Editor
	e.replaceText("# Previous\n\n**old**\n", 0)
	old := m.queueMarkdownCompile()
	if old == nil {
		t.Fatal("initial preview was not queued")
	}
	e.replaceText("# Current\n\n**fresh**\n", 0)
	if other := m.queueMarkdownCompile(); other != nil {
		t.Fatal("running preview did not coalesce another edit")
	}
	m.View()
	if e.markdown != nil {
		t.Fatal("View compiled Markdown synchronously")
	}
	_, latest := m.Update(old())
	if latest == nil || e.markdown != nil {
		t.Fatal("stale preview was installed or the latest revision was not queued")
	}
	m.Update(latest())
	if e.markdown == nil || e.markdown.revision != e.rev || e.markdown.source != "# Current\n\n**fresh**\n" {
		t.Fatalf("latest preview = %+v", e.markdown)
	}
}

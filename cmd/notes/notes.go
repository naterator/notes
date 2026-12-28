package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
	categorypath "github.com/naterator/notes/internal/category"
	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/internal/theme"
	"github.com/naterator/notes/internal/tui"
	notebook "github.com/naterator/notes/pkg/notebook"
	"github.com/spf13/cobra"
)

func (a *App) notesCommands() {
	a.newCommand()
	a.showCommand()
	a.listCommand(false)
	a.listCommand(true)
	a.tagsCommand()
	a.editCommand()
	a.deleteCommand()
	a.moveCommand()
	a.categoriesCommand()
	a.journalCommand()
}

// rejectEmptyFlag rejects an explicitly supplied empty value for a flag whose
// omitted form selects a default. Scripts that expand an unset variable often
// pass --flag= and must not silently widen a search or fall back to a default.
func rejectEmptyFlag(cmd *cobra.Command, name string) error {
	flag := cmd.Flags().Lookup(name)
	if flag == nil || !flag.Changed {
		return nil
	}
	if flag.Value.String() == "" {
		return usage("--%s cannot be empty", name)
	}
	return nil
}

func rejectEmptyFlags(cmd *cobra.Command, names ...string) error {
	for _, name := range names {
		if err := rejectEmptyFlag(cmd, name); err != nil {
			return err
		}
	}
	return nil
}

// finishWrite prints a completed write's path and still runs its automatic
// sync when the output write fails, for example because a downstream reader
// closed the pipe. A sync failure takes precedence so the process can exit 3.
func (a *App) finishWrite(ctx context.Context, c config.Config, s *notebook.Store, id, value string, syncNow bool) error {
	printErr := a.printValue(value)
	if !syncNow {
		return printErr
	}
	if syncErr := a.maybeSync(ctx, c, s, id); syncErr != nil {
		return syncErr
	}
	return printErr
}

func (a *App) newCommand() {
	var category, path, template string
	var tags []string
	var fromStdin bool
	cmd := &cobra.Command{Use: "new TITLE", Short: "Create one Markdown note", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if e := rejectEmptyFlags(cmd, "category", "path", "template"); e != nil {
			return e
		}
		c, s, e := a.store()
		if e != nil {
			return e
		}
		if category == "" {
			category = c.DefaultCategory
		}
		opts := notebook.NewOptions{Title: args[0], Category: category, Path: path, Template: template, Tags: tags}
		if err := s.ValidateNewOptions(opts); err != nil {
			return err
		}
		if err := a.checkGitStore(cmd.Context(), c, s); err != nil {
			return err
		}
		if fromStdin {
			opts.Stdin, e = io.ReadAll(a.In)
			if e != nil {
				return e
			}
		}
		n, e := s.Create(cmd.Context(), opts)
		if e != nil {
			return e
		}
		return a.finishWrite(cmd.Context(), c, s, n.ID, n.Path, true)
	}}
	cmd.Flags().StringVar(&category, "category", "", "category directory")
	cmd.Flags().StringVar(&path, "path", "", "exact relative .md path")
	cmd.Flags().StringArrayVar(&tags, "tag", nil, "tag to add (repeatable)")
	cmd.Flags().StringVar(&template, "template", "", "body template file")
	cmd.Flags().BoolVar(&fromStdin, "stdin", false, "append stdin to note")
	_ = cmd.RegisterFlagCompletionFunc("category", a.categoryCompletion)
	_ = cmd.RegisterFlagCompletionFunc("tag", a.tagCompletion)
	a.Root.AddCommand(cmd)
}
func (a *App) showCommand() {
	cmd := &cobra.Command{Use: "show NOTE", Short: "Print exact Markdown source", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		_, s, e := a.store()
		if e != nil {
			return e
		}
		n, e := s.Read(cmd.Context(), args[0])
		if e != nil {
			return e
		}
		_, e = a.Out.Write(n.Content)
		return e
	}}
	cmd.ValidArgsFunction = a.noteCompletion
	a.Root.AddCommand(cmd)
}

type queryFlags struct {
	notebook.Query
	Relative, Print0, JSON, Long, Matches, CaseSensitive, Regex bool
}

func addQueryFlags(cmd *cobra.Command, f *queryFlags, find bool) {
	cmd.Flags().StringArrayVar(&f.Tags, "tag", nil, "require tag (repeatable)")
	cmd.Flags().StringVar(&f.TagPrefix, "tag-prefix", "", "require a tag or any descendant of it")
	cmd.Flags().BoolVar(&f.Untagged, "untagged", false, "show only notes without tags")
	cmd.Flags().StringVar(&f.Category, "category", "", "category and descendants")
	sortUsage := "path, modified (oldest first), title, title-ignore-case, or category"
	if !find {
		sortUsage = "path (previous order), modified (oldest first), title, title-ignore-case, or category"
	}
	cmd.Flags().StringVar(&f.Sort, "sort", "path", sortUsage)
	cmd.Flags().BoolVar(&f.Reverse, "reverse", false, "reverse sort")
	if !find {
		// The underlying default remains path so explicit --reverse keeps its
		// old meaning and validation stays strict. Clearing DefValue only stops
		// pflag's generated help from claiming that bare list defaults to path;
		// Long explains the newest-first default and the path migration.
		cmd.Flags().Lookup("sort").DefValue = ""
	}
	cmd.Flags().IntVar(&f.Limit, "limit", 0, "maximum notes (0 means all)")
	cmd.Flags().BoolVar(&f.Relative, "relative", false, "print repository-relative paths")
	cmd.Flags().BoolVar(&f.Print0, "print0", false, "NUL-delimit path records")
	cmd.Flags().BoolVar(&f.JSON, "json", false, "print JSON")
	cmd.Flags().BoolVar(&f.Long, "long", false, "print human-readable summaries")
	if find {
		cmd.Flags().BoolVar(&f.Matches, "matches", false, "print every matching source line; title-only matches print no lines")
		cmd.Flags().BoolVar(&f.CaseSensitive, "case-sensitive", false, "case-sensitive search")
		cmd.Flags().BoolVar(&f.Regex, "regex", false, "treat query as Go regexp")
	}
}
func (f *queryFlags) validate(cmd *cobra.Command) error {
	if err := rejectEmptyFlags(cmd, "tag-prefix", "category"); err != nil {
		return err
	}
	if f.Category != "" {
		if _, err := categorypath.Normalize(f.Category); err != nil {
			return UsageError{err}
		}
	}
	if err := notebook.ValidateTags(f.Tags); err != nil {
		return UsageError{err}
	}
	if f.TagPrefix != "" {
		if err := notebook.ValidateTags([]string{f.TagPrefix}); err != nil {
			return UsageError{err}
		}
	}
	if f.Untagged && (len(f.Tags) != 0 || f.TagPrefix != "") {
		return usage("--untagged conflicts with --tag and --tag-prefix")
	}
	if f.Limit < 0 {
		return usage("--limit cannot be negative")
	}
	if f.Sort != "path" && f.Sort != "modified" && f.Sort != "title" && f.Sort != "title-ignore-case" && f.Sort != "category" {
		return usage("invalid --sort %q", f.Sort)
	}
	modes := 0
	for _, v := range []bool{f.JSON, f.Long, f.Matches} {
		if v {
			modes++
		}
	}
	if modes > 1 || f.Print0 && modes > 0 {
		return usage("output modes --json, --long, --matches, and --print0 conflict")
	}
	return nil
}

func (a *App) completionNotes(cmd *cobra.Command) []notebook.Note {
	_, store, err := a.store()
	if err != nil {
		return nil
	}
	notes, err := store.List(cmd.Context())
	if err != nil {
		return notes
	}
	return notes
}

// safeCompletionCandidate reports whether a value can round-trip as one shell
// completion record. Cobra separates the candidate from its description with a
// tab, ends records with a newline, and trims surrounding whitespace from each
// record, so controls, line separators, and leading or trailing whitespace
// cannot be represented. Cobra also interprets values starting with its active
// help marker as messages. Omit those values rather than emitting a truncated
// or reinterpreted candidate that names a different path.
func safeCompletionCandidate(value string) bool {
	return value != "" &&
		value == strings.TrimSpace(value) &&
		termtext.Line(value) == value &&
		!strings.HasPrefix(value, "_activeHelp_ ")
}

func (a *App) noteCompletion(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	notes := a.completionNotes(cmd)
	items := make([]string, 0, len(notes))
	for _, note := range notes {
		if !safeCompletionCandidate(note.ID) {
			continue
		}
		items = append(items, note.ID+"\t"+termtext.Line(note.Title))
	}
	sort.Strings(items)
	return items, cobra.ShellCompDirectiveNoFileComp
}

func (a *App) tagCompletion(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	counts := notebook.TagCounts(a.completionNotes(cmd))
	items := make([]string, 0, len(counts))
	for tag, count := range counts {
		if !safeCompletionCandidate(tag) {
			continue
		}
		items = append(items, fmt.Sprintf("%s\t%d notes", tag, count))
	}
	sort.Strings(items)
	return items, cobra.ShellCompDirectiveNoFileComp
}

func (a *App) categoryCompletion(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	seen := make(map[string]bool)
	for _, note := range a.completionNotes(cmd) {
		if note.Category != "" {
			seen[note.Category] = true
		}
	}
	items := make([]string, 0, len(seen))
	for category := range seen {
		if safeCompletionCandidate(category) {
			items = append(items, category)
		}
	}
	sort.Strings(items)
	return items, cobra.ShellCompDirectiveNoFileComp
}

func (a *App) noteAndTagCompletion(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 0 {
		return a.noteCompletion(cmd, args, prefix)
	}
	return a.tagCompletion(cmd, args, prefix)
}

func registerQueryCompletions(a *App, cmd *cobra.Command) {
	_ = cmd.RegisterFlagCompletionFunc("tag", a.tagCompletion)
	_ = cmd.RegisterFlagCompletionFunc("tag-prefix", a.tagCompletion)
	_ = cmd.RegisterFlagCompletionFunc("category", a.categoryCompletion)
	_ = cmd.RegisterFlagCompletionFunc("sort", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return []string{"path", "modified", "title", "title-ignore-case", "category"}, cobra.ShellCompDirectiveNoFileComp
	})
}

func findMatcher(query string, regex, caseSensitive bool) (*regexp.Regexp, error) {
	if !regex {
		query = regexp.QuoteMeta(query)
	}
	if !caseSensitive {
		query = "(?i)" + query
	}
	return regexp.Compile(query)
}

// matchesNoteLines reports whether a note belongs in a --matches search:
// either the matcher matches one of its real source lines or it matches the
// title. Title-only matches still count toward --limit and print no lines.
func matchesNoteLines(n notebook.Note, matcher *regexp.Regexp) bool {
	return matcher.MatchString(n.Title) || notebook.HasMatchingLine(n.Content, matcher)
}

func reportScanWarning(err error, out io.Writer) bool {
	var scanErr *notebook.ScanError
	if !errors.As(err, &scanErr) {
		return false
	}
	for _, issue := range scanErr.Issues {
		_, _ = fmt.Fprintf(out, "warning: %s\n", termtext.Line(issue.Error()))
	}
	return true
}
func (a *App) outputNotes(c config.Config, notes []notebook.Note, f queryFlags, matcher *regexp.Regexp, compactList bool) error {
	if f.JSON {
		records := make([]map[string]any, 0, len(notes))
		for _, n := range notes {
			p := n.Path
			if f.Relative {
				p = n.ID
			}
			records = append(records, map[string]any{"id": n.ID, "path": p, "title": n.Title, "category": n.Category, "tags": n.Tags, "modified_at": n.ModifiedAt.Format(time.RFC3339)})
		}
		return json.NewEncoder(a.Out).Encode(records)
	}
	if !f.Print0 {
		if compactList && termtext.Line(c.Repo) != c.Repo {
			return usage("repository path contains control characters; use --print0 or --json")
		}
		for _, n := range notes {
			p := n.Path
			if f.Relative || compactList {
				p = n.ID
			}
			if termtext.Line(p) != p {
				return usage("path contains control characters; use --print0 or --json")
			}
		}
	}
	if compactList {
		if _, e := fmt.Fprintf(a.Out, "base: %s/\n", strings.TrimRight(c.Repo, "/")); e != nil {
			return e
		}
	}
	if f.Long && !f.Matches && !f.Print0 && len(notes) > 0 && c.Theme == theme.Default {
		c.Theme = theme.ResolveDefaultID(c.Theme, a.terminalDark())
	}
	for _, n := range notes {
		p := n.Path
		if f.Relative || compactList {
			p = n.ID
		}
		if f.Matches {
			for _, line := range notebook.MatchingLines(n.Content, matcher) {
				if _, e := fmt.Fprintf(a.Out, "%s:%d:%s\n", p, line.Number, termtext.Line(string(line.Text))); e != nil {
					return e
				}
			}
			continue
		}
		if f.Long {
			if _, e := fmt.Fprintf(a.Out, "%s\t%s\t%s\t%s\n", p, humanColor(a.Out, c, "accent", termtext.Line(n.Title)), humanColor(a.Out, c, "muted", strings.Join(n.Tags, ",")), n.ModifiedAt.Format(time.RFC3339)); e != nil {
				return e
			}
			continue
		}
		end := "\n"
		if f.Print0 {
			end = "\x00"
		}
		if _, e := io.WriteString(a.Out, p+end); e != nil {
			return e
		}
	}
	return nil
}

// applyListSortDefault makes bare list newest first without changing explicit
// sort flags. The underlying sort and reverse defaults stay path and false, so
// passing either flag keeps the old explicit behavior, including --reverse
// alone and --reverse=false alone.
func applyListSortDefault(cmd *cobra.Command, query *notebook.Query, find bool) {
	if find || cmd.Flags().Changed("sort") || cmd.Flags().Changed("reverse") {
		return
	}
	query.Sort = "modified"
	query.Reverse = true
}

func (a *App) listCommand(find bool) {
	f := &queryFlags{}
	var note string
	name := "list"
	short := "List Markdown notes"
	long := ""
	if find {
		name = "find QUERY"
		short = "Find Markdown notes"
	} else {
		long = "List Markdown notes, newest first by default.\n\nWith neither --sort nor --reverse, list is equivalent to --sort modified --reverse. Passing either flag keeps the old explicit behavior: --reverse alone reverses path order, and --reverse=false alone sorts by path. Scripts that depend on the previous ascending path order should pass --sort path."
	}
	cmd := &cobra.Command{Use: name, Short: short, Long: long, RunE: func(cmd *cobra.Command, args []string) error {
		if find && len(args) != 1 {
			return usage("find requires one nonempty query")
		}
		if !find && len(args) != 0 {
			return usage("list takes no arguments")
		}
		if e := rejectEmptyFlag(cmd, "note"); e != nil {
			return e
		}
		if e := f.validate(cmd); e != nil {
			return e
		}
		var matcher *regexp.Regexp
		var e error
		if find {
			if args[0] == "" {
				return usage("empty search query")
			}
			matcher, e = findMatcher(args[0], f.Regex, f.CaseSensitive)
			if e != nil {
				return usage("invalid regex: %v", e)
			}
		}
		c, s, e := a.store()
		if e != nil {
			return e
		}
		query := f.Query
		applyListSortDefault(cmd, &query, find)
		query.Matcher = matcher
		// --matches selects notes by their real source lines (or title)
		// instead of the whole note, so run the remaining filters and sort
		// first, then filter by line and apply the note limit.
		if find && f.Matches {
			query.Matcher = nil
			query.Limit = 0
		}
		var notes []notebook.Note
		if note == "" {
			notes, e = s.Query(cmd.Context(), query)
		} else {
			n, err := s.Read(cmd.Context(), note)
			if err != nil {
				return err
			}
			notes, e = notebook.FilterNotes(cmd.Context(), []notebook.Note{n}, query)
		}
		if e != nil {
			if !reportScanWarning(e, a.Err) {
				return e
			}
		}
		if find && f.Matches {
			matched := notes[:0]
			for _, n := range notes {
				if err := cmd.Context().Err(); err != nil {
					return err
				}
				if f.Limit > 0 && len(matched) >= f.Limit {
					break
				}
				if matchesNoteLines(n, matcher) {
					matched = append(matched, n)
				}
			}
			notes = matched
		}
		out, fileOutput := a.Out.(*os.File)
		compactList := !find && fileOutput && term.IsTerminal(out.Fd()) && !f.Relative && !f.Print0 && !f.JSON && !f.Long
		return a.outputNotes(c, notes, *f, matcher, compactList)
	}}
	if find {
		cmd.Flags().StringVar(&note, "note", "", "search only this note ID or path")
		_ = cmd.RegisterFlagCompletionFunc("note", a.noteCompletion)
	} else {
		cmd.Aliases = []string{"ls"}
	}
	addQueryFlags(cmd, f, find)
	registerQueryCompletions(a, cmd)
	a.Root.AddCommand(cmd)
}
func (a *App) tagsCommand() {
	var note, category string
	var counts, asJSON, tree bool
	cmd := &cobra.Command{Use: "tags", Short: "List and edit note tags", RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return unknownSubcommand(cmd, args)
		}
		if e := rejectEmptyFlags(cmd, "note", "category"); e != nil {
			return e
		}
		if category != "" {
			if _, err := categorypath.Normalize(category); err != nil {
				return UsageError{err}
			}
		}
		_, s, e := a.store()
		if e != nil {
			return e
		}
		var notes []notebook.Note
		if note != "" {
			n, e := s.Read(cmd.Context(), note)
			if e != nil {
				return e
			}
			notes = []notebook.Note{n}
		} else {
			notes, e = s.List(cmd.Context())
			if e != nil {
				if !reportScanWarning(e, a.Err) {
					return e
				}
			}
		}
		if category != "" {
			notes, e = notebook.FilterNotes(cmd.Context(), notes, notebook.Query{Category: category})
			if e != nil {
				return e
			}
		}
		m := notebook.TagCounts(notes)
		if tree {
			m, _ = notebook.TagTree(notes)
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if asJSON {
			return json.NewEncoder(a.Out).Encode(m)
		}
		for _, k := range keys {
			if counts {
				_, e = fmt.Fprintf(a.Out, "#%s\t%d\n", k, m[k])
			} else {
				_, e = fmt.Fprintln(a.Out, "#"+k)
			}
			if e != nil {
				return e
			}
		}
		return nil
	}}
	cmd.Flags().StringVar(&note, "note", "", "tags in one note")
	cmd.Flags().StringVar(&category, "category", "", "category and descendants")
	cmd.Flags().BoolVar(&counts, "counts", false, "show note counts")
	cmd.Flags().BoolVar(&tree, "tree", false, "include parent tags and their descendant counts")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON counts")
	for _, remove := range []bool{false, true} {
		name := "add"
		if remove {
			name = "remove"
		}
		short := "Add tags to one note"
		if remove {
			short = "Remove tags from one note"
		}
		child := &cobra.Command{Use: name + " NOTE TAG...", Short: short, Args: cobra.MinimumNArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
			if err := notebook.ValidateTags(args[1:]); err != nil {
				return UsageError{err}
			}
			c, s, e := a.gitStore(cmd.Context())
			if e != nil {
				return e
			}
			changed, e := s.TagsEdit(cmd.Context(), args[0], args[1:], remove)
			if e != nil {
				return e
			}
			if !changed {
				return nil
			}
			return a.maybeSync(cmd.Context(), c, s, args[0])
		}}
		child.ValidArgsFunction = a.noteAndTagCompletion
		cmd.AddCommand(child)
	}
	var yes bool
	set := &cobra.Command{Use: "set NOTE [TAG...]", Short: "Replace all tags on one note", Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if err := notebook.ValidateTags(args[1:]); err != nil {
			return UsageError{err}
		}
		c, s, err := a.gitStore(cmd.Context())
		if err != nil {
			return err
		}
		n, err := s.Read(cmd.Context(), args[0])
		if err != nil {
			return err
		}
		body, removed, err := notebook.ReplaceTags(n.Content, args[1:])
		if err != nil {
			return err
		}
		if len(removed) > 0 && !yes {
			return usage("removing tags (including inline tags) requires --yes: %s", strings.Join(removed, ", "))
		}
		if bytes.Equal(n.Content, body) {
			return nil
		}
		if err = s.Save(cmd.Context(), n.ID, n.Revision(), body); err != nil {
			return err
		}
		return a.maybeSync(cmd.Context(), c, s, n.ID)
	}}
	set.Flags().BoolVar(&yes, "yes", false, "confirm removal of omitted tags, including inline tags")
	set.ValidArgsFunction = a.noteAndTagCompletion
	cmd.AddCommand(set)
	_ = cmd.RegisterFlagCompletionFunc("note", a.noteCompletion)
	_ = cmd.RegisterFlagCompletionFunc("category", a.categoryCompletion)
	a.Root.AddCommand(cmd)
}
func (a *App) editCommand() {
	var fromStdin bool
	cmd := &cobra.Command{Use: "edit NOTE", Args: cobra.ExactArgs(1), Short: "Open a note in an editor or replace it from stdin", RunE: func(cmd *cobra.Command, args []string) error {
		c, s, e := a.gitStore(cmd.Context())
		if e != nil {
			return e
		}
		n, e := s.Read(cmd.Context(), args[0])
		if e != nil {
			return e
		}
		if fromStdin {
			body, err := io.ReadAll(a.In)
			if err != nil {
				return err
			}
			if err = s.Save(cmd.Context(), n.ID, n.Revision(), body); err != nil {
				return err
			}
			if bytes.Equal(body, n.Content) {
				return nil
			}
			return a.maybeSync(cmd.Context(), c, s, n.ID)
		}
		if _, e = resolveEditor(c); errors.Is(e, errNoEditor) {
			return tui.Run(cmd.Context(), c, s, n.ID, a.In, a.Out)
		} else if e != nil {
			return e
		}
		if e = a.launchEditor(cmd.Context(), c, n.Path); e != nil {
			return e
		}
		after, e := s.Read(cmd.Context(), n.ID)
		if e != nil {
			return e
		}
		if !bytes.Equal(after.Content, n.Content) {
			return a.maybeSync(cmd.Context(), c, s, n.ID)
		}
		return nil
	}}
	cmd.Flags().BoolVar(&fromStdin, "stdin", false, "replace the entire note with exact Markdown from stdin")
	cmd.ValidArgsFunction = a.noteCompletion
	a.Root.AddCommand(cmd)
}
func (a *App) deleteCommand() {
	var yes bool
	cmd := &cobra.Command{Use: "delete NOTE", Aliases: []string{"rm"}, Args: cobra.ExactArgs(1), Short: "Delete one note", RunE: func(cmd *cobra.Command, args []string) error {
		c, s, e := a.gitStore(cmd.Context())
		if e != nil {
			return e
		}
		n, e := s.Read(cmd.Context(), args[0])
		if e != nil {
			return e
		}
		if !yes {
			input, ok := a.In.(*os.File)
			if !ok {
				return usage("delete in a pipeline requires --yes")
			}
			output, outputOK := a.Err.(*os.File)
			if !outputOK || !term.IsTerminal(input.Fd()) || !term.IsTerminal(output.Fd()) {
				return usage("delete in a pipeline requires --yes")
			}
			fmt.Fprintf(a.Err, "Delete %s? [y/N] ", termtext.Line(n.ID))
			confirmed, err := confirmDeletion(a.In)
			if err != nil {
				return err
			}
			if !confirmed {
				return nil
			}
		}
		if e = a.deleteCapturedNote(cmd.Context(), s, n); e != nil {
			return e
		}
		return a.maybeSync(cmd.Context(), c, s, n.ID)
	}}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm deletion")
	cmd.ValidArgsFunction = a.noteCompletion
	a.Root.AddCommand(cmd)
}

// deleteCapturedNote prepares verified exact-byte recovery copies for the
// revision read before confirmation, deletes only if the note is unchanged,
// and reports the recovery folder on stderr without writing to stdout.
func (a *App) deleteCapturedNote(ctx context.Context, s *notebook.Store, note notebook.Note) error {
	plan, err := s.PrepareDeleteIfUnchanged(ctx, []notebook.DeleteRequest{{ID: note.ID, Revision: note.Revision()}})
	if err != nil {
		return err
	}
	result := s.DeletePrepared(ctx, plan)
	if plan.Recovery.Directory != "" {
		_, _ = fmt.Fprintf(a.Err, "Recovery folder: %s\n", termtext.Line(plan.Recovery.Directory))
	}
	return deleteResultError(note.ID, result)
}

func deleteResultError(id string, result notebook.BatchResult) error {
	for _, item := range result.Items {
		if item.ID != "" && item.ID != id {
			continue
		}
		if item.Err != nil {
			return item.Err
		}
		if item.Status == notebook.BatchCompleted {
			return nil
		}
		return fmt.Errorf("delete %s did not complete: %s", id, item.Status)
	}
	return fmt.Errorf("delete %s did not complete", id)
}

// confirmDeletion requires a complete input line. In particular, a partial
// affirmative followed by EOF must not be mistaken for confirmation. A
// non-EOF read error is returned so the caller can report the failed prompt;
// neither case authorizes a destructive operation.
func confirmDeletion(in io.Reader) (bool, error) {
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil {
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

func (a *App) moveCommand() {
	cmd := &cobra.Command{Use: "move NOTE DESTINATION", Aliases: []string{"mv"}, Args: cobra.ExactArgs(2), Short: "Move a note", RunE: func(cmd *cobra.Command, args []string) error {
		c, s, e := a.gitStore(cmd.Context())
		if e != nil {
			return e
		}
		n, e := s.Move(cmd.Context(), args[0], args[1])
		if e != nil {
			return e
		}
		return a.finishWrite(cmd.Context(), c, s, n.ID, n.Path, true)
	}}
	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 0 {
			return a.noteCompletion(cmd, args, prefix)
		}
		return nil, cobra.ShellCompDirectiveDefault
	}
	a.Root.AddCommand(cmd)
}
func (a *App) categoriesCommand() {
	a.Root.AddCommand(&cobra.Command{Use: "categories", Aliases: []string{"cats"}, Args: cobra.NoArgs, Short: "List note-containing categories", RunE: func(cmd *cobra.Command, args []string) error {
		_, s, e := a.store()
		if e != nil {
			return e
		}
		notes, e := s.List(cmd.Context())
		if e != nil {
			if !reportScanWarning(e, a.Err) {
				return e
			}
		}
		seen := map[string]bool{}
		for _, n := range notes {
			seen[n.Category] = true
		}
		keys := make([]string, 0, len(seen))
		for k := range seen {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if termtext.Line(k) != k {
				return usage("category contains control characters; use notes list --json to inspect it")
			}
		}
		for _, k := range keys {
			if _, e = fmt.Fprintln(a.Out, k); e != nil {
				return e
			}
		}
		return nil
	}})
}
func (a *App) journalCommand() {
	var date, section string
	var fromStdin bool
	var tags []string
	cmd := &cobra.Command{Use: "journal", Short: "Open or create a journal note and print its path", RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return unknownSubcommand(cmd, args)
		}
		if e := rejectEmptyFlag(cmd, "date"); e != nil {
			return e
		}
		if date != "" && notebook.JournalID(date) == "" {
			return usage("invalid date %q", date)
		}
		c, s, e := a.gitStore(cmd.Context())
		if e != nil {
			return e
		}
		now := time.Now()
		day, _, e := notebook.JournalDate(date, c.Journal.Timezone, now)
		if e != nil {
			return usage("%v", e)
		}
		id := notebook.JournalID(day)
		_, oldErr := s.Read(cmd.Context(), id)
		n, e := s.EnsureJournal(cmd.Context(), date, c.Journal.Timezone, now)
		if e != nil {
			return e
		}
		return a.finishWrite(cmd.Context(), c, s, n.ID, n.Path, oldErr != nil)
	}}
	cmd.PersistentFlags().StringVar(&date, "date", "", "journal date YYYY-MM-DD")
	_ = cmd.RegisterFlagCompletionFunc("date", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return nil, cobra.ShellCompDirectiveNoFileComp
	})
	add := &cobra.Command{Use: "add [TEXT]", Short: "Append one journal entry", RunE: func(cmd *cobra.Command, args []string) error {
		if e := rejectEmptyFlags(cmd, "date", "section"); e != nil {
			return e
		}
		if len(args) > 1 || fromStdin && len(args) > 0 {
			return usage("journal add accepts TEXT or --stdin")
		}
		if section != "" && section != "activities" && section != "actions" && section != "notes" {
			return usage("invalid journal section %q", section)
		}
		if err := notebook.ValidateTags(tags); err != nil {
			return UsageError{err}
		}
		if !fromStdin && len(args) == 0 {
			return usage("journal add requires TEXT or --stdin")
		}
		if date != "" && notebook.JournalID(date) == "" {
			return usage("invalid date %q", date)
		}
		c, s, e := a.gitStore(cmd.Context())
		if e != nil {
			return e
		}
		var body string
		if fromStdin {
			b, err := io.ReadAll(a.In)
			if err != nil {
				return err
			}
			body = string(b)
		} else {
			body = args[0]
		}
		if !utf8.ValidString(body) || strings.TrimSpace(body) == "" {
			return usage("journal entry is empty or invalid UTF-8")
		}
		n, e := s.AddJournal(cmd.Context(), date, c.Journal.Timezone, section, body, tags, time.Now())
		if e != nil {
			return e
		}
		return a.finishWrite(cmd.Context(), c, s, n.ID, n.Path, true)
	}}
	add.Flags().StringVar(&section, "section", "activities", "activities, actions, or notes")
	add.Flags().BoolVar(&fromStdin, "stdin", false, "read entry from stdin")
	add.Flags().StringArrayVar(&tags, "tag", nil, "tag to append (repeatable)")
	_ = add.RegisterFlagCompletionFunc("section", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return []string{"activities", "actions", "notes"}, cobra.ShellCompDirectiveNoFileComp
	})
	_ = add.RegisterFlagCompletionFunc("tag", a.tagCompletion)
	cmd.AddCommand(add)
	a.Root.AddCommand(cmd)
}

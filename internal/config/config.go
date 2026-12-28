package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/naterator/notes/internal/category"
	"github.com/naterator/notes/internal/repolock"
	"github.com/naterator/notes/internal/theme"
	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

type Config struct {
	Repo            string     `toml:"repo" json:"repo"`
	Editor          []string   `toml:"editor" json:"editor"`
	DefaultCategory string     `toml:"default_category" json:"default_category"`
	Theme           string     `toml:"theme" json:"theme"`
	Color           string     `toml:"color" json:"color"`
	Journal         Journal    `toml:"journal" json:"journal"`
	Git             Git        `toml:"git" json:"git"`
	TUI             TUI        `toml:"tui" json:"tui"`
	Path            string     `toml:"-" json:"-"`
	StateDir        string     `toml:"-" json:"-"`
	Launch          []Override `toml:"-" json:"-"`
}
type Journal struct {
	Timezone string `toml:"timezone" json:"timezone"`
}
type Git struct {
	AutoSync    bool   `toml:"auto_sync" json:"auto_sync"`
	MaxInterval string `toml:"max_interval" json:"max_interval"`
	Timeout     string `toml:"timeout" json:"timeout"`
}

// CommandTimeout returns the validated per-command Git deadline.
func (g Git) CommandTimeout() time.Duration {
	timeout, _ := time.ParseDuration(g.Timeout)
	return timeout
}

type TUI struct {
	Default            bool   `toml:"default" json:"default"`
	AutosaveDelay      string `toml:"autosave_delay" json:"autosave_delay"`
	EditorMode         string `toml:"editor_mode" json:"editor_mode"`
	SearchCase         string `toml:"search_case" json:"search_case"`
	Clipboard          string `toml:"clipboard" json:"clipboard"`
	YankToClipboard    bool   `toml:"yank_to_clipboard" json:"yank_to_clipboard"`
	Mouse              bool   `toml:"mouse" json:"mouse"`
	Leader             string `toml:"leader" json:"leader"`
	LeaderDelay        string `toml:"leader_delay" json:"leader_delay"`
	MarkdownFormatting bool   `toml:"markdown_formatting" json:"markdown_formatting"`
	MarkdownView       string `toml:"markdown_view" json:"markdown_view"`
	CodeHighlighting   bool   `toml:"code_highlighting" json:"code_highlighting"`
	markdownViewSet    bool
	// TreeSort is the saved sidebar order for notes inside expanded groups:
	// "title" (A–Z, the default) or "modified" (newest first).
	TreeSort string `toml:"tree_sort" json:"tree_sort"`
	// TreeExpanded and TreeSelected are maintained by the TUI when it exits.
	// They remain part of the effective configuration so CLI inspection can
	// report the last tree state without making them editable preferences.
	TreeExpanded string `toml:"tree_expanded" json:"tree_expanded"`
	TreeSelected string `toml:"tree_selected" json:"tree_selected"`
}

func (t TUI) EffectiveMarkdownView() string {
	if t.markdownViewSet || t.MarkdownView == "source" || t.MarkdownView == "highlighted" {
		return t.MarkdownView
	}
	if !t.MarkdownFormatting {
		return "source"
	}
	return "rendered"
}

func xdg(name, fallback string) string {
	v := os.Getenv(name)
	if filepath.IsAbs(v) {
		return v
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, fallback)
}

func DefaultPath() string {
	return filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "notes", "config.toml")
}
func DefaultStateDir() string { return filepath.Join(xdg("XDG_STATE_HOME", ".local/state"), "notes") }
func SelectedPath(flag string) string {
	if flag != "" {
		return absExpand(flag, "")
	}
	if v := os.Getenv("NOTES_CONFIG"); v != "" {
		return absExpand(v, "")
	}
	return DefaultPath()
}
func absExpand(s, base string) string {
	if s == "~" || strings.HasPrefix(s, "~/") {
		h, _ := os.UserHomeDir()
		if s == "~" && h != "" {
			s = h
		} else {
			s = filepath.Join(h, strings.TrimPrefix(s, "~/"))
		}
	}
	if !filepath.IsAbs(s) {
		if base == "" {
			base, _ = os.Getwd()
		}
		s = filepath.Join(base, s)
	}
	a, _ := filepath.Abs(s)
	return a
}
func Defaults(path string) Config {
	return Config{
		Repo: filepath.Join(filepath.Dir(DefaultPath()), "repo"), Editor: []string{}, DefaultCategory: "misc", Theme: theme.Default, Color: "auto",
		Journal: Journal{Timezone: "local"}, Git: Git{AutoSync: true, MaxInterval: "5m", Timeout: "30s"},
		TUI:  TUI{AutosaveDelay: "5s", EditorMode: "ask", SearchCase: "smart", Clipboard: "auto", Mouse: true, Leader: "space", LeaderDelay: "300ms", MarkdownFormatting: true, MarkdownView: "rendered", CodeHighlighting: true, TreeSort: "title", TreeExpanded: "group:all", TreeSelected: "group:all"},
		Path: path, StateDir: DefaultStateDir(),
	}
}

func Load(path string) (Config, error) {
	snapshot, err := Inspect(path, EnvironmentOverrides())
	return snapshot.Effective, err
}
func flatten(m map[string]any, prefix string) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		if child, ok := v.(map[string]any); ok {
			for ck, cv := range flatten(child, key) {
				out[ck] = cv
			}
		} else {
			out[key] = v
		}
	}
	return out
}
func duration(v string) error {
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return fmt.Errorf("invalid positive duration %q", v)
	}
	return nil
}
func (c *Config) apply(k string, value any, base string) error {
	str, _ := value.(string)
	switch k {
	case "repo":
		if str == "" {
			return fmt.Errorf("repo must be a path")
		}
		c.Repo = absExpand(str, base)
	case "editor":
		a, ok := value.([]any)
		if !ok {
			return fmt.Errorf("editor must be an array of strings")
		}
		c.Editor = []string{}
		for _, v := range a {
			s, ok := v.(string)
			if !ok || s == "" {
				return fmt.Errorf("editor must be an array of nonempty strings")
			}
			c.Editor = append(c.Editor, s)
		}
	case "default_category":
		canonical, err := category.Normalize(str)
		if err != nil {
			return err
		}
		c.DefaultCategory = canonical
	case "theme":
		if _, ok := theme.Lookup(str); !ok {
			return fmt.Errorf("unknown theme %q (choose %s)", str, strings.Join(theme.Names(), ", "))
		}
		c.Theme = str
	case "color":
		if str != "auto" && str != "always" && str != "never" {
			return fmt.Errorf("invalid color %q", str)
		}
		c.Color = str
	case "journal.timezone":
		if str != "local" {
			if _, err := time.LoadLocation(str); err != nil {
				return fmt.Errorf("invalid timezone %q", str)
			}
		}
		c.Journal.Timezone = str
	case "git.auto_sync":
		b, ok := value.(bool)
		if !ok {
			return fmt.Errorf("git.auto_sync must be boolean")
		}
		c.Git.AutoSync = b
	case "git.max_interval":
		if err := duration(str); err != nil {
			return err
		}
		c.Git.MaxInterval = str
	case "git.timeout":
		if err := duration(str); err != nil {
			return err
		}
		c.Git.Timeout = str
	case "tui.autosave_delay":
		if err := duration(str); err != nil {
			return err
		}
		c.TUI.AutosaveDelay = str
	case "tui.default":
		b, ok := value.(bool)
		if !ok {
			return fmt.Errorf("tui.default must be boolean")
		}
		c.TUI.Default = b
	case "tui.editor_mode":
		if str != "ask" && str != "vim" && str != "traditional" {
			return fmt.Errorf("invalid tui.editor_mode %q", str)
		}
		c.TUI.EditorMode = str
	case "tui.search_case":
		switch str {
		case "smart", "ignore", "match":
			c.TUI.SearchCase = str
		default:
			return fmt.Errorf("invalid tui.search_case %q (choose smart, ignore, or match)", str)
		}
	case "tui.clipboard":
		switch str {
		case "auto", "osc52", "off":
			c.TUI.Clipboard = str
		default:
			return fmt.Errorf("invalid tui.clipboard %q (choose auto, osc52, or off)", str)
		}
	case "tui.yank_to_clipboard":
		value, ok := value.(bool)
		if !ok {
			return fmt.Errorf("tui.yank_to_clipboard must be boolean (choose true or false)")
		}
		c.TUI.YankToClipboard = value
	case "tui.mouse":
		enabled, ok := value.(bool)
		if !ok {
			return fmt.Errorf("tui.mouse must be boolean (choose true or false)")
		}
		c.TUI.Mouse = enabled
	case "tui.code_highlighting":
		enabled, ok := value.(bool)
		if !ok {
			return fmt.Errorf("tui.code_highlighting must be boolean (choose true or false)")
		}
		c.TUI.CodeHighlighting = enabled
	case "tui.leader":
		switch str {
		case "space", "backslash", "off":
			c.TUI.Leader = str
		default:
			return fmt.Errorf("invalid tui.leader %q (choose space, backslash, or off)", str)
		}
	case "tui.leader_delay":
		duration, err := time.ParseDuration(str)
		if str != "off" && (err != nil || duration < 0) {
			return fmt.Errorf("invalid tui.leader_delay %q (choose a nonnegative duration or off)", str)
		}
		c.TUI.LeaderDelay = str
	case "tui.markdown_formatting":
		b, ok := value.(bool)
		if !ok {
			return fmt.Errorf("tui.markdown_formatting must be boolean")
		}
		c.TUI.MarkdownFormatting = b
		if !c.TUI.markdownViewSet {
			c.TUI.MarkdownView = "rendered"
			if !b {
				c.TUI.MarkdownView = "source"
			}
		}
	case "tui.markdown_view":
		switch str {
		case "rendered", "highlighted", "source":
			c.TUI.MarkdownView, c.TUI.markdownViewSet = str, true
		default:
			return fmt.Errorf("invalid tui.markdown_view %q (choose rendered, highlighted, or source)", str)
		}
	case "tui.tree_sort":
		switch str {
		case "title", "modified":
			c.TUI.TreeSort = str
		default:
			return fmt.Errorf("invalid tui.tree_sort %q (choose title or modified)", str)
		}
	case "tui.tree_expanded":
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("tui.tree_expanded must be a string")
		}
		c.TUI.TreeExpanded = str
	case "tui.tree_selected":
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("tui.tree_selected must be a string")
		}
		c.TUI.TreeSelected = str
	default:
		return fmt.Errorf("unknown key %q", k)
	}
	return nil
}

// IsReadOnly reports settings that are readable through the configuration
// APIs but are maintained by the application rather than by config set.
func IsReadOnly(key string) bool {
	return key == "tui.tree_expanded" || key == "tui.tree_selected"
}

func readOnlyError(key string) error {
	return fmt.Errorf("setting %q is read-only; it is maintained by the TUI", key)
}

func (c *Config) Override(key string, value any) error {
	if IsReadOnly(key) {
		return readOnlyError(key)
	}
	return c.apply(key, value, "")
}

func ParseValue(key, text string) (any, error) {
	switch key {
	case "git.auto_sync", "tui.default", "tui.markdown_formatting", "tui.yank_to_clipboard", "tui.mouse", "tui.code_highlighting":
		return strconv.ParseBool(text)
	case "editor":
		var a []string
		if err := json.Unmarshal([]byte(text), &a); err != nil {
			return nil, err
		}
		out := make([]any, len(a))
		for i, v := range a {
			out[i] = v
		}
		return out, nil
	default:
		return text, nil
	}
}
func Set(path, key, text string) error {
	return SetContext(context.Background(), path, key, text)
}

// SetContext updates one saved setting while honoring cancellation and a lock deadline.
func SetContext(ctx context.Context, path, key, text string) error {
	_, err := ChangeContext(ctx, path, key, text, false, nil, nil)
	return err
}
func Unset(path, key string) error {
	return UnsetContext(context.Background(), path, key)
}

// UnsetContext removes one saved setting while honoring cancellation and a lock deadline.
func UnsetContext(ctx context.Context, path, key string) error {
	_, err := ChangeContext(ctx, path, key, "", true, nil, nil)
	return err
}

// SaveTreeState atomically saves the TUI tag-tree expansion and selection.
// These values are application state rather than user-editable preferences,
// so the operation reads the latest configuration while holding the same lock
// used by config set and preserves every unrelated key.
func SaveTreeState(ctx context.Context, path, expanded, selected string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if path == "" {
		path = SelectedPath("")
	}
	target, err := configTarget(path)
	if err != nil {
		return err
	}
	defaults := Defaults(path)
	// Avoid materializing either a config file or its lock when a first TUI
	// session is closing with the built-in state. If a lock already exists,
	// another writer may be creating the file, so take the lock and reread it.
	_, statErr := os.Lstat(target)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	if errors.Is(statErr, os.ErrNotExist) &&
		expanded == defaults.TUI.TreeExpanded && selected == defaults.TUI.TreeSelected {
		if _, lockErr := os.Lstat(filepath.Join(filepath.Dir(target), ".config.lock")); errors.Is(lockErr, os.ErrNotExist) {
			return nil
		}
	}
	return withResolvedLock(ctx, target, func() error {
		document, err := readConfigDocument(target)
		if err != nil {
			return err
		}
		raw, err := parseRawConfig(document)
		if err != nil {
			return err
		}
		current, err := fileConfig(path, raw)
		if err != nil {
			return err
		}
		if current.TUI.TreeExpanded == expanded && current.TUI.TreeSelected == selected {
			return nil
		}
		updated, err := patchRawSetting(document, "tui.tree_expanded", expanded, false)
		if err != nil {
			return err
		}
		updated, err = patchRawSetting(updated, "tui.tree_selected", selected, false)
		if err != nil {
			return err
		}
		if _, err := parseRawConfig(updated); err != nil {
			return fmt.Errorf("validate updated config: %w", err)
		}
		return writeConfigTarget(target, updated)
	})
}

const defaultLockTimeout = 30 * time.Second

// configTarget resolves the path used for config locking and replacement. It
// keeps a file symlink intact by returning its resolved target, and reports a
// dangling final symlink before a write can replace it.
func configTarget(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(abs)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		target, resolveErr := filepath.EvalSymlinks(abs)
		if resolveErr != nil {
			if errors.Is(resolveErr, os.ErrNotExist) {
				return "", fmt.Errorf("config symlink %s is dangling: %w", abs, resolveErr)
			}
			return "", fmt.Errorf("resolve config symlink %s: %w", abs, resolveErr)
		}
		return filepath.Clean(target), nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	parent, resolveErr := filepath.EvalSymlinks(filepath.Dir(abs))
	if resolveErr == nil {
		return filepath.Join(parent, filepath.Base(abs)), nil
	}
	if !errors.Is(resolveErr, os.ErrNotExist) {
		return "", resolveErr
	}
	return abs, nil
}

func withResolvedLock(ctx context.Context, target string, fn func() error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(ctx, defaultLockTimeout)
	defer cancel()
	release, err := repolock.Acquire(ctx, filepath.Join(filepath.Dir(target), ".config.lock"))
	if err != nil {
		return err
	}
	defer release()
	return fn()
}
func defaultValue(c Config, key string) any {
	switch key {
	case "repo":
		return c.Repo
	case "editor":
		return []any{}
	case "default_category":
		return c.DefaultCategory
	case "theme":
		return c.Theme
	case "color":
		return c.Color
	case "journal.timezone":
		return c.Journal.Timezone
	case "git.auto_sync":
		return c.Git.AutoSync
	case "git.max_interval":
		return c.Git.MaxInterval
	case "git.timeout":
		return c.Git.Timeout
	case "tui.autosave_delay":
		return c.TUI.AutosaveDelay
	case "tui.default":
		return c.TUI.Default
	case "tui.editor_mode":
		return c.TUI.EditorMode
	case "tui.search_case":
		return c.TUI.SearchCase
	case "tui.clipboard":
		return c.TUI.Clipboard
	case "tui.yank_to_clipboard":
		return c.TUI.YankToClipboard
	case "tui.mouse":
		return c.TUI.Mouse
	case "tui.code_highlighting":
		return c.TUI.CodeHighlighting
	case "tui.leader":
		return c.TUI.Leader
	case "tui.leader_delay":
		return c.TUI.LeaderDelay
	case "tui.markdown_formatting":
		return c.TUI.MarkdownFormatting
	case "tui.markdown_view":
		return c.TUI.EffectiveMarkdownView()
	case "tui.tree_sort":
		return c.TUI.TreeSort
	}
	return nil
}
func readRaw(path string) (map[string]any, error) {
	b, err := readConfigDocument(path)
	if err != nil {
		return nil, err
	}
	return parseRawConfig(b)
}

func readConfigDocument(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

func parseRawConfig(b []byte) (map[string]any, error) {
	var m map[string]any
	if err := toml.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	// Older config files can still contain the release source setting.
	delete(m, "update.repository")
	if update, ok := m["update"].(map[string]any); ok {
		delete(update, "repository")
		if len(update) == 0 {
			delete(m, "update")
		}
	}
	return m, nil
}
func put(m map[string]any, k string, v any) {
	p := strings.Split(k, ".")
	for _, s := range p[:len(p)-1] {
		child, ok := m[s].(map[string]any)
		if !ok {
			child = map[string]any{}
			m[s] = child
		}
		m = child
	}
	m[p[len(p)-1]] = v
}
func drop(m map[string]any, k string) bool {
	p := strings.Split(k, ".")
	for _, s := range p[:len(p)-1] {
		child, ok := m[s].(map[string]any)
		if !ok {
			return false
		}
		m = child
	}
	if _, ok := m[p[len(p)-1]]; !ok {
		return false
	}
	delete(m, p[len(p)-1])
	return true
}
func writeRawTarget(target string, m map[string]any) error {
	b, err := toml.Marshal(m)
	if err != nil {
		return err
	}
	return writeConfigTarget(target, b)
}

// writeRawSettingTarget applies a single setting change to the original TOML
// document. Existing values are replaced in place, which keeps comments,
// table ordering and the author's formatting intact. New values are inserted
// into the matching table and fall back to the regular encoder only when the
// document cannot be located by the parser.
func writeRawSettingTarget(target string, document []byte, key string, value any, unset bool, raw map[string]any) error {
	updated, err := patchRawSetting(document, key, value, unset)
	if err != nil {
		return err
	}
	if hasLegacyUpdateRepository(updated) {
		updated, err = patchRawSetting(updated, "update.repository", nil, true)
		if err != nil {
			return err
		}
		updated = removeEmptyLegacyTable(updated)
	}
	if _, err := parseRawConfig(updated); err != nil {
		return fmt.Errorf("validate updated config: %w", err)
	}
	return writeConfigTarget(target, updated)
}

type rawTOMLTable struct {
	path  []string
	start int
}

type rawTOMLAssignment struct {
	path       []string
	tablePath  []string
	value      unstable.Range
	raw        unstable.Range
	lineStart  int
	lineEnd    int
	inline     bool
	inlineRoot bool
}

// patchRawSetting preserves the source document while updating one key. A
// nil result indicates that the document was empty and the caller should use
// the normal map encoder for a value that cannot be represented as a source
// insertion. Valid TOML documents return a non-nil byte slice.
func patchRawSetting(document []byte, key string, value any, unset bool) ([]byte, error) {
	newline := newlineFor(document)
	if len(document) == 0 {
		if unset {
			return document, nil
		}
		encoded, err := encodeTOMLValue(value)
		if err != nil {
			return nil, err
		}
		parts := strings.Split(key, ".")
		if len(parts) > 1 {
			return []byte("[" + strings.Join(parts[:len(parts)-1], ".") + "]" + newline + parts[len(parts)-1] + " = " + string(encoded) + newline), nil
		}
		return []byte(key + " = " + string(encoded) + newline), nil
	}

	var parser unstable.Parser
	parser.KeepComments = true
	parser.Reset(document)
	var table []string
	var tables []rawTOMLTable
	var assignments []rawTOMLAssignment
	var inlineTables []rawTOMLAssignment
	for parser.NextExpression() {
		expression := parser.Expression()
		if expression == nil {
			continue
		}
		switch expression.Kind {
		case unstable.Table, unstable.ArrayTable:
			keys := expression.Key()
			if !keys.Next() {
				continue
			}
			start := int(keys.Node().Raw.Offset)
			table = append([]string{string(keys.Node().Data)}, nodeKeys(keys)...)
			for start > 0 && document[start-1] != '\n' {
				start--
			}
			tables = append(tables, rawTOMLTable{path: append([]string(nil), table...), start: start})
		case unstable.KeyValue:
			parts := nodeKeys(expression.Key())
			fullPath := append(append([]string(nil), table...), parts...)
			valueNode := expression.Value()
			valueRange := valueNode.Raw
			if valueNode.Kind == unstable.Array || valueNode.Kind == unstable.InlineTable || valueRange.Length == 0 {
				valueRange = inferValueRange(document, expression.Raw)
			}
			lineStart := lineStart(document, int(expression.Raw.Offset))
			lineEnd := lineEnd(document, int(expression.Raw.Offset+expression.Raw.Length))
			assignments = append(assignments, rawTOMLAssignment{
				path:       fullPath,
				tablePath:  append([]string(nil), table...),
				value:      valueRange,
				raw:        expression.Raw,
				lineStart:  lineStart,
				lineEnd:    lineEnd,
				inlineRoot: valueNode.Kind == unstable.InlineTable,
			})
			if valueNode.Kind == unstable.InlineTable {
				inlineTables = append(inlineTables, assignments[len(assignments)-1])
				children := valueNode.Children()
				for children.Next() {
					child := children.Node()
					if child.Kind != unstable.KeyValue {
						continue
					}
					childKeys := nodeKeys(child.Key())
					childValue := child.Value()
					childRange := childValue.Raw
					if childValue.Kind == unstable.Array || childValue.Kind == unstable.InlineTable || childRange.Length == 0 {
						childRange = inferValueRange(document, child.Raw)
					}
					assignments = append(assignments, rawTOMLAssignment{
						path:      append(append([]string(nil), fullPath...), childKeys...),
						tablePath: append([]string(nil), table...),
						value:     childRange,
						raw:       child.Raw,
						lineStart: lineStart,
						lineEnd:   lineEnd,
						inline:    true,
					})
				}
			}
		}
	}
	if err := parser.Error(); err != nil {
		return nil, err
	}

	want := strings.Split(key, ".")
	for _, assignment := range assignments {
		if !assignmentMatches(assignment.path, want) {
			continue
		}
		if unset {
			if assignment.inline {
				return removeInlineAssignment(document, assignment.raw), nil
			}
			start := assignment.lineStart
			end := int(assignment.value.Offset + assignment.value.Length)
			trailing := end
			for trailing < len(document) && (document[trailing] == ' ' || document[trailing] == '\t') {
				trailing++
			}
			if trailing < len(document) && (document[trailing] == '\n' || document[trailing] == '\r') {
				end = lineEnd(document, trailing)
			}
			return splice(document, start, end, nil), nil
		}
		encoded, err := encodeTOMLValue(value)
		if err != nil {
			return nil, err
		}
		return splice(document, int(assignment.value.Offset), int(assignment.value.Offset+assignment.value.Length), encoded), nil
	}
	if unset {
		return document, nil
	}

	encoded, err := encodeTOMLValue(value)
	if err != nil {
		return nil, err
	}
	for _, inlineTable := range inlineTables {
		parent := inlineTable.path
		if len(parent) == 0 || len(want) <= len(parent) || !slicesEqual(parent, want[:len(parent)]) {
			continue
		}
		if len(want) != len(parent)+1 {
			continue
		}
		return insertInlineAssignment(document, inlineTable.value, want[len(want)-1], encoded), nil
	}
	implicitPath := want[:len(want)-1]
	var implicit *rawTOMLAssignment
	for i := range assignments {
		assignment := &assignments[i]
		if assignment.inline || len(assignment.tablePath) != 0 || len(assignment.path) <= 1 || !slicesEqual(assignment.path[:len(assignment.path)-1], implicitPath) {
			continue
		}
		implicit = assignment
	}
	if implicit != nil {
		line := strings.Join(want, ".") + " = " + string(encoded) + newline
		return insertLine(document, implicit.lineEnd, []byte(line)), nil
	}
	if tableStart, ok := lastTableForPath(tables, want[:len(want)-1]); ok {
		insert := len(document)
		for _, candidate := range tables {
			if candidate.start > tableStart && candidate.start < insert {
				insert = candidate.start
			}
		}
		line := want[len(want)-1] + " = " + string(encoded) + newline
		return insertLine(document, insert, []byte(line)), nil
	}
	if len(want) == 1 && len(tables) > 0 {
		line := want[0] + " = " + string(encoded) + newline
		return insertLine(document, tables[0].start, []byte(line)), nil
	}
	if len(want) > 1 {
		line := newline + "[" + strings.Join(want[:len(want)-1], ".") + "]" + newline + want[len(want)-1] + " = " + string(encoded) + newline
		return appendLineAtEnd(document, []byte(line)), nil
	}
	return appendLineAtEnd(document, []byte(want[0]+" = "+string(encoded)+newline)), nil
}

func inferValueRange(document []byte, assignment unstable.Range) unstable.Range {
	start := int(assignment.Offset)
	end := start + int(assignment.Length)
	if start < 0 || end > len(document) || start >= end {
		return unstable.Range{}
	}
	part := document[start:end]
	separator := bytes.IndexByte(part, '=')
	if separator < 0 {
		return unstable.Range{}
	}
	valueStart := separator + 1
	for valueStart < len(part) && (part[valueStart] == ' ' || part[valueStart] == '\t') {
		valueStart++
	}
	valueEnd := len(part)
	for valueEnd > valueStart && (part[valueEnd-1] == ' ' || part[valueEnd-1] == '\t') {
		valueEnd--
	}
	return unstable.Range{Offset: uint32(start + valueStart), Length: uint32(valueEnd - valueStart)}
}

func assignmentMatches(path, want []string) bool {
	if slicesEqual(path, want) {
		return true
	}
	return len(path) == 1 && path[0] == strings.Join(want, ".")
}

func newlineFor(document []byte) string {
	if bytes.Contains(document, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

func lineEnd(document []byte, offset int) int {
	for offset < len(document) {
		if document[offset] == '\n' {
			return offset + 1
		}
		offset++
	}
	return len(document)
}

func removeInlineAssignment(document []byte, raw unstable.Range) []byte {
	start := int(raw.Offset)
	end := start + int(raw.Length)
	for end < len(document) && (document[end] == ' ' || document[end] == '\t') {
		end++
	}
	if end < len(document) && document[end] == ',' {
		end++
		for end < len(document) && (document[end] == ' ' || document[end] == '\t' || document[end] == '\r' || document[end] == '\n') {
			end++
		}
		return splice(document, start, end, nil)
	}
	for start > 0 && (document[start-1] == ' ' || document[start-1] == '\t') {
		start--
	}
	if start > 0 && document[start-1] == ',' {
		start--
	}
	return splice(document, start, end, nil)
}

func insertInlineAssignment(document []byte, value unstable.Range, key string, encoded []byte) []byte {
	start := int(value.Offset)
	end := start + int(value.Length)
	if end <= start || end > len(document) {
		return document
	}
	close := end - 1
	for close >= start && (document[close] == ' ' || document[close] == '\t' || document[close] == '\r' || document[close] == '\n') {
		close--
	}
	if close < start || document[close] != '}' {
		return document
	}
	innerStart := start + 1
	for innerStart < close && (document[innerStart] == ' ' || document[innerStart] == '\t' || document[innerStart] == '\r' || document[innerStart] == '\n') {
		innerStart++
	}
	separator := ""
	if innerStart < close {
		separator = ", "
	}
	insertAt := close
	for insertAt > start && (document[insertAt-1] == ' ' || document[insertAt-1] == '\t' || document[insertAt-1] == '\r' || document[insertAt-1] == '\n') {
		insertAt--
	}
	insert := []byte(separator + key + " = " + string(encoded))
	return splice(document, insertAt, insertAt, insert)
}

func hasLegacyUpdateRepository(document []byte) bool {
	if len(document) == 0 {
		return false
	}
	var parser unstable.Parser
	parser.Reset(document)
	var table []string
	for parser.NextExpression() {
		expression := parser.Expression()
		if expression == nil {
			continue
		}
		if expression.Kind == unstable.Table || expression.Kind == unstable.ArrayTable {
			keys := expression.Key()
			table = nodeKeys(keys)
			continue
		}
		if expression.Kind != unstable.KeyValue {
			continue
		}
		parts := append(append([]string(nil), table...), nodeKeys(expression.Key())...)
		if slicesEqual(parts, []string{"update", "repository"}) || slicesEqual(parts, []string{"update.repository"}) {
			return true
		}
	}
	return false
}

func removeEmptyLegacyTable(document []byte) []byte {
	lines := bytes.SplitAfter(document, []byte("\n"))
	offset := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(string(bytes.TrimSuffix(line, []byte("\n"))))
		trimmed = strings.TrimSuffix(trimmed, "\r")
		if trimmed != "[update]" {
			offset += len(line)
			continue
		}
		content := 0
		for j := i + 1; j < len(lines); j++ {
			next := strings.TrimSpace(string(bytes.TrimSuffix(lines[j], []byte("\n"))))
			next = strings.TrimSuffix(next, "\r")
			if strings.HasPrefix(next, "[") {
				break
			}
			if next != "" && !strings.HasPrefix(next, "#") {
				content++
				break
			}
		}
		if content == 0 {
			return splice(document, offset, offset+len(line), nil)
		}
		offset += len(line)
	}
	return document
}

func nodeKeys(iterator unstable.Iterator) []string {
	var keys []string
	for iterator.Next() {
		keys = append(keys, string(iterator.Node().Data))
	}
	return keys
}

func slicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func lineStart(document []byte, offset int) int {
	for offset > 0 && document[offset-1] != '\n' {
		offset--
	}
	return offset
}

func lastTableForPath(tables []rawTOMLTable, path []string) (int, bool) {
	for i := len(tables) - 1; i >= 0; i-- {
		if slicesEqual(tables[i].path, path) {
			return tables[i].start, true
		}
	}
	return 0, false
}

func encodeTOMLValue(value any) ([]byte, error) {
	b, err := toml.Marshal(map[string]any{"value": value})
	if err != nil {
		return nil, err
	}
	lineEnd := bytes.IndexByte(b, '\n')
	if lineEnd < 0 {
		lineEnd = len(b)
	}
	separator := bytes.IndexByte(b[:lineEnd], '=')
	if separator < 0 {
		return nil, fmt.Errorf("encode TOML value: missing assignment")
	}
	return bytes.TrimSpace(b[separator+1 : lineEnd]), nil
}

func splice(document []byte, start, end int, replacement []byte) []byte {
	updated := make([]byte, 0, len(document)-(end-start)+len(replacement))
	updated = append(updated, document[:start]...)
	updated = append(updated, replacement...)
	updated = append(updated, document[end:]...)
	return updated
}

func insertLine(document []byte, offset int, line []byte) []byte {
	if offset > 0 && document[offset-1] != '\n' {
		line = append([]byte(newlineFor(document)), line...)
	}
	return splice(document, offset, offset, line)
}

func appendLineAtEnd(document, line []byte) []byte {
	if len(document) > 0 && document[len(document)-1] != '\n' {
		line = append([]byte(newlineFor(document)), line...)
	}
	return append(append([]byte(nil), document...), line...)
}

func writeConfigTarget(target string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(target), ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = f.Chmod(0600); err != nil {
		return err
	}
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), target)
}
func Get(c Config, key string) (any, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err = json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	p := strings.Split(key, ".")
	var v any = m
	for _, s := range p {
		child, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("unknown key %q", key)
		}
		v, ok = child[s]
		if !ok {
			return nil, fmt.Errorf("unknown key %q", key)
		}
	}
	return v, nil
}

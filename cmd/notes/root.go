package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/google/shlex"
	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/internal/syncgit"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/internal/theme"
	"github.com/naterator/notes/internal/tui"
	"github.com/naterator/notes/internal/update"
	notebook "github.com/naterator/notes/pkg/notebook"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

var Version = "dev"
var Commit = "unknown"
var BuildDate = "unknown"
var errNoEditor = errors.New("no editor configured")

type UsageError struct{ Err error }

func (e UsageError) Error() string { return e.Err.Error() }
func (e UsageError) Unwrap() error { return e.Err }

type SavedSyncError = syncgit.SavedSyncError

func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var se SavedSyncError
	if errors.As(err, &se) {
		return 3
	}
	var ue UsageError
	if errors.As(err, &ue) {
		return 2
	}
	if errors.Is(err, notebook.ErrInvalidInput) {
		return 2
	}
	return 1
}

type App struct {
	In                             io.Reader
	Out, Err                       io.Writer
	ConfigFile, Repo, Theme, Color string
	NoColor                        bool
	Root                           *cobra.Command
	updater                        update.Client
}

func New(in io.Reader, out, errOut io.Writer) *App {
	a := &App{In: in, Out: out, Err: errOut}
	r := &cobra.Command{
		Use: "notes", Args: cobra.NoArgs, Short: "Manage Markdown notes", SilenceUsage: true, SilenceErrors: true,
		Version: Version,
		Example: "  notes init\n  notes new \"Release checklist\" --tag planning\n  notes list --tag planning\n  notes find release --print0 | xargs -0 -n 1 cat\n  notes tui",
	}
	r.SetVersionTemplate("{{.Name}} {{.Version}}\n")
	// pflag permits one shorthand per flag, so both spellings share the same value.
	showVersion := r.Flags().BoolP("version", "v", false, "show the version (also -V)")
	r.Flags().BoolVarP(showVersion, "version-uppercase", "V", false, "show the version")
	_ = r.Flags().MarkHidden("version-uppercase")

	r.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error { return UsageError{err} })
	r.PersistentPreRunE = func(*cobra.Command, []string) error { return a.rejectEmptyGlobalSelectors() }
	r.SetIn(in)
	r.SetOut(out)
	r.SetErr(errOut)
	r.RunE = func(cmd *cobra.Command, args []string) error {
		if !tui.Interactive(a.In, a.Out) {
			return cmd.Help()
		}
		c, s, err := a.store()
		if err != nil {
			return err
		}
		if c.TUI.Default {
			return tui.Run(cmd.Context(), c, s, "", a.In, a.Out)
		}
		return cmd.Help()
	}
	r.PersistentFlags().StringVar(&a.ConfigFile, "config", "", "settings TOML file")
	r.PersistentFlags().StringVar(&a.Repo, "repo", "", "notes repository")
	r.PersistentFlags().StringVar(&a.Theme, "theme", "", "color theme")
	r.PersistentFlags().StringVar(&a.Color, "color", "", "auto, always, or never")
	r.PersistentFlags().BoolVar(&a.NoColor, "no-color", false, "disable ANSI color")
	_ = r.RegisterFlagCompletionFunc("theme", func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
		return theme.AcceptedNames(), cobra.ShellCompDirectiveNoFileComp
	})
	_ = r.RegisterFlagCompletionFunc("color", func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
		return []string{"auto", "always", "never"}, cobra.ShellCompDirectiveNoFileComp
	})
	a.Root = r
	a.initCommand()
	a.notesCommands()
	a.configCommands()
	a.syncCommands()
	a.miscCommands()
	versionCmd := &cobra.Command{Use: "version", Short: "Show build version", RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return usage("version takes no arguments")
		}
		if jsonFlag(cmd) {
			return json.NewEncoder(out).Encode(map[string]string{"version": Version, "commit": Commit, "build_date": BuildDate})
		}
		_, e := fmt.Fprintln(out, r.Name(), Version)
		return e
	}}
	versionCmd.Flags().Bool("json", false, "print JSON")
	r.AddCommand(versionCmd)
	addCommandShortcuts(r)
	classifyArgumentErrors(r)
	hideBooleanValuesInHelp(r)
	return a
}

// helpBoolValue delegates boolean parsing while keeping pflag from rendering
// its implementation detail, [=true|false], in command help. The flag still
// accepts both --flag and --flag=false.
type helpBoolValue struct{ pflag.Value }

func hideBooleanValuesInHelp(root *cobra.Command) {
	seen := make(map[*pflag.Flag]bool)
	var visit func(*cobra.Command)
	visit = func(cmd *cobra.Command) {
		cmd.InitDefaultHelpFlag()
		cmd.LocalFlags().VisitAll(func(flag *pflag.Flag) {
			if seen[flag] || flag.Value.Type() != "bool" {
				return
			}
			seen[flag] = true
			flag.Value = helpBoolValue{Value: flag.Value}
			if flag.NoOptDefVal == "" {
				flag.NoOptDefVal = "true"
			}
		})
		for _, child := range cmd.Commands() {
			visit(child)
		}
	}
	visit(root)
}

// Cobra positional validators return ordinary errors. Classify them at the
// validation boundary so runtime failures never depend on error wording.
func classifyArgumentErrors(cmd *cobra.Command) {
	if validate := cmd.Args; validate != nil {
		cmd.Args = func(cmd *cobra.Command, args []string) error {
			if err := validate(cmd, args); err != nil {
				return UsageError{err}
			}
			return nil
		}
	}
	for _, child := range cmd.Commands() {
		classifyArgumentErrors(child)
	}
}

func addCommandShortcuts(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	minimum := map[string]int{
		"categories": 1, "config": 2, "completion": 3,
		"delete": 1, "edit": 1, "find": 1, "help": 1, "init": 1,
		"journal": 1, "list": 1, "move": 1, "new": 1,
		"show": 1, "sync": 2, "tags": 2, "tui": 1,
		"update": 1, "version": 1,
	}
	for _, cmd := range root.Commands() {
		min, ok := minimum[cmd.Name()]
		if ok {
			for length := min; length < len(cmd.Name()); length++ {
				cmd.Aliases = append(cmd.Aliases, cmd.Name()[:length])
			}
		}
		addNestedShortcuts(cmd)
	}
}

func addNestedShortcuts(parent *cobra.Command) {
	children := parent.Commands()
	for _, cmd := range children {
		if !cmd.Hidden {
			for length := 1; length < len(cmd.Name()); length++ {
				prefix := cmd.Name()[:length]
				unique := true
				for _, other := range children {
					if other == cmd {
						continue
					}
					if strings.HasPrefix(other.Name(), prefix) {
						unique = false
						break
					}
					for _, alias := range other.Aliases {
						if strings.HasPrefix(alias, prefix) {
							unique = false
							break
						}
					}
					if !unique {
						break
					}
				}
				if unique {
					cmd.Aliases = append(cmd.Aliases, prefix)
				}
			}
		}
		addNestedShortcuts(cmd)
	}
}

func unknownSubcommand(cmd *cobra.Command, args []string) error {
	return usage("unknown subcommand %q for %q", args[0], cmd.CommandPath())
}
func usage(format string, args ...any) error { return UsageError{fmt.Errorf(format, args...)} }
func jsonFlag(cmd *cobra.Command) bool       { v, _ := cmd.Flags().GetBool("json"); return v }
func (a *App) Execute(ctx context.Context, args []string) error {
	a.Root.SetArgs(args)
	return a.Root.ExecuteContext(ctx)
}

// rejectEmptyGlobalSelectors rejects explicitly empty --config or --repo
// values before loading settings or touching the notebook. Omitted flags keep
// their defaults; --flag= from an unset script variable must not use them.
func (a *App) rejectEmptyGlobalSelectors() error {
	for _, name := range []string{"config", "repo"} {
		flag := a.Root.PersistentFlags().Lookup(name)
		if flag != nil && flag.Changed && flag.Value.String() == "" {
			return usage("--%s cannot be empty", name)
		}
	}
	return nil
}

func (a *App) config() (config.Config, error) {
	c, e := config.Load(config.SelectedPath(a.ConfigFile))
	if e != nil {
		return c, e
	}
	for _, item := range []struct{ flag, key, value string }{{"repo", "repo", a.Repo}, {"theme", "theme", a.Theme}, {"color", "color", a.Color}} {
		if a.Root.PersistentFlags().Changed(item.flag) {
			v, e := config.ParseValue(item.key, item.value)
			if e != nil {
				return c, UsageError{e}
			}
			if e := c.OverrideFrom(item.key, v, "flag --"+item.flag); e != nil {
				return c, UsageError{e}
			}
		}
	}
	if a.NoColor {
		if e := c.OverrideFrom("color", "never", "flag --no-color"); e != nil {
			return c, UsageError{e}
		}
	}
	return c, nil
}
func (a *App) store() (config.Config, *notebook.Store, error) {
	c, e := a.config()
	if e != nil {
		return c, nil, e
	}
	return c, notebook.New(c.Repo, c.StateDir), nil
}

func (a *App) gitStore(ctx context.Context) (config.Config, *notebook.Store, error) {
	c, s, err := a.store()
	if err != nil {
		return c, nil, err
	}
	return c, s, a.checkGitStore(ctx, c, s)
}
func (a *App) checkGitStore(ctx context.Context, c config.Config, s *notebook.Store) error {
	err := (syncgit.Client{Store: s, Timeout: c.Git.CommandTimeout()}).CheckRepo(ctx)
	if errors.Is(err, syncgit.ErrNoRepo) {
		command := "notes"
		if a.ConfigFile != "" || os.Getenv("NOTES_CONFIG") != "" {
			command += " --config " + shellWord(c.Path)
		}
		if a.Repo != "" || os.Getenv("NOTES_REPO") != "" {
			command += " --repo " + shellWord(c.Repo)
		}
		return fmt.Errorf("%w; run %s init first", err, command)
	}
	return err
}

// shellWord quotes paths for the example command printed to stderr.
func shellWord(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func (a *App) maybeSync(ctx context.Context, c config.Config, s *notebook.Store, ids ...string) error {
	if !c.Git.AutoSync {
		return nil
	}
	max, _ := time.ParseDuration(c.Git.MaxInterval)
	g := syncgit.Client{Store: s, Timeout: c.Git.CommandTimeout()}
	for _, id := range ids {
		if ignored, e := g.Ignored(ctx, id); e == nil && ignored {
			_, _ = fmt.Fprintf(a.Err, "warning: %s is ignored by Git and will not sync\n", termtext.Line(id))
		}
	}
	due, e := g.Due(ctx, max)
	if e != nil {
		return SavedSyncError{Err: e}
	}
	if !due {
		return nil
	}
	if e = g.Sync(ctx, "", true); e != nil {
		return SavedSyncError{Err: e}
	}
	return nil
}
func resolveEditor(c config.Config) ([]string, error) {
	if len(c.Editor) > 0 {
		return c.Editor, nil
	}
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if v := os.Getenv(name); v != "" {
			parts, e := shlex.Split(v)
			if e != nil {
				return nil, e
			}
			if len(parts) > 0 {
				return parts, nil
			}
		}
	}
	return nil, fmt.Errorf("%w; set EDITOR or run notes config editor set '[\"vim\"]'", errNoEditor)
}
func (a *App) launchEditor(ctx context.Context, c config.Config, path string) error {
	parts, e := resolveEditor(c)
	if e != nil {
		return e
	}
	cmd := exec.CommandContext(ctx, parts[0], append(parts[1:], path)...)
	cmd.Stdin = a.In
	cmd.Stdout = a.Err
	cmd.Stderr = a.Err
	return cmd.Run()
}

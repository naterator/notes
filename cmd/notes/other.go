package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/internal/syncgit"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/internal/theme"
	"github.com/naterator/notes/internal/tui"
	"github.com/naterator/notes/internal/update"
	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/cobra"
)

func (a *App) configCommands() {
	var renderJSON bool
	render := func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return usage("config render takes no arguments")
		}
		c, e := a.config()
		if e != nil {
			return e
		}
		var b []byte
		if renderJSON {
			b, e = json.MarshalIndent(c, "", "  ")
			b = append(b, '\n')
		} else {
			b, e = toml.Marshal(c)
		}
		if e != nil {
			return e
		}
		_, e = a.Out.Write(b)
		return e
	}
	cmd := &cobra.Command{Use: "config", Short: "Inspect or change settings", RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return unknownSubcommand(cmd, args)
		}
		return render(cmd, args)
	}}
	cmd.Flags().BoolVar(&renderJSON, "json", false, "print effective JSON")
	r := &cobra.Command{Use: "render", RunE: render}
	r.Flags().BoolVar(&renderJSON, "json", false, "print effective JSON")
	cmd.AddCommand(r)
	cmd.AddCommand(&cobra.Command{Use: "path", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return a.printValue(config.SelectedPath(a.ConfigFile))
	}})
	cmd.AddCommand(&cobra.Command{Use: "get KEY", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		c, e := a.config()
		if e != nil {
			return e
		}
		v, e := config.Get(c, args[0])
		if e != nil {
			return UsageError{e}
		}
		if s, ok := v.(string); ok {
			return a.printValue(s)
		}
		return json.NewEncoder(a.Out).Encode(v)
	}})
	cmd.AddCommand(&cobra.Command{Use: "set KEY VALUE", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		path := config.SelectedPath(a.ConfigFile)
		if err := config.ValidateText(path, args[0], args[1]); err != nil {
			return UsageError{err}
		}
		return config.SetContext(cmd.Context(), path, args[0], args[1])
	}})
	cmd.AddCommand(&cobra.Command{Use: "unset KEY", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if config.IsReadOnly(args[0]) {
			return usage("setting %q is read-only; it is maintained by the TUI", args[0])
		}
		if !slices.ContainsFunc(config.Settings(), func(setting config.Setting) bool { return setting.Key == args[0] }) {
			return usage("unknown key %q", args[0])
		}
		if err := config.UnsetContext(cmd.Context(), config.SelectedPath(a.ConfigFile), args[0]); err != nil {
			return err
		}
		for _, pair := range [][2]string{{"repo", "NOTES_REPO"}, {"theme", "NOTES_THEME"}, {"color", "NOTES_COLOR"}} {
			if args[0] == pair[0] {
				if _, set := os.LookupEnv(pair[1]); set {
					_, _ = fmt.Fprintf(a.Err, "%s remains overridden by %s\n", args[0], pair[1])
				}
			}
		}
		return nil
	}})
	cmd.AddCommand(&cobra.Command{Use: "edit", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		path := config.SelectedPath(a.ConfigFile)
		c, e := config.Load(path)
		if e != nil {
			c = config.Defaults(path)
		}
		if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			return e
		}
		f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		if e != nil {
			return e
		}
		f.Close()
		if e = a.launchEditor(cmd.Context(), c, path); e != nil {
			return e
		}
		_, e = config.Load(path)
		return e
	}})
	cmd.AddCommand(&cobra.Command{Use: "themes", Short: "List CLI and TUI color themes", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		for _, scheme := range theme.List() {
			if _, err := fmt.Fprintf(a.Out, "%s\t%s\n", scheme.ID, scheme.Description); err != nil {
				return err
			}
		}
		return nil
	}})
	for _, child := range cmd.Commands() {
		if child.Name() == "get" || child.Name() == "set" || child.Name() == "unset" {
			child.ValidArgsFunction = func(command *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
				if len(args) == 0 {
					keys := []string{}
					for _, d := range config.Settings() {
						keys = append(keys, d.Key+"\t"+d.Label)
					}
					if command.Name() == "get" {
						for _, d := range config.ReadOnlySettings() {
							keys = append(keys, d.Key+"\t"+d.Label+" (read-only)")
						}
					}
					return keys, cobra.ShellCompDirectiveNoFileComp
				}
				if command.Name() == "set" && len(args) == 1 {
					if args[0] == "theme" {
						return theme.AcceptedNames(), cobra.ShellCompDirectiveNoFileComp
					}
					for _, d := range config.Settings() {
						if d.Key == args[0] {
							return d.Options, cobra.ShellCompDirectiveNoFileComp
						}
					}
				}
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
		}
	}
	a.Root.AddCommand(cmd)
}
func (a *App) initCommand() {
	a.Root.AddCommand(&cobra.Command{
		Use: "init", Short: "Initialize the local Notes Git repository", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, s, err := a.store()
			if err != nil {
				return err
			}
			if err := (syncgit.Client{Store: s, Timeout: c.Git.CommandTimeout()}).EnsureRepo(cmd.Context()); err != nil {
				return err
			}
			return a.printValue(s.Repo)
		},
	})
}

func (a *App) syncCommands() {
	var message string
	var statusJSON bool
	cmd := &cobra.Command{Use: "sync", Aliases: []string{"save"}, Short: "Commit, pull, and push notes", RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return unknownSubcommand(cmd, args)
		}
		c, s, e := a.gitStore(cmd.Context())
		if e != nil {
			return e
		}
		return (syncgit.Client{Store: s, Timeout: c.Git.CommandTimeout()}).Sync(cmd.Context(), message, false)
	}}
	cmd.Flags().StringVarP(&message, "message", "m", "", "commit message")
	status := &cobra.Command{Use: "status", Short: "Show local Git sync state", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		c, s, e := a.gitStore(cmd.Context())
		if e != nil {
			return e
		}
		v, e := (syncgit.Client{Store: s, Timeout: c.Git.CommandTimeout()}).Status(cmd.Context())
		if e != nil {
			return e
		}
		if statusJSON {
			return json.NewEncoder(a.Out).Encode(v)
		}
		ahead, behind := "unknown", "unknown"
		if v.AheadKnown {
			ahead = fmt.Sprint(v.Ahead)
		}
		if v.BehindKnown {
			behind = fmt.Sprint(v.Behind)
		}
		tracking := v.Tracking
		if tracking == "" {
			tracking = "unknown"
		}
		lastSync, lastCommit := v.LastSync, v.LastCommit
		if !v.ReceiptKnown {
			lastSync, lastCommit = "unknown", "unknown"
		}
		_, e = fmt.Fprintf(a.Out, "branch: %s\ndirty notes: %d\ntracking: %s\nahead: %s\nbehind: %s\nlast sync: %s\nlast commit: %s\n", termtext.Line(v.Branch), len(v.Dirty), termtext.Line(tracking), ahead, behind, termtext.Line(lastSync), termtext.Line(lastCommit))
		if e != nil {
			return e
		}
		for _, blocker := range v.Blockers {
			if _, e = fmt.Fprintf(a.Out, "blocker: %s: %s\n", termtext.Line(blocker.Code), termtext.Line(blocker.Message)); e != nil {
				return e
			}
		}
		return e
	}}
	status.Flags().BoolVar(&statusJSON, "json", false, "print JSON")
	cmd.AddCommand(status)
	a.Root.AddCommand(cmd)
}
func (a *App) miscCommands() {
	a.Root.AddCommand(&cobra.Command{Use: "tui [NOTE]", Short: "Open interactive notes", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		c, s, e := a.store()
		if e != nil {
			return e
		}
		start := ""
		if len(args) > 0 {
			start = args[0]
		}
		return tui.Run(cmd.Context(), c, s, start, a.In, a.Out)
	}})
	var check, dryRun bool
	var releaseVersion string
	u := &cobra.Command{Use: "update", Short: "Check and install GitHub releases", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		checkOnly := check || dryRun
		if !checkOnly && releaseVersion == "" && !update.ValidVersion(Version) {
			return usage("development binary requires --version for replacement")
		}
		if cmd.Flags().Changed("version") && !update.ValidVersion(releaseVersion) {
			return usage("--version must be MAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH")
		}
		client := update.Client{}
		result, release, e := client.Check(cmd.Context(), Version, releaseVersion)
		if e != nil {
			return e
		}
		if _, e = fmt.Fprintf(a.Out, "current: %s\nlatest: %s\navailable: %t\n", termtext.Line(result.Current), termtext.Line(result.Latest), result.Available); e != nil {
			return e
		}
		if checkOnly || !result.Available {
			return nil
		}

		if e = client.Install(cmd.Context(), release); e != nil {
			return e
		}
		_, e = fmt.Fprintln(a.Out, "installed", termtext.Line(release.Tag))
		return e
	}}
	u.Flags().BoolVar(&check, "check", false, "check without replacing binary")
	u.Flags().BoolVar(&dryRun, "dry-run", false, "alias for --check")
	u.Flags().StringVar(&releaseVersion, "version", "", "install one release tag")
	a.Root.AddCommand(u)
}

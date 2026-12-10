package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/internal/syncgit"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/internal/theme"
	"github.com/naterator/notes/internal/tui"
	"github.com/naterator/notes/internal/update"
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
			b, e = config.RenderTOML(c)
			if e == nil && c.Theme == theme.Default {
				variant := theme.ResolveDefaultID(c.Theme, a.terminalDark())
				b = append([]byte("# Resolved theme: "+variant+"\n"), b...)
			}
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
		return cmd.Help()
	}}
	r := &cobra.Command{Use: "render", Aliases: []string{"r", "re"}, Short: "Print the effective settings", RunE: render}
	r.Flags().BoolVar(&renderJSON, "json", false, "print effective JSON")
	cmd.AddCommand(r)
	cmd.AddCommand(&cobra.Command{Use: "path", Short: "Print the config file path", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return a.printValue(config.SelectedPath(a.ConfigFile))
	}})
	cmd.AddCommand(
		&cobra.Command{Use: "get KEY", Aliases: []string{"g", "ge"}, Hidden: true, Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
			return a.getConfigValue(args[0])
		}},
		&cobra.Command{Use: "set KEY VALUE", Aliases: []string{"s", "se"}, Hidden: true, Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
			return a.setConfigValue(cmd.Context(), args[0], args[1])
		}},
		&cobra.Command{Use: "unset KEY", Aliases: []string{"u", "un", "uns", "unse"}, Hidden: true, Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			return a.unsetConfigValue(cmd.Context(), args[0])
		}},
	)
	cmd.AddCommand(&cobra.Command{Use: "edit", Aliases: []string{"e", "ed", "edi"}, Short: "Open the config file in an external editor", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		path := config.SelectedPath(a.ConfigFile)
		c, e := config.Load(path)
		if e != nil {
			c = config.Defaults(path)
		}
		return config.EditFile(cmd.Context(), path, func(draft string) error {
			return a.launchEditor(cmd.Context(), c, draft)
		})
	}})
	themes := &cobra.Command{Use: "themes", Hidden: true, Short: "List CLI and TUI color themes", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		for _, scheme := range theme.List() {
			if _, err := fmt.Fprintf(a.Out, "%s\t%s\n", scheme.ID, scheme.Description); err != nil {
				return err
			}
		}
		return nil
	}}
	cmd.AddCommand(themes)
	for _, setting := range append(config.Settings(), config.ReadOnlySettings()...) {
		cmd.AddCommand(a.configSettingCommand(setting))
	}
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

func (a *App) getConfigValue(key string) error {
	c, err := a.config()
	if err != nil {
		return err
	}
	value, err := config.Get(c, key)
	if err != nil {
		return UsageError{err}
	}
	if text, ok := value.(string); ok {
		return a.printValue(text)
	}
	return json.NewEncoder(a.Out).Encode(value)
}

func (a *App) setConfigValue(ctx context.Context, key, value string) error {
	path := config.SelectedPath(a.ConfigFile)
	if err := config.ValidateText(path, key, value); err != nil {
		return UsageError{err}
	}
	if err := config.SetContext(ctx, path, key, value); err != nil {
		return err
	}
	a.warnConfigEnvironmentOverride(key)
	return nil
}

func (a *App) unsetConfigValue(ctx context.Context, key string) error {
	if config.IsReadOnly(key) {
		return usage("setting %q is read-only. The TUI maintains its value", key)
	}
	if !slices.ContainsFunc(config.Settings(), func(setting config.Setting) bool { return setting.Key == key }) {
		return usage("unknown key %q", key)
	}
	if err := config.UnsetContext(ctx, config.SelectedPath(a.ConfigFile), key); err != nil {
		return err
	}
	a.warnConfigEnvironmentOverride(key)
	return nil
}

func (a *App) warnConfigEnvironmentOverride(key string) {
	for _, override := range config.EnvironmentOverrides() {
		if override.Key == key {
			name := strings.TrimPrefix(override.Source, "env ")
			_, _ = fmt.Fprintf(a.Err, "%s remains overridden by %s\n", key, name)
			return
		}
	}
}

func (a *App) configSettingCommand(setting config.Setting) *cobra.Command {
	name := strings.NewReplacer(".", "-", "_", "-").Replace(setting.Key)
	readOnly := config.IsReadOnly(setting.Key)
	command := &cobra.Command{
		Use:   name,
		Short: setting.Label,
		Long:  setting.Help,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				if readOnly && (args[0] == "set" || args[0] == "unset") {
					return usage("setting %q is read-only. The TUI maintains its value", name)
				}
				return unknownSubcommand(cmd, args)
			}
			return cmd.Help()
		},
	}
	if name != setting.Key {
		command.Aliases = []string{setting.Key}
	}
	if readOnly {
		command.Short += " (read-only)"
		command.Long += ". The TUI maintains this read-only setting."
	}
	command.AddCommand(&cobra.Command{
		Use:   "get",
		Short: "Print the current value",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.getConfigValue(setting.Key)
		},
	})
	if !readOnly {
		set := &cobra.Command{
			Use:   "set VALUE",
			Short: "Save a new value",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return a.setConfigValue(cmd.Context(), setting.Key, args[0])
			},
		}
		set.ValidArgs = append(set.ValidArgs, setting.Options...)
		if setting.Key == "theme" {
			set.ValidArgs = theme.AcceptedNames()
		}
		command.AddCommand(set, &cobra.Command{
			Use:   "unset",
			Short: "Remove the saved value",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return a.unsetConfigValue(cmd.Context(), setting.Key)
			},
		})
	}
	if len(setting.Options) > 0 {
		list := &cobra.Command{
			Use:   "list",
			Short: "List available values",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				if setting.Key == "theme" {
					return a.writeThemeList()
				}
				for _, value := range setting.Options {
					if _, err := fmt.Fprintln(a.Out, value); err != nil {
						return err
					}
				}
				return nil
			},
		}
		command.AddCommand(list)
	}
	return command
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
		client := syncgit.Client{Store: s, Timeout: c.Git.CommandTimeout()}
		hasOrigin, e := client.HasOrigin(cmd.Context())
		if e != nil {
			return e
		}
		if e = client.Sync(cmd.Context(), message, false); e != nil {
			return e
		}
		if !hasOrigin {
			_, e = fmt.Fprintln(a.Out, "Local Git history saved; add origin to enable remote sync")
		}
		return e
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
	var check, dryRun, jsonOutput bool
	var releaseVersion string
	u := &cobra.Command{Use: "update", Short: "Check and install GitHub releases", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		checkOnly := check || dryRun
		if !checkOnly && releaseVersion == "" && !update.ValidVersion(Version) {
			return usage("development binary requires --version for replacement")
		}
		if cmd.Flags().Changed("version") && !update.ValidVersion(releaseVersion) {
			return usage("--version must be MAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH")
		}
		result, release, e := a.updater.Check(cmd.Context(), Version, releaseVersion)
		if e != nil {
			return e
		}
		if !jsonOutput {
			if _, e = fmt.Fprintf(a.Out, "current: %s\nlatest: %s\navailable: %t\n", termtext.Line(result.Current), termtext.Line(result.Latest), result.Available); e != nil {
				return e
			}
		}
		installed := !checkOnly && result.Available
		if installed {
			if e = a.updater.Install(cmd.Context(), release); e != nil {
				return e
			}
		}
		if jsonOutput {
			return json.NewEncoder(a.Out).Encode(struct {
				update.CheckResult
				Installed bool `json:"installed"`
			}{result, installed})
		}
		if installed {
			_, e = fmt.Fprintln(a.Out, "installed", termtext.Line(release.Tag))
			return e
		}
		return nil
	}}
	u.Flags().BoolVar(&check, "check", false, "check without replacing binary")
	u.Flags().BoolVar(&dryRun, "dry-run", false, "alias for --check")
	u.Flags().BoolVar(&jsonOutput, "json", false, "print structured update status")
	u.Flags().StringVar(&releaseVersion, "version", "", "install one release tag")
	a.Root.AddCommand(u)
}

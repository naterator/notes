# <img src="assets/logo.svg" alt="notes" width="364">

[![CI](https://github.com/naterator/notes/actions/workflows/ci.yml/badge.svg)](https://github.com/naterator/notes/actions/workflows/ci.yml) [![Latest release](https://img.shields.io/github/v/release/naterator/notes?label=release&color=cba6f7)](https://github.com/naterator/notes/releases/latest)

`notes` is a Go CLI and terminal editor for Markdown notes and daily journals. You can tag your notes, and they stay as ordinary files in a Git repository.

- The CLI commands work in pipes. You can create, find, list, edit, move, and delete notes.
- Daily journals with Activities, Actions, and Notes sections.
- The borderless TUI opens a wide note picker over the editor and tag tree. Sort notes A–Z or newest first, and pick Traditional or Vim-style keys.
- You can sync with Git automatically, pick a theme, and update the binary when you’re ready.

![Notes terminal walkthrough showing Markdown editing, search, nested tags, and local Git history](assets/demo.gif)

[Dark editor screenshot](assets/editor-dark.png) · [Light editor screenshot](assets/editor-light.png)

[Replayable terminal recording](assets/demo.cast) · [Recording script](scripts/record_demo.py)

## Install

This downloads the latest binary for macOS or Linux on amd64 or arm64.

```sh
curl -fLo notes "https://github.com/naterator/notes/releases/latest/download/notes-$(uname -s | tr A-Z a-z)-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"
chmod +x notes
sudo mv notes /usr/local/bin/
```

The release workflow builds the following binaries. Choose `notes-OS-ARCH` or the matching archive. On Windows, extract `notes.exe` from the ZIP or rename the raw `.exe` to `notes.exe`. Each binary and archive has a SHA-256 sidecar. [Downloads](https://github.com/naterator/notes/releases/latest)

| OS | Architectures |
| --- | --- |
| macOS, Windows, FreeBSD, NetBSD, OpenBSD | amd64, arm64 |
| Linux | amd64, arm64, ARMv7 |
| DragonFly BSD, illumos, Plan 9, Solaris | amd64 |

The Linux binaries are static. The release workflow tests amd64 and arm64 on Ubuntu 22.04 with Git and trusted CA certificates installed. The Plan 9 build is CLI-only.

## Build from source

You’ll need Git and Go 1.27.5 or newer.

```sh
git clone https://github.com/naterator/notes.git
cd notes
go build -trimpath -o notes ./cmd/notes
./notes version
sudo install -m 0755 notes /usr/local/bin/notes
```

For a Linux release-compatible static build, use `CGO_ENABLED=0 go build -trimpath -o notes ./cmd/notes`.

Command handlers and the executable entry point live in `cmd/notes/`. The CLI and terminal editor share Markdown storage, journal, tag, and query code in `pkg/notebook/`. App-specific code for the terminal UI, Git sync, settings, and updates lives in `internal/`.

### Go package support

Import `github.com/naterator/notes/pkg/notebook` to read, edit, and query a Markdown notebook. Native CI tests the package on macOS and Linux (amd64 and arm64) and Windows (amd64). The lock tests on these systems exercise cross-process contention and reacquisition after the holder exits. The other release targets are checked by cross-building.

## Set up

- Settings: `${XDG_CONFIG_HOME:-$HOME/.config}/notes/config.toml`.
- Notes: `${XDG_CONFIG_HOME:-$HOME/.config}/notes/repo` by default; use `--repo`, `NOTES_REPO`, or `notes config repo set PATH` to change it.
- Run `notes init` to initialize the configured directory as a Git repository. If the directory doesn’t have a Git repository yet, `notes tui` asks before creating one. Just press Enter if you want to exit. If you already have Markdown in that directory, it stays where it is and you can read it before setup. If a command would write notes before setup, it prints the matching `notes init` command.

If you want to sync your notes, add an origin remote.

```sh
repo="${XDG_CONFIG_HOME:-$HOME/.config}/notes/repo"
notes --repo "$repo" init
git -C "$repo" remote add origin YOUR_REMOTE_URL
```

Git commits need `user.name` and `user.email`. Without an origin, Notes keeps commits in the local notebook. Add a reachable origin to sync those commits to a remote. You can turn off automatic commits and sync with `notes config git-auto-sync set false`. Manual `notes sync` is still available.

### Environment variables

| Variable | Effect |
| --- | --- |
| `XDG_CONFIG_HOME` | Absolute base directory for the default settings file and notebook. Defaults to `~/.config`. |
| `NOTES_CONFIG` | Selects the settings file. `--config` takes precedence. |
| `NOTES_REPO` | Overrides the saved `repo` setting. `--repo` takes precedence. |
| `NOTES_THEME` | Overrides the saved theme. `--theme` takes precedence. |
| `NOTES_COLOR` | Overrides the saved color policy with `auto`, `always`, or `never`. `--color` takes precedence, and `--no-color` disables color. |
| `NO_COLOR`, `TERM` | In `auto` mode, a nonempty `NO_COLOR` value or `TERM=dumb` disables color. |
| `XDG_STATE_HOME` | Absolute base directory for user-level state. Defaults to `~/.local/state`. Notes stores sync receipts, recovery bundles, and recent selections under its `notes` directory, outside the default notebook. |
| `VISUAL`, `EDITOR` | External editor command when the saved `editor` list is empty. `VISUAL` is tried first. |

Relative paths in the saved `repo` setting resolve beside the settings file. Relative paths supplied through flags or environment variables resolve from the current directory. Use `notes config render` to inspect the effective settings.

## Quick start

```sh
notes init
note=$(notes new "Release checklist" --category work)
printf '# Release checklist\n\nDone.\n' | notes edit "$note" --stdin
notes tags set "$note" planning/release
notes list --tag-prefix planning --relative
notes tags --tree --counts
notes find release --note "$note" --matches
notes tui "$note"
```

Use `.` for the notebook root in `--category` or `default_category`. A trailing slash is optional, so `work/` and `work` select the same category.

Use `/` to nest tags. For example, `planning/release` appears under `planning` in the TUI tree and in `notes tags --tree`.

Tags in Markdown start with `#` followed by a letter or number. The rest of each path segment can contain letters, numbers, underscores, and hyphens. Bare `#42` and `#fff` are tags. Write `\#fff` or put the color in inline code to keep it out of the index. YAML front matter is skipped when scanning for tags.

## Commands

- `notes init` initializes the local Git repository and prints its path. It also accepts the global `--repo` and `--config` options.
- `notes new "Idea" --tag inbox` creates a note and prints its path. Generated filenames keep Unicode letters, numbers, and accents from the title. Add `--category work`, `--path work/idea.md`, `--template FILE`, or `--stdin` as needed.
- An explicit `--path` selects the destination directory even when `--category` is also set. Notes tries that directory’s `.template.md`, then the notebook-root `.template.md`. Both must be regular files inside the notebook. An explicit `--template FILE` takes precedence and can select an external file.
- `notes show NOTE` prints exact Markdown. `notes edit NOTE` opens the TUI unless you’ve configured an external editor. Use `notes edit NOTE --stdin < revised.md` to replace the entire note with exact Markdown from stdin.
- `notes list` (also `l`, `li`, `lis`, and `ls`) shows `base: REPO/` and repository-relative paths without a leading slash in a terminal. Each entry can be used with `notes delete NOTE`. In a pipeline it prints absolute paths. Notes are ordered by last modified time, newest first by default. `notes find QUERY` also prints paths, keeping its path order and search behavior. Use `--tag` for exact tags, `--tag-prefix` for a tag and its descendants, or `--untagged`. Both commands also accept `--category`, `--sort`, `--reverse`, `--limit`, `--relative`, `--print0`, `--json`, and `--long`. Use `notes find QUERY --note NOTE --matches` to print every matching source line with its line number, including in CRLF files. A title-only match prints zero lines but still counts toward `--limit`. Add `--regex` for a regular expression.
- Bare `notes list` is equivalent to `notes list --sort modified --reverse`. Any explicit `--sort` or `--reverse` disables that default: `--sort modified` lists oldest first, `--reverse` alone reverses path order, and `--reverse=false` alone sorts by path. Scripts that depend on the previous ascending relative-path order should pass `--sort path`. `--sort title-ignore-case` compares Unicode lowercase titles and breaks ties by note ID; `--sort title` keeps case-sensitive ordering. `--sort category --reverse` keeps the existing reversed category order.
- Category paths use `/` separators. The repository root is `.` and a trailing `/` is ignored, so `--category .` selects root notes and `--category work/` selects `work` and its descendants. Hidden, parent, empty, absolute, and backslash-containing components remain invalid.
- `notes tags`, `notes tags add NOTE TAG...`, and `notes tags remove NOTE TAG...` manage `#tags` in Markdown. Use slash-separated tags such as `planning/release`; `notes tags --tree --counts` shows the sidebar’s tag counts, including ancestors. `notes tags set NOTE TAG...` replaces the tag set. Pass `--yes` to remove omitted tags. Notes reuses a leading `Tags:` line, including after front matter. It takes the display title from a leading, top-level H1 (ATX or Setext), falling back to the filename. New tag metadata goes just below that heading or at the start of the note body. Removing a tag deletes its token from the managed `Tags:` line. In inline prose it removes the hash and keeps the word. Code, URLs, and escaped hashes are ignored.
- `notes move NOTE DESTINATION` (`mv`), `notes delete NOTE --yes` (`rm`), and `notes categories` (`cats`) manage files and folders. `notes delete NOTE` prompts in a terminal and requires `--yes` in a pipeline.
- Moving notes requires hard-link support. The source and destination must be on the same filesystem.
- `notes journal` ensures today's journal exists and prints its path. Use `--date YYYY-MM-DD` for another day. `notes journal add "Reviewed notes" --section actions --tag work` appends an entry. Timestamped entries use the time of writing in the configured journal timezone, including when added to an earlier date. Actions omit the clock time.
- `notes sync` (`save`) commits pending Markdown and syncs it with `origin` when one is configured. `notes sync status` reports the local branch, dirty notes, tracking state, and blockers without network access. Use `--json` for structured `blockers`. Unavailable tracking counts and legacy unscoped sync receipts are reported as unknown.
- Run `notes config` to browse settings or `notes config OPTION` for help on one option. Use `get` to read its effective value, `set VALUE` to save a preference, `unset` to remove it, and `list` to see choices where available. `notes config render` shows all effective settings. `notes config path` and `notes config edit` work with the TOML file. The original `get KEY`, `set KEY VALUE`, and `unset KEY` forms still work in scripts.
- `notes tui` opens the terminal interface. Without a note, it starts in the all-notes picker. Use `notes update --check` to check for updates and `notes completion SHELL` to generate shell completions.
- `notes version`, `notes --version`, `notes -v`, and `notes -V` print the version as `notes X.Y.Z`. Use `notes version --json` for the version, commit, and build date.
- Top-level commands accept short prefixes: `notes c` for categories, `co` for config, `com` for completion, `l` for list, `s` for show, and `sy` for sync. Other commands use `d`, `e`, `f`, `h`, `i`, `j`, `m`, `n`, `ta`, `t`, `u`, or `v`; longer prefixes work too.
- Nested commands also accept unambiguous prefixes, such as `notes co rend`, `notes j a`, `notes ta rem`, and `notes sy stat`.

With `--matches`, `--regex` is evaluated independently against each real source line and the title. `^` and `$` anchor to line boundaries for LF and CRLF files, empty lines match where they exist, and a final newline does not add a row. `--limit` applies after line filtering. Without `--matches`, `--regex` keeps whole-note matching.

Before deleting, Notes writes and verifies an exact-byte recovery copy outside the notebook, even for notes Git has never committed. It prints the recovery folder path on stderr after the delete and leaves stdout empty. Recovery folders live under `${XDG_STATE_HOME:-$HOME/.local/state}/notes/recovery` and are kept until you remove them manually. Restore a deleted note with `:restorenote` in the TUI and enter that folder. If the original path is occupied, choose an unused destination.

Notebook-wide commands return healthy notes when a file cannot be read. They report skipped paths on stderr. Reading an affected note directly returns an error. Terminal summaries show control characters as visible symbols. Use `show` for the exact Markdown.

Note writes flush file contents. On systems that support directory sync, Notes also attempts to flush the parent directory after creating or replacing a note. Directory flushes are best effort after publication.

The TUI keeps skipped-file diagnostics available after opening notes, refreshing, or syncing through `Ctrl+G w` or `:warnings`.

For pipelines, path output has no color or headers. Use `--print0` for names with whitespace or newlines:

```sh
note=$(notes new "Quick thought" --tag inbox)
notes show "$note"
notes find 'thought' --print0 | xargs -0 -n 1 cat
```

`new --stdin` and `journal add --stdin` read prose from stdin. Invalid arguments or flag values exit with code 2. Configuration-file and operational failures exit with code 1. If the note saves but automatic sync fails, the command exits with code 3. Retry `notes sync` instead of repeating the write. Run `notes --help` or `notes COMMAND --help` for all flags.

## Terminal editor

- On first launch, Vim is preselected; choose Vim or Traditional (nano-like). The choice is saved as `tui.editor_mode`.
- Run `notes config tui-default set true` or enable **TUI by default** in Settings to open the TUI with bare `notes` in an interactive terminal. The preference is off by default. Bare `notes` shows help in pipelines, and explicit subcommands work as usual.
- The sidebar lists All notes and Untagged separately from real tags named `#all` and `#untagged`, followed by alphabetical tag paths. Focus and selection remain visible without color, and the Tags / notes pane title shows the active order, `Title A–Z` or `Newest`.
- Notes opens a wide note picker over the editor and tree instead of a permanent search bar. Open the all-notes picker with `Ctrl+G a`, `Ctrl+G /`, `Ctrl+G 1`, `Ctrl+G o`, `:search`, `/` in the tree, `Ctrl+W k` in navigation, or `Space Space` / `Space a` with the default leader. The query is focused immediately. `notes tui` with no note opens this picker at startup; `notes tui NOTE` and TUI-backed `notes edit NOTE` start with the editor focused.
- Type words in any order; every term must match, and double quotes keep a phrase contiguous within one field. Terms may match the title, relative path, or body. Best match ranks exact whole-title or path matches first, then title prefixes, path prefixes, other literal title/path matches covering every term, body matches, and finally fuzzy title/path fallback. Note rows show the title and a right-aligned modified date, moving the date into the selected note details on narrow terminals; the selected note shows its relative path and an excerpt when available. A leading `#`, `>`, `@`, or `:` switches to tags, commands, active-note headings, or Ex commands; quote the marker to search for it literally. A plain query searches notes and never runs a command.
- In the picker, typing edits the query immediately. ↑/↓, `Ctrl+N/P`, `Ctrl+J/K`, and page keys move the highlight; Tab completes. Enter opens the highlighted note, `Ctrl+T` reveals it in the tree without opening it, and Esc closes the whole picker back to the same draft and position. With no matches the picker says so and Enter does nothing. A picker opened from a tag group shows a `[#tag ×]` scope; Backspace at the start of an empty query or clicking × widens it to all notes. Tags include their descendants, and Untagged shows only notes without tags.
- With an empty query, the all-notes picker starts with Newest first, while a tag or Untagged picker follows the saved tree order (Title A–Z by default). Typed queries start at Best match. `Ctrl+R` cycles Best match → Newest → A–Z → Best match when there is a query, and toggles Newest ↔ A–Z when there is none. Picker order is temporary for that picker, never changes settings, and resets on the next open.
- Notes inside each expanded tree group sort by `tui.tree_sort`: `title` (default, Title A–Z ignoring case, then note ID) or `modified` (Newest first by file modification time, then folded title and ID, with missing times last). Toggle and save the preference immediately with `Ctrl+G z` or `Space z` with the default leader, the **Sort notes in tree** command palette action, or Settings. There is no bare `s` binding in the tree. The selected note stays in its group and the order survives restart; a failed save or external config change keeps the previous order and shows an error. From the CLI use `notes config tui-tree-sort get`, `set title`, `set modified`, `list`, or `unset`.
- When you quit the TUI, Notes saves the selected tag and open branches for the next launch. The config file stores one tag path in `tui.tree_selected` and comma-separated paths in `tui.tree_expanded`, for example `group:all,work,work/project`. Use `group:all` and `group:untagged` for the built-in groups. Those two values remain read-only in the CLI; `tui.tree_sort` is the writable tree-order preference. Use `notes config tui-tree-selected get` and `notes config tui-tree-expanded get` to inspect saved tree state.
- The editor and tree use the rows the old search bar reserved. Focus the tree to widen it to visible labels up to the space the terminal can spare; the editor stays at full brightness and the unfocused sidebar dims. The logo appears in the notes picker header when space permits, including at startup, with the text mark as fallback.
- `notes tui` with no note opens the all-notes picker at startup with notes ordered newest first and the logo; Esc leaves a usable tree with a new-note hint. With an empty notebook, press Enter in the picker to create the first note. `notes tui NOTE` and TUI-backed `notes edit NOTE` start with the editor focused. Braces mark the focused pane or field, and the footer shows its mode; both cues remain visible without color.
- `Ctrl+G` opens the action leader in every mode. Hold it open to see the shortcuts for notes, panes, sync, settings and help. `Space` opens the same leader in navigation modes. Set `tui.leader` to `backslash` or `off` to use Space as a Vim motion. Use `Ctrl+G q` to save, sync and quit.
- **Markdown view** in Settings has three choices. `rendered` renders formatting away from the cursor row and colors editable syntax on the cursor row. `highlighted` colors the Markdown source without changing its columns. `source` draws literal Markdown. Selections show the source, and notes larger than 256 KiB use source view. Run `:markdown` to cycle views for the session, or set one with `notes config tui-markdown-view set VIEW`. Inactive links in `rendered` show their label and a compact host hint and occupy only the rows their visible text wraps to; moving the cursor onto the line shows the full source link for editing and collapses it again on leaving.
- Fenced code with a known language gets syntax colors in rendered and highlighted views. Set `tui.code_highlighting = false` or turn off **Code highlighting** in Settings to keep code blocks plain on their background band.
- Use `Ctrl+W h/j/k/l` to move focus by direction; `Ctrl+W k` opens notebook search, `Ctrl+W w/W` cycles the editor and tree, and `Ctrl+W p` returns to the previous pane. `Tab` and `Shift+Tab` cycle the editor and Tags / notes pane. While you type in the editor, Tab inserts a tab.
- `?` searches backward in Vim Normal mode, opens help in other navigation views, and types `?` during text entry. `Ctrl+G h` always opens help. In the editor, Vim Normal `/` and `?` search within the open note and `*` and `#` search for the word under the cursor; `Ctrl+G f` opens local find in either key style. Notebook search is separate; `/` in the tree or `Ctrl+W k` opens the notes picker.
- Open the general palette with `Ctrl+G p` from any pane, `Space p` with the default leader, or `Ctrl+P` with Traditional keys outside the tree. In Vim Normal mode, `:` starts an Ex command. The general palette keeps commands, notes, tags, and recent notes; `#`, `>`, `@`, and `:` switch to tags, commands, active-note headings, and Ex commands, and a quoted leading marker searches literally. Use arrows, `Ctrl+N/P`, `Ctrl+J/K`, or page keys to select; Enter opens or runs, Tab completes, `Ctrl+T` reveals a note in the tree, and Esc closes. `Ctrl+R` changes only the note results. Existing commands such as `:w`, `:e NOTE`, `:%s/old/new/g`, `:q`, `:wq`, `ZZ`, and `:noh` keep working.
- The tree follows the open note. On a group, Enter or `o` opens its scoped note picker even when folded; `l`/→ expands inline and `h`/← folds it. On a note, Enter, `o`, or `l`/→ opens it. Clicking a tag disclosure arrow folds it, clicking the tag label opens its picker, and in the picker the whole note row is clickable (double-click opens it). Use `z o/c/a` to open, close, or toggle a fold, and `z R/M` to open or close every fold. Tree actions use the selected note, and editor actions use the open note. `Ctrl+G l` copies a Markdown link. New notes start with the cursor ready for typing below the title and managed tags.
- `Ctrl+G u` (or `Space u` with the default leader) duplicates the active note. Enter a new title in the prompt; Enter creates the copy and Esc cancels. The copy goes beside the original with a generated timestamped name, keeps the body, tags, front matter, BOM, and line endings, and changes only the leading H1 or adds one if missing. `:duplicate` and the command palette open the same prompt.
- In the tree, press `V` to select rows. Move with `j/k`, `gg`, or `G` to extend the selection. Use `Ctrl+G t` for bulk tags, `Ctrl+G m` to move or rename, and `Ctrl+G d` to review a deletion. Bulk tags take `+tag` and `-tag`. When moving several notes, enter a destination directory. While a visual range is active, sorting waits until you finish or cancel it; a refresh that reorders rows keeps the same selected notes or clears the range with a notice.
- A confirmed deletion makes exact-byte recovery copies outside the notebook, even for notes Git has never committed. Run `:restorenote` and enter the recovery folder shown in the deletion result. If the original path is occupied, press `r` in the restore result to enter an unused path. The result lists completed and pending notes so you can retry the remaining work.
- In Vim normal mode, `gg` and `G` jump to the first and last line, and `42G` or `:42` jumps to line 42 (`:$` to the last). Move with `h/j/k/l`, `w/b/e` and `W/B/E`, `0/^/$`, `|`, `{`/`}` for paragraphs, `+`/`-`/`_`/Enter for lines, and `Ctrl+F/B/D/U`. `f/F/t/T` and a character find it on the line, and `;` and `,` repeat the search.
- Edit with `i/a/I/A/o/O`, `x/X`, `s/S`, `r`, `~`, `J`, `D/C/Y`, and the operators `d`, `c`, `y`, `>` and `<` followed by a motion, such as `dd`, `cw`, `dt)`, `y}` or `dgg`. Use `ciw` to change the inner word and `diw` to delete it. `R` enters Replace mode. `>>` and `<<` indent by two spaces. Use `p/P` to put, `u` to undo, `Ctrl+R` to redo and `.` to repeat common edits. In Insert mode, `Ctrl+W` deletes the previous word and `Ctrl+U` deletes back to the indent.
- `v/V` select characters or lines and show the selected text in reverse video. In a selection, `d/x`, `c/s`, `y` and `p/P` act on the selected text, `D/X`, `C/S/R` and `Y` on whole lines, `>`/`<` indent, `J` joins, `u/U/~` change case, `r` replaces each character, and `o` jumps to the other end. Other editing keys are ignored until you leave the selection, and `gv` selects the last selection again.
- Use `ma` to set a mark, `'a` to jump to its line, and a backtick followed by `a` to jump to its column. `Ctrl+O` and `Ctrl+I` move through the jump list. Some terminals encode Ctrl+I as Tab, so the command palette also exposes the newer-jump action. `g;` and `g,` move through changes, and `gi` resumes the last insertion. `Ctrl+A/X` increments or decrements a number, and `gJ` joins lines while preserving indentation. Use `qa`, `q`, `@a`, and `@@` to record, stop, play, and replay a macro.
- In Vim Insert mode, `Ctrl+N` and `Ctrl+P` complete a word using the current note. Press them again to cycle candidates.
- In Vim Normal mode, `Ctrl+V` or `Ctrl+Q` starts a rectangular selection. Use `I` to insert at its left edge or `A` to append at its right edge. Type on the first row and press Esc to apply the text across the selected rows.
- `/` and `?` open a search field in the footer in Vim Normal mode. `Ctrl+G f` opens the same field with either key style. The cursor moves to the next match as you type. Enter accepts the search, Esc restores your position, and the arrow keys recall recent searches. `*` and `#` search for the whole word under the cursor. `n` repeats in the original direction, and `N` goes the other way. `tui.search_case` accepts `smart`, `ignore`, or `match`. `\c` and `\C` override case for one pattern.
- Use `g*` and `g#` to match the word as a substring. Use `\zs` and `\ze` to mark the start and end of the highlighted match, or a suffix such as `/plan/e` to put the cursor on its last character.
- The command line accepts Vim commands such as `:w`, `:e NOTE`, `:%s/old/new/g`, and `:noh`. `:q` refuses unsaved edits. `:wq` and `ZZ` save and quit, and `:q!` and `ZQ` quit and discard unsaved edits. You can still type words such as `scan warnings` to find a command in the palette.
- In Vim Normal mode, use `gf` to open a Markdown note linked under the cursor and `gx` to open an HTTP, HTTPS, or `mailto:` link. Copied Markdown links use a leading `/` for notebook-root destinations and open that note from any folder. Ordinary relative links try the current note's folder first, then the notebook root. Over SSH, `gx` copies the URL through the terminal clipboard.
- Vim registers include `"a` through `"z`, `"0` for the last yank, `"_` to discard text, and `"+` and `"*` for the system clipboard. Notes sends clipboard copies with OSC 52 and also uses a local helper when available. `tui.clipboard` accepts `auto`, `osc52`, or `off`. `tui.yank_to_clipboard` sends Vim yanks and deletes to the clipboard, and defaults to `false`.
- Drag across editor text to select and copy it without changing the Vim registers. Double-click selects a word and triple-click selects a line. Set `tui.mouse = false` to let the terminal handle mouse input. Use Shift-drag to select terminal text in Ghostty, kitty, or WezTerm, and Option-drag in iTerm2. In tmux, cursor shapes use the outer terminal's `Ss` and `Se` capabilities, and OSC 52 copies depend on `set-clipboard`. Enable application clipboard access in iTerm2 for OSC 52 copies.
- Traditional mode supports arrows, selection, `Ctrl+A/E`, `Ctrl+K/U`, and `Ctrl+O`. `Ctrl+_` undoes an edit group while you stay in ENTRY mode. `Ctrl+Z` suspends Notes on terminals with job control.
- A terminal paste in Vim Normal mode inserts the clipboard text as a single undoable edit.
- Notes keep their existing line endings. New lines from the TUI, tag edits and journal entries use the ending most of the note already uses, or LF when it has no line breaks. The TUI shows control characters as symbols such as `␛` and `␍` without changing them, so a note that uses only bare CR line breaks (classic Mac) appears as one line.
- If Git sync holds the notebook lock, autosave waits while you keep typing. Actions that save before proceeding, such as opening a different note, finish after the current edits are safely saved. Press Ctrl+C to cancel a pending action.
- The TUI edits files up to 2 MiB. Configure an external editor to use `notes edit NOTE` for larger files. Undo and redo each retain up to 8 MiB of snapshot data. Saves check the revision read when the note opened. A clean buffer picks up external edits during idle checks, refresh and sync. If a save fails, press `Ctrl+X` in the dialog to write a private Markdown draft and exit. Notes prints its path after closing the editor. New drafts record the original notebook, note ID, and revision. Give the printed path to `:restorenote` to recover the draft, using an unused destination if the original still exists. Drafts live under `${XDG_STATE_HOME:-$HOME/.local/state}/notes/recovery`. If the draft cannot be written, the editor keeps your buffer open.

### Differences from Vim

- `Ctrl+G` is the Notes leader in every mode. In Normal mode the footer also shows the file name, position, and word count while the leader waits.
- `Ctrl+S` saves the active note. Use `Ctrl+W w` and `Ctrl+W W` for pane cycling in the Vim editor.
- `:new` creates a note, `:duplicate` copies the active note with a new title, `:tags` edits note tags, and bare `:find` searches the current note. `:find NAME` opens a matching note.

## Settings and sync

- The `default` theme follows the terminal background and uses `default-dark` if the terminal does not reply. Set `default-dark` or `default-light` to keep one palette, or `arctic` for the original blue-gray palette. The other qbitctl themes are `ocean`, `forest`, `amber`, `rose`, `violet`, `mono`, `tookie`, `dracula`, `solarized`, `gruvbox`, `catppuccin`, `high-contrast`, `paper`, `midnight`, `terminal`, and `sunset`.
- `mocha` and `frappe` preserve the original Notes palettes. `history` also selects the previous Notes default, Mocha. Existing `catppuccin-mocha` and `catppuccin-frappe` settings still work. The previous Notes versions of `midnight`, `ocean`, `rose`, and `terminal` are available as `notes-midnight`, `notes-ocean`, `notes-rose`, and `terminal-native`.
- Run `notes config theme list` to preview color swatches, `notes config theme get` to see the active theme, or `notes config theme set NAME` to save one. Try a theme for one launch with `notes --theme NAME tui`. Sync and autosave defaults are `git.auto_sync = true`, `git.max_interval = "5m"`, and `tui.autosave_delay = "5s"`.
- From a source checkout, run `go run ./scripts/theme_preview -all` to see the same Markdown sample in every theme.
- Open interactive settings with `Ctrl+G c` or `:settings`. Search grouped settings, press Enter to edit/save one value, and use `Ctrl+R` to remove its saved preference. **Sort notes in tree** offers `Title A–Z` and `Newest`. Esc cancels an edit or closes settings; `Ctrl+G h` shows help.
- `:themes` previews each theme as you browse. Press Enter to save it or Esc to go back to the theme you started with. Settings shows the saved values and where the active values come from, including environment variables and flags.
- Repository changes apply on the next launch and do not move notes. Editor keys, tree sort, colors, and future autosave and sync settings can change during the session. Selecting editor mode `ask` restores the prompt on the next launch. CLI and TUI setting changes preserve TOML comments and other settings. Use `notes config edit` to edit a draft of the full file. If the draft is invalid or the config changes while the editor is open, Notes keeps the original and reports where it saved the draft.
- Use `notes config render` for effective settings. Explicit flags override supported environment variables, which override TOML and defaults. `--theme`, `--color auto|always|never`, and `--no-color` control colors.
- With automatic sync enabled, Notes checks for work after CLI writes and when leaving the TUI with saved edits. The TUI also syncs once in the background each time it opens, even if the notebook synced recently. After that, a recent per-notebook sync receipt defers the next remote poll. Automatic sync keeps running while Settings, help or the command palette is open, and waits for other dialogs. Without an origin, Notes records local Git history and the TUI periodically checks for a newly added origin. Manual sync runs immediately. To sync at a set time while Notes is closed, schedule `notes sync` with your OS.
- Sync fetches the current branch’s configured remote branch from `origin`, commits pending Markdown, merges the fetched commit and pushes the verified revision. It records the successfully pushed commit separately for each notebook. A slow fetch or push leaves the notebook available for editing. Changes saved after the sync snapshot stay pending for the next run. If a merge conflicts, your local note commit is preserved. Resolve the conflict with Git and retry `notes sync`.
- Manual and automatic Git commands use `git.timeout` (30 seconds per command by default) and run without interactive prompts. Configure credentials in advance, for example with an SSH agent.
- Sync inherits Git's commit-signing settings for both note and merge commits. Set `git -C "$repo" config --local commit.gpgsign false` to disable signing for that notebook. A signer can prompt independently of Git, so configure it for unattended use if automatic sync is enabled.
- Sync leaves untracked `.DS_Store`, `Thumbs.db`, `desktop.ini`, Vim swap files (`.swp`, `.swo`, `.swn`), Emacs lock files (`.#name`), and backup files ending in `~` on disk. To keep an attachment locally, ignore it in Git. To share it, commit it yourself. If incoming Git changes would overwrite an ignored local file, sync stops before merging, names the affected path, preserves the local bytes, and leaves the sync receipt unchanged. Move the private copy aside and retry `notes sync`. Staged work, changed tracked attachments, and unresolved Git state still require your attention before sync.

## Updates

`notes update --check` (or `--dry-run`) checks [naterator/notes releases](https://github.com/naterator/notes/releases) without changing the binary. `notes update` installs a newer release. A development build needs `--version X.Y.Z` (or `vX.Y.Z`) to install a specific release.

Use `notes update --json` for a single result with the current version, release tag and URL, availability, and whether the binary was installed. Add `--check` to report availability without installing.

Before replacing the binary, Notes checks the downloaded asset’s SHA-256 and verifies GitHub’s signed release attestation against the repository, tag, and asset. Older releases without an attestation can still be downloaded manually. Use the same account or permissions you used to install Notes.

For a manual download from an immutable release, use GitHub CLI to verify the release and the exact file you downloaded. Set `tag` to the release tag and `asset` to your local path, including the archive extension if you downloaded an archive.

```sh
tag=1.3.0
asset=./notes-darwin-arm64.gz
gh release verify "$tag" --repo naterator/notes
gh release verify-asset "$tag" "$asset" --repo naterator/notes
```

## Build and release checks

Run `make ci` for the native checks, or run `make fmt-check`, `make vet`, `make test-race`, and `make smoke` individually. Use `make fmt` to format Go files. The smoke test uses Python 3, a pseudoterminal on Unix, and disposable notebooks and Git remotes. The test suite uses loopback HTTP fixtures for updater tests. [CI jobs](.github/workflows/ci.yml) · [Native smoke harness](scripts/smoke_native.py)

Run `make lint` with golangci-lint 2.15.0 to check for assignments whose values are never read. The existing CI checks cover vet, race tests, and native smoke.

Run `bash scripts/build.sh` to build and package the release targets into `dist/`. The packaged builds strip linker debug information with `-s -w` to reduce the download size. A source build without those flags retains debugging information.

Tag the commit that passed CI on `main` with a signed, annotated version tag. The draft workflow builds and checks the assets before attaching them to a GitHub release draft. Enable release immutability so GitHub signs the release and its assets. Publish the draft with Latest disabled, then mark it Latest once the published verification passes. [Draft workflow](.github/workflows/release.yml) · [Published verification](.github/workflows/release-verify.yml) · [GitHub’s release immutability settings](https://docs.github.com/en/code-security/how-tos/secure-your-supply-chain/establish-provenance-and-integrity/prevent-release-changes)

If GitHub misses a push trigger, dispatch CI on `main` and wait for it to pass on the signed release commit. Then dispatch **Draft release assets** with `use_manual_ci` enabled.

## License

- Source is BSD 3-Clause licensed; see [LICENSE](LICENSE). Color palettes: [Catppuccin](https://catppuccin.com/palette/), [Nord](https://www.nordtheme.com/docs/colors-and-palettes/), [Gruvbox](https://github.com/morhetz/gruvbox), and [Solarized](https://ethanschoonover.com/solarized/).

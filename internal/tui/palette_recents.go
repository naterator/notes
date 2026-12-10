//go:build !plan9

package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

const (
	paletteRecentLimit = 50
	palettePickLimit   = 50
)

// paletteRecentsState is intentionally small and JSON-friendly. Notes are
// stored as notebook IDs; picks map a normalized query to the chosen item ID.
// PickOrder makes pruning deterministic without relying on map iteration.
type paletteRecentsState struct {
	Version   int               `json:"version"`
	Notes     []string          `json:"notes"`
	Picks     map[string]string `json:"picks"`
	PickOrder []string          `json:"pick_order,omitempty"`
}

type paletteRecentsStore struct {
	mu     sync.Mutex
	path   string
	state  paletteRecentsState
	loaded bool
}

var paletteRecentsCache = struct {
	sync.Mutex
	stores map[string]*paletteRecentsStore
}{stores: make(map[string]*paletteRecentsStore)}

// newPaletteRecentsStore opens the state file for one canonical notebook.
// Missing and corrupt files are treated as an empty state, so startup never
// fails because a palette cache is unavailable.
func newPaletteRecentsStore(stateDir, notebook string) *paletteRecentsStore {
	store := &paletteRecentsStore{path: paletteRecentsPath(stateDir, notebook)}
	_ = store.Load()
	return store
}

// cachedPaletteRecents keeps palette filtering off the filesystem hot path.
// The cache is process-local UI state; the JSON file remains the source of
// truth across restarts and can still be loaded directly in tests or callers.
func cachedPaletteRecents(stateDir, notebook string) *paletteRecentsStore {
	path := paletteRecentsPath(stateDir, notebook)
	paletteRecentsCache.Lock()
	defer paletteRecentsCache.Unlock()
	if store := paletteRecentsCache.stores[path]; store != nil {
		return store
	}
	store := newPaletteRecentsStore(stateDir, notebook)
	paletteRecentsCache.stores[path] = store
	return store
}

func paletteStateDir(stateDir string) string {
	if stateDir != "" {
		return filepath.Clean(stateDir)
	}
	if xdg := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "notes")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".local", "state", "notes")
	}
	return filepath.Join(home, ".local", "state", "notes")
}

func canonicalPaletteNotebook(notebook string) string {
	if notebook == "" {
		return "default"
	}
	abs, err := filepath.Abs(notebook)
	if err == nil {
		notebook = filepath.Clean(abs)
	}
	if resolved, err := filepath.EvalSymlinks(notebook); err == nil {
		notebook = filepath.Clean(resolved)
	}
	return notebook
}

func paletteRecentsPath(stateDir, notebook string) string {
	canonical := canonicalPaletteNotebook(notebook)
	digest := sha256.Sum256([]byte(canonical))
	name := "palette-recents-" + hex.EncodeToString(digest[:]) + ".json"
	return filepath.Join(paletteStateDir(stateDir), name)
}

func emptyPaletteRecentsState() paletteRecentsState {
	return paletteRecentsState{Version: 1, Picks: make(map[string]string)}
}

func normalizePaletteRecentsState(state paletteRecentsState) paletteRecentsState {
	if state.Version <= 0 {
		state.Version = 1
	}
	if state.Picks == nil {
		state.Picks = make(map[string]string)
	}
	state.Notes = uniquePaletteIDs(state.Notes, paletteRecentLimit)
	// Normalize keys into a fresh map. Besides avoiding mutation while ranging,
	// this handles hand-written files whose query keys contain surrounding
	// whitespace or use a different case.
	normalizedPicks := make(map[string]string, len(state.Picks))
	rawQueries := make([]string, 0, len(state.Picks))
	for rawQuery := range state.Picks {
		rawQueries = append(rawQueries, rawQuery)
	}
	slices.Sort(rawQueries)
	for _, rawQuery := range rawQueries {
		item := state.Picks[rawQuery]
		query := normalizePaletteQuery(rawQuery)
		item = strings.TrimSpace(item)
		if query == "" || item == "" {
			continue
		}
		normalizedPicks[query] = item
	}
	state.Picks = normalizedPicks
	order := make([]string, 0, len(state.PickOrder))
	seen := make(map[string]struct{}, len(state.PickOrder))
	for _, query := range state.PickOrder {
		query = normalizePaletteQuery(query)
		if query == "" || state.Picks[query] == "" {
			continue
		}
		if _, ok := seen[query]; ok {
			continue
		}
		seen[query] = struct{}{}
		order = append(order, query)
	}
	// Older or hand-written files may contain picks without pick_order.
	missingOrder := make([]string, 0, len(state.Picks))
	for query := range state.Picks {
		missingOrder = append(missingOrder, query)
	}
	slices.Sort(missingOrder)
	for _, query := range missingOrder {
		if _, ok := seen[query]; !ok {
			order = append(order, query)
			seen[query] = struct{}{}
		}
	}
	if len(order) > palettePickLimit {
		for _, query := range order[palettePickLimit:] {
			delete(state.Picks, query)
		}
		order = order[:palettePickLimit]
	}
	state.PickOrder = order
	return state
}

func uniquePaletteIDs(values []string, limit int) []string {
	result := make([]string, 0, min(limit, len(values)))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
		if len(result) == limit {
			break
		}
	}
	return result
}

func normalizePaletteQuery(query string) string {
	return strings.ToLower(strings.TrimSpace(query))
}

// Load reads the state. Missing, unreadable and malformed files intentionally
// become an empty state and return nil; palette history is disposable UI state.
func (s *paletteRecentsStore) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

func (s *paletteRecentsStore) loadLocked() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		s.state, s.loaded = emptyPaletteRecentsState(), true
		return nil
	}
	var state paletteRecentsState
	if err := json.Unmarshal(data, &state); err != nil {
		s.state, s.loaded = emptyPaletteRecentsState(), true
		return nil
	}
	s.state, s.loaded = normalizePaletteRecentsState(state), true
	return nil
}

func (s *paletteRecentsStore) ensureLoadedLocked() {
	if !s.loaded {
		_ = s.loadLocked()
	}
}

func clonePaletteRecentsState(state paletteRecentsState) paletteRecentsState {
	copyState := state
	copyState.Notes = append([]string(nil), state.Notes...)
	copyState.PickOrder = append([]string(nil), state.PickOrder...)
	copyState.Picks = make(map[string]string, len(state.Picks))
	for query, item := range state.Picks {
		copyState.Picks[query] = item
	}
	return copyState
}

func (s *paletteRecentsStore) Snapshot() paletteRecentsState {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	return clonePaletteRecentsState(s.state)
}

func (s *paletteRecentsStore) RecentNotes() []string {
	return s.Snapshot().Notes
}

func (s *paletteRecentsStore) RememberedPick(query string) (string, bool) {
	state := s.Snapshot()
	item, ok := state.Picks[normalizePaletteQuery(query)]
	return item, ok && item != ""
}

func (s *paletteRecentsStore) Path() string { return s.path }

func (s *paletteRecentsStore) RecordNote(id string) error {
	if id == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	previous := clonePaletteRecentsState(s.state)
	s.state.Notes = append([]string{id}, s.state.Notes...)
	s.state.Notes = uniquePaletteIDs(s.state.Notes, paletteRecentLimit)
	if err := s.writeLocked(); err != nil {
		s.state = previous
		return err
	}
	return nil
}

func (s *paletteRecentsStore) RecordPick(query, item string) error {
	query, item = normalizePaletteQuery(query), strings.TrimSpace(item)
	if query == "" || item == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	previous := clonePaletteRecentsState(s.state)
	delete(s.state.Picks, query)
	s.state.PickOrder = append([]string{query}, s.state.PickOrder...)
	s.state.Picks[query] = item
	s.state = normalizePaletteRecentsState(s.state)
	if err := s.writeLocked(); err != nil {
		s.state = previous
		return err
	}
	return nil
}

// Prune removes IDs that no longer exist in the notebook. It accepts a
// predicate so callers can prune against an in-memory snapshot without making
// this backend depend on notebook.Store or Model.
func (s *paletteRecentsStore) Prune(exists func(string) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	previous := clonePaletteRecentsState(s.state)
	if exists == nil {
		exists = func(string) bool { return true }
	}
	notes := make([]string, 0, len(s.state.Notes))
	for _, id := range s.state.Notes {
		if exists(id) {
			notes = append(notes, id)
		}
	}
	s.state.Notes = uniquePaletteIDs(notes, paletteRecentLimit)
	for query, id := range s.state.Picks {
		if !exists(id) {
			delete(s.state.Picks, query)
		}
	}
	s.state = normalizePaletteRecentsState(s.state)
	if err := s.writeLocked(); err != nil {
		s.state = previous
		return err
	}
	return nil
}

func (s *paletteRecentsStore) writeLocked() error {
	s.state = normalizePaletteRecentsState(s.state)
	directory := filepath.Dir(s.path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(directory, ".palette-recents-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	// Syncing the directory makes the rename durable on filesystems that
	// support it. A platform may reject directory fsync; the atomic rename is
	// still complete and remains the important property for this cache.
	if directoryFile, err := os.Open(directory); err == nil {
		_ = directoryFile.Sync()
		_ = directoryFile.Close()
	}
	return nil
}

// Copyright 2026 Hans Kohlreiter
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/hk9890/task-manager/sdk/tasks/internal/env"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

// This file is the imperative shell for store resolution (CONFIG-SPEC §4–§5):
// the central registry (mapping.yaml), the public Resolve / Stores / InitCentral
// entry points, and the canonicalization that bridges the env/vfs seams to the
// pure matching helpers in resolve.go.

// registryFile is the on-disk shape of mapping.yaml (CONFIG-SPEC §3).
type registryFile struct {
	Version int             `yaml:"version"`
	Stores  []registryEntry `yaml:"stores"`
}

type registryEntry struct {
	Path  string `yaml:"path"`
	Store string `yaml:"store"`
}

// loadRegistry reads <croot>/mapping.yaml and validates it (CONFIG-SPEC §3): a
// missing file is an empty registry (not an error); a corrupt file, a malformed
// entry, an invalid store name, or a duplicate canonical path / store name is an
// error. home, the user's home directory, expands a leading ~ in entry paths for
// the uniqueness check (matching is lexical here; symlink canonicalization happens at use).
func loadRegistry(fs vfs.FS, croot, home string) ([]registryEntry, error) {
	data, err := fs.ReadFile(filepath.Join(croot, registryFileName))
	if err != nil {
		if vfs.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read registry: %w", err)
	}
	var rf registryFile
	if err := yaml.Unmarshal(data, &rf); err != nil {
		return nil, fmt.Errorf("parse registry: %w", err)
	}
	seenPath := make(map[string]bool, len(rf.Stores))
	seenStore := make(map[string]bool, len(rf.Stores))
	for _, e := range rf.Stores {
		if e.Path == "" || e.Store == "" {
			return nil, fmt.Errorf("registry: entry missing path or store")
		}
		if !validStoreName(e.Store) {
			return nil, fmt.Errorf("registry: invalid store name %q", e.Store)
		}
		cp := lexCanon(e.Path, home, croot)
		if seenPath[cp] {
			return nil, fmt.Errorf("registry: duplicate path %q", e.Path)
		}
		if seenStore[e.Store] {
			return nil, fmt.Errorf("registry: duplicate store name %q", e.Store)
		}
		seenPath[cp] = true
		seenStore[e.Store] = true
	}
	return rf.Stores, nil
}

// centralPaths resolves, without reading the registry, the central root
// (CONFIG-SPEC §2) and home, the directory a leading ~ in a registry path names.
func centralPaths(fs vfs.FS, e env.Environment) (home, croot string, err error) {
	home, _, croot, err = centralConfig(fs, e)
	return home, croot, err
}

// centralConfig is centralPaths with the per-user config it read, for a caller
// that needs another key of it too.
func centralConfig(fs vfs.FS, e env.Environment) (home string, cfg GlobalConfig, croot string, err error) {
	configHome, err := taskmgrHome(e)
	if err != nil {
		return "", GlobalConfig{}, "", err
	}
	cfg, err = loadGlobalConfig(fs, configHome)
	if err != nil {
		return "", GlobalConfig{}, "", err
	}
	croot, err = findCentralRoot(fs, cfg, e, configHome)
	if err != nil {
		return "", GlobalConfig{}, "", err
	}
	return tildeHome(e), cfg, croot, nil
}

// loadCentral resolves the home and central root and loads (and validates) the
// registry — the shared prelude for the central paths of Resolve and Stores.
func loadCentral(fs vfs.FS, e env.Environment) (home, croot string, entries []registryEntry, err error) {
	home, croot, err = centralPaths(fs, e)
	if err != nil {
		return "", "", nil, err
	}
	entries, err = loadRegistry(fs, croot, home)
	if err != nil {
		return "", "", nil, err
	}
	return home, croot, entries, nil
}

// saveRegistry serializes entries to <croot>/mapping.yaml atomically. Callers
// must already hold the central-root lock (CONFIG-SPEC §3/§5).
func saveRegistry(fs vfs.FS, croot string, entries []registryEntry) error {
	out, err := yaml.Marshal(registryFile{Version: 1, Stores: entries})
	if err != nil {
		return err
	}
	return fs.WriteAtomic(filepath.Join(croot, registryFileName), out, 0o644)
}

// lockCentral prepares the central root and takes its advisory lock, so registry
// writes serialize across processes (CONFIG-SPEC §3).
func lockCentral(fs vfs.FS, croot string) (func() error, error) {
	if err := fs.MkdirAll(croot, 0o755); err != nil {
		return nil, err
	}
	return fs.Lock(filepath.Join(croot, centralLockName))
}

// storeState classifies what a registry entry's store subfolder actually is.
// The three cases are handled differently and must not be collapsed: a folder
// that is gone is a dangling entry, which resolution skips (CONFIG-SPEC §3),
// while a folder that is there but unusable is a broken store, which resolution
// reports. Treating the second as the first hides a real store behind "no
// .tasks directory found".
type storeState int

const (
	storeMissing  storeState = iota // no directory at all: a dangling entry
	storePartial                    // a directory, but no config.yaml
	storeFinished                   // a usable store
)

// storeStateOf classifies dir. Only a not-exist Stat means storeMissing: any
// other failure — a permission that stops the walk, an I/O error — says nothing
// about whether the store is there, and answering "gone" for it reports intact
// stores as dangling and sends the reader to advice that deletes the entry.
func storeStateOf(fs vfs.FS, dir string) (storeState, error) {
	fi, err := fs.Stat(dir)
	if err != nil {
		if vfs.IsNotExist(err) {
			return storeMissing, nil
		}
		return storeMissing, fmt.Errorf("read central store %s: %w", dir, err)
	}
	if !fi.IsDir() {
		return storeMissing, nil
	}
	if _, err := fs.Stat(filepath.Join(dir, ConfigFileName)); err != nil {
		if vfs.IsNotExist(err) {
			return storePartial, nil
		}
		return storeMissing, fmt.Errorf("read central store %s: %w", dir, err)
	}
	return storeFinished, nil
}

// healthOf maps the internal classification onto the public one Stores reports,
// so a listing and a resolution can never disagree about an entry. A directory
// that could not be read is StoreBroken, with the failure as its detail.
func healthOf(fs vfs.FS, dir string) (health StoreHealth, detail string) {
	st, err := storeStateOf(fs, dir)
	if err != nil {
		return StoreBroken, err.Error()
	}
	switch st {
	case storeMissing:
		return StoreDangling, ""
	case storePartial:
		return StoreBroken, ""
	default:
		return StoreOK, ""
	}
}

// storeComplete reports whether dir is a finished store: a directory holding a
// config.yaml.
func storeComplete(fs vfs.FS, dir string) (bool, error) {
	st, err := storeStateOf(fs, dir)
	return st == storeFinished, err
}

// errPartialStore is the shared diagnostic for a registry entry whose folder is
// present but unusable. It names the folder and what is missing, so the fix is
// obvious; the alternative — reporting no store at all — sends the user to
// `taskmgr init --local`, which creates a second, empty store and splits the
// project's issues across the two.
func errPartialStore(name, dir string) error {
	return fmt.Errorf("central store %q is not a finished store at %s (no %s) — a move may have failed part-way",
		name, dir, ConfigFileName)
}

// errInterruptedMove is a promote that was killed after it set the store at
// project aside and before it published the copy. The project then has no store
// under any name a command looks at, and 'taskmgr init' would hide both copies.
func errInterruptedMove(project, name, dst string) error {
	local := filepath.Join(project, DataDirName)
	return fmt.Errorf("the move of this project's store to central store %q was interrupted; the store is whole at %s: rename it back to %s and delete %s, then run 'taskmgr store move --central --to %s' again",
		name, local+movedSuffix, local, stagingDir(dst), name)
}

// errDanglingStore is the diagnostic for a registry entry whose folder is gone
// altogether. It is a different fault from a partial store and takes a different
// repair, so it must not borrow errPartialStore's message: that one sends the
// reader to `ls` and a hand-written config.yaml inside a directory that does not
// exist, and both commands fail on the spot.
func errDanglingStore(name, dir string) error {
	return fmt.Errorf("central store %q is registered but its directory is gone (%s) — restore it, or drop the entry from %s",
		name, dir, registryFileName)
}

// stagingPrefix names the directory a store is assembled in before it is
// published under its real name. It is not a legal store name (validStoreName
// rejects the leading dot), so it can never be resolved as one or collide with
// a real store.
const stagingPrefix = ".incoming-"

// movedSuffix names the directory a store is set aside under, beside its old
// place, once a copy of it on another filesystem is complete.
const movedSuffix = ".moved"

// moveStoreDir moves a store directory from src to dst while holding the store's
// own write lock, so a concurrent mutation in that store cannot be split across
// the two locations. On one filesystem that is one atomic rename. Otherwise the
// store is copied (copyStoreDir), and leftover names the old files when they
// could not all be removed after the move was complete.
func moveStoreDir(fs vfs.FS, src, dst string) (leftover string, err error) {
	unlock, err := lockStoreDir(fs, src)
	if err != nil {
		return "", err
	}
	defer func() { _ = unlock() }()
	err = moveWhole(fs, src, dst)
	if errors.Is(err, vfs.ErrCrossDevice) {
		leftover, err = copyStoreDir(fs, src, dst)
	}
	if err != nil {
		return "", fmt.Errorf("move store to %s: %w", dst, err)
	}
	return leftover, nil
}

// stagingDir is where a store is assembled before it is published at dst.
func stagingDir(dst string) string {
	return filepath.Join(filepath.Dir(dst), stagingPrefix+filepath.Base(dst))
}

// errNotRestored is a failed move that left the store somewhere else than at its
// source. The registry entry must then stay: it is what leads a later command to
// the store, or to the message that names it.
var errNotRestored = errors.New("the store could not be moved back")

// moveWhole is fs.MoveTree with one outcome per result: an error leaves the tree
// at src, or is errNotRestored. MoveTree also fails when the rename is done but
// not yet durable; the caller would then undo a move that happened.
func moveWhole(fs vfs.FS, src, dst string) error {
	err := fs.MoveTree(src, dst)
	if err == nil {
		return nil
	}
	if _, statErr := fs.Stat(src); !vfs.IsNotExist(statErr) {
		return err
	}
	back := fs.MoveTree(dst, src)
	if _, statErr := fs.Stat(src); statErr != nil {
		return fmt.Errorf("%w; %w: it is at %s, not at %s: %w", err, errNotRestored, dst, src, back)
	}
	return err
}

// copyStoreDir moves a store between filesystems. Only renames publish or
// retire a store: the copy is made in a staging directory beside dst, src is
// renamed aside, staging is renamed to dst, and the old files are deleted last.
// So neither place ever shows a part of the store, a writer never finds the old
// store without its lock file, and a failure before the last rename leaves the
// store whole at src.
//
// A staging directory that is already there is refused, not cleared: this code
// removes its own when it fails, so what is there comes from a killed process
// or another version, and may be the only complete copy of a store.
func copyStoreDir(fs vfs.FS, src, dst string) (leftover string, err error) {
	staging := stagingDir(dst)
	if _, err := fs.Stat(staging); err == nil {
		return "", fmt.Errorf("%s is left from an interrupted move and may be the only complete copy of a store; check it, move it away or delete it, then run this command again", staging)
	} else if !vfs.IsNotExist(err) {
		return "", err
	}
	aside := src + movedSuffix
	err = fs.CopyTree(src, staging)
	if err == nil {
		err = moveWhole(fs, src, aside)
		if errors.Is(err, vfs.ErrCrossDevice) {
			err = fmt.Errorf("%s cannot be renamed in its own directory, as on an overlay filesystem; replace it with a copy of itself, then run this command again: %w", src, err)
		}
	}
	if errors.Is(err, errNotRestored) {
		return "", err
	}
	if err != nil {
		return "", errors.Join(err, fs.RemoveAll(staging))
	}
	if err := moveWhole(fs, staging, dst); errors.Is(err, errNotRestored) {
		return "", err
	} else if err != nil {
		if back := moveWhole(fs, aside, src); back != nil {
			return "", fmt.Errorf("%w; %w: it is at %s, not at %s: %w", err, errNotRestored, aside, src, back)
		}
		return "", errors.Join(err, fs.RemoveAll(staging))
	}
	if err := fs.RemoveAll(aside); err != nil {
		return aside, nil
	}
	return "", nil
}

// Resolve maps the working directory (and any override in opts) to a single open
// store, reporting how it was chosen (CONFIG-SPEC §4). It is the one entry point
// front ends call; the CLI is a thin wrapper. Returns ErrNoStore when nothing
// resolves.
func Resolve(opts ResolveOptions, sopts ...Option) (*Store, ResolveInfo, error) {
	return resolveWith(opts, vfs.NewOS(), env.NewOS(), sopts)
}

// ResolveLink opens the central store a link names (SDK-SPEC §1), by its registry
// name and not by any working directory, so a click handler needs none. A name
// that matches no store exactly matches the one store whose name differs only in
// case. Returns ErrStoreNotRegistered when no store matches.
func ResolveLink(l Link, sopts ...Option) (*Store, ResolveInfo, error) {
	return resolveLinkWith(l, vfs.NewOS(), env.NewOS(), sopts)
}

func resolveLinkWith(l Link, fs vfs.FS, e env.Environment, sopts []Option) (*Store, ResolveInfo, error) {
	_, _, entries, err := loadCentral(fs, e)
	if err != nil {
		return nil, ResolveInfo{}, err
	}
	names := make([]string, len(entries))
	for i, en := range entries {
		names[i] = en.Store
	}
	name, err := matchLinkStore(l.Store, names)
	if err != nil {
		return nil, ResolveInfo{}, err
	}
	return resolveWith(ResolveOptions{StoreName: name}, fs, e, sopts)
}

// resolveWith is Resolve with injectable seams, for hermetic tests.
//
// A store that another process is renaming or promoting has no folder for a
// moment, as a dangling entry has none. Skipping it would hand the project an
// ancestor's store. So when a store that is not whole decides the result,
// resolution tries the central-root lock, which every such move holds, and
// resolves again, until the store is there or the lock is free. It gives up with
// an error after moveWaitMax: the holder may itself wait for a store whose hook
// runs this command, and an answer from a registry in motion could name the
// wrong store. Where the lock cannot be taken, such as on a read-only central
// root, the first answer stands.
func resolveWith(opts ResolveOptions, fs vfs.FS, e env.Environment, sopts []Option) (*Store, ResolveInfo, error) {
	s, info, gone, err := resolveOnce(opts, fs, e, sopts)
	for start := time.Now(); gone != nil; {
		unlock, free, lockErr := fs.TryLock(filepath.Join(gone.croot, centralLockName))
		if lockErr != nil {
			break
		}
		if free {
			_ = unlock()
		} else if time.Since(start) >= moveWaitMax {
			return nil, ResolveInfo{}, errCentralStoresBusy
		} else {
			time.Sleep(moveWaitRetry)
		}
		s, info, gone, err = resolveOnce(opts, fs, e, sopts)
		if free {
			break
		}
	}
	if gone != nil && gone.project != "" {
		dst := filepath.Join(gone.croot, storesSubdir, gone.store)
		// A finished promote can leave .tasks.moved too, with a part of the old
		// files. Only a killed one has the copy beside it.
		_, asideErr := fs.Stat(filepath.Join(gone.project, DataDirName+movedSuffix))
		_, stagingErr := fs.Stat(stagingDir(dst))
		if asideErr == nil && stagingErr == nil {
			return nil, ResolveInfo{}, errInterruptedMove(gone.project, gone.store, dst)
		}
	}
	return s, info, err
}

// errCentralStoresBusy is a resolution that a store without a folder decides,
// while another process moves or changes the central stores.
var errCentralStoresBusy = errors.New("another taskmgr is moving or changing the central stores, and the store for this command is not in its place; try again")

// moveWaitMax bounds the wait of a resolution for a store that is being moved,
// and moveWaitRetry is the pause between two tries. A rename takes milliseconds;
// a promote that copies to another filesystem can take longer than the limit.
const (
	moveWaitMax   = 500 * time.Millisecond
	moveWaitRetry = 10 * time.Millisecond
)

// goneStore is a store that decides a resolution and was not whole when it was
// read. project and store are set for a registry entry that has no folder.
type goneStore struct {
	croot, project, store string
}

// resolveOnce resolves against the registry and the folders as they are now.
// gone is not nil when a store that a move may have in hand decides the result.
func resolveOnce(opts ResolveOptions, fs vfs.FS, e env.Environment, sopts []Option) (s *Store, info ResolveInfo, gone *goneStore, err error) {
	// 0. TASKMGR_DIR used to point resolution at a store directory outright. The
	// override is gone, along with the --store-path flag it mirrored. The flag
	// now fails as unknown, but an environment variable has no such backstop:
	// left unread it silently pins nothing, and a CI job or direnv profile that
	// exports it writes every issue into whatever store the walk-up happens to
	// find. Refuse instead of misfiling the work.
	if dir := strings.TrimSpace(e.Getenv(envTaskmgrDir)); dir != "" {
		return nil, ResolveInfo{}, nil, fmt.Errorf("%s is set (%s) but is no longer supported — run from inside the project, or register the store centrally with 'taskmgr store move --central --to <name>' and select it with --store-name",
			envTaskmgrDir, dir)
	}

	// 1. Explicit override: open the named central store via the registry.
	if opts.StoreName != "" {
		home, croot, entries, err := loadCentral(fs, e)
		if err != nil {
			return nil, ResolveInfo{}, nil, err
		}
		for _, en := range entries {
			if en.Store != opts.StoreName {
				continue
			}
			dir := filepath.Join(croot, storesSubdir, en.Store)
			project := canonicalize(fs, en.Path, home, croot)
			st, err := storeStateOf(fs, dir)
			if err != nil {
				return nil, ResolveInfo{}, nil, err
			}
			// Named explicitly, so say what is wrong rather than reporting it as
			// unregistered: the entry is there, the store is not. Which of the two
			// faults it is decides the repair, so they get separate messages.
			switch st {
			case storeMissing:
				return nil, ResolveInfo{}, &goneStore{croot: croot, project: project, store: en.Store}, errDanglingStore(en.Store, dir)
			case storePartial:
				return nil, ResolveInfo{}, &goneStore{croot: croot}, errPartialStore(en.Store, dir)
			}
			s, err := openData(project, dir, fs, e, sopts)
			if err != nil {
				return nil, ResolveInfo{}, goneIfMissing(err, croot), err
			}
			s.name = en.Store
			return s, ResolveInfo{Kind: ResolvedOverrideName, StorePath: dir, ProjectPath: project}, nil, nil
		}
		return nil, ResolveInfo{}, nil, ErrStoreNotRegistered
	}

	// 2. Local walk-up (the common path — touches no global config).
	start, err := resolutionOrigin(opts.WorkDir, fs)
	if err != nil {
		return nil, ResolveInfo{}, nil, err
	}
	if root, dir, found, err := findLocalStore(fs, start); err != nil {
		return nil, ResolveInfo{}, nil, err
	} else if found {
		s, err := openData(root, dir, fs, e, sopts)
		if err != nil {
			if _, statErr := fs.Stat(dir); vfs.IsNotExist(statErr) {
				if _, croot, pathErr := centralPaths(fs, e); pathErr == nil {
					gone = &goneStore{croot: croot}
				}
			}
			return nil, ResolveInfo{}, gone, err
		}
		return s, ResolveInfo{Kind: ResolvedLocal, StorePath: dir, ProjectPath: root}, nil, nil
	}

	// 3. Central fallback (only now do we read the global config + registry).
	home, croot, entries, err := loadCentral(fs, e)
	if err != nil {
		return nil, ResolveInfo{}, nil, err
	}
	canonW := canonicalize(fs, start, home, start)
	// A candidate keeps the outcome of its own read. A folder that could not be
	// read fails the resolution only when it wins the match below: returning from
	// the loop fails every directory with no local store for one store that owns
	// none of them (CONFIG-SPEC §3).
	type candidate struct {
		entry   registryEntry
		state   storeState
		readErr error
	}
	var canonPaths []string
	var candidates []candidate
	var missingPaths []string
	var missing []goneStore
	for _, en := range entries {
		st, err := storeStateOf(fs, filepath.Join(croot, storesSubdir, en.Store))
		path := canonicalize(fs, en.Path, home, croot)
		if err == nil && st == storeMissing {
			missingPaths = append(missingPaths, path)
			missing = append(missing, goneStore{croot: croot, project: path, store: en.Store})
			continue // dangling: the folder is gone — skip (CONFIG-SPEC §3)
		}
		canonPaths = append(canonPaths, path)
		candidates = append(candidates, candidate{entry: en, state: st, readErr: err})
	}
	idx := longestAncestorIndex(canonW, canonPaths)
	if i := longestAncestorIndex(canonW, missingPaths); i >= 0 && (idx < 0 || len(missingPaths[i]) > len(canonPaths[idx])) {
		gone = &missing[i]
	}
	if idx < 0 {
		return nil, ResolveInfo{}, gone, ErrNoStore
	}
	won := candidates[idx]
	en := won.entry
	dir := filepath.Join(croot, storesSubdir, en.Store)
	// The entry that owns this directory is the one that answers for it, so a
	// folder that is present but unusable is reported rather than skipped. A
	// store whose config.yaml went missing is still the project's store, with
	// every issue file intact; skipping it hands the project a shorter ancestor's
	// store or ErrNoStore, and the advice that comes with the latter creates a
	// second, empty store beside the real one.
	if won.readErr != nil {
		return nil, ResolveInfo{}, gone, won.readErr
	}
	if won.state != storeFinished {
		if gone == nil {
			gone = &goneStore{croot: croot}
		}
		return nil, ResolveInfo{}, gone, errPartialStore(en.Store, dir)
	}
	project := canonPaths[idx]
	s, err = openData(project, dir, fs, e, sopts)
	if err != nil {
		if gone == nil {
			gone = goneIfMissing(err, croot)
		}
		return nil, ResolveInfo{}, gone, err
	}
	s.name = en.Store
	return s, ResolveInfo{Kind: ResolvedCentral, StorePath: dir, ProjectPath: project}, gone, nil
}

// goneIfMissing is the store of an openData that failed with err because the
// folder left between the check and the open, or nil for any other failure.
func goneIfMissing(err error, croot string) *goneStore {
	if !vfs.IsNotExist(err) {
		return nil
	}
	return &goneStore{croot: croot}
}

// Stores returns the central registry entries (CONFIG-SPEC §4, SDK-SPEC §1). It
// does not resolve against a working directory; it reads through the seams and
// never writes. A missing registry yields an empty slice; a corrupt one an error.
//
// A registry that loads always yields every entry. A store directory that cannot
// be read is a StoreBroken entry with the cause in Detail, not an error: failing
// the call for one refused directory would drop every healthy store with it, and
// leave the caller no names to open one at a time.
//
// It deliberately takes no ResolveOptions: the registry is global, so there is
// nothing for a working directory or a store-name override to select. It used to
// accept one and discard it, which made --dir and --store-name look as if they
// filtered `taskmgr store list` when they never did.
func Stores() ([]StoreEntry, error) {
	return storesWith(vfs.NewOS(), env.NewOS())
}

func storesWith(fs vfs.FS, e env.Environment) ([]StoreEntry, error) {
	home, croot, entries, err := loadCentral(fs, e)
	if err != nil {
		return nil, err
	}
	out := make([]StoreEntry, 0, len(entries))
	for _, en := range entries {
		dir := filepath.Join(croot, storesSubdir, en.Store)
		entry := StoreEntry{
			Path:      canonicalize(fs, en.Path, home, croot),
			Store:     en.Store,
			StorePath: dir,
		}
		entry.Health, entry.Detail = healthOf(fs, dir)
		out = append(out, entry)
	}
	return out, nil
}

// InitCentral creates a central store at <central_root>/stores/<name> and
// registers it for projectPath, in one locked operation (CONFIG-SPEC §5).
func InitCentral(projectPath, name, prefix string, opts ...Option) (*Store, error) {
	return initCentralWith(projectPath, name, prefix, vfs.NewOS(), env.NewOS(), opts)
}

func initCentralWith(projectPath, name, prefix string, fs vfs.FS, e env.Environment, opts []Option) (*Store, error) {
	if !validStoreName(name) {
		return nil, fmt.Errorf("%w %q: must match the store-name grammar (CONFIG-SPEC §3)", ErrInvalidStoreName, name)
	}
	home, croot, err := centralPaths(fs, e)
	if err != nil {
		return nil, err
	}
	project := canonicalize(fs, projectPath, home, croot)
	// As for a relink: a typo would leave a live entry that points at nothing and
	// holds the name, and no command removes an entry.
	if fi, err := fs.Stat(project); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("project directory does not exist: %s", project)
	}

	// Serialize registry writes under the central-root lock (CONFIG-SPEC §3/§5).
	unlock, err := lockCentral(fs, croot)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unlock() }()

	entries, err := loadRegistry(fs, croot, home)
	if err != nil {
		return nil, err
	}
	if err := checkFree(entries, name, projectPath, project, home, croot); err != nil {
		return nil, err
	}

	if strings.TrimSpace(prefix) == "" {
		prefix = DerivePrefix(project)
	}
	dir := filepath.Join(croot, storesSubdir, name)
	s, err := initData(project, dir, prefix, fs, e, opts)
	if err != nil {
		return nil, err
	}
	s.name = name

	if err := saveRegistry(fs, croot, append(entries, registryEntry{Path: project, Store: name})); err != nil {
		// The write can fail after it replaced the file, so put the entries back.
		// A folder without an entry would refuse the retry; one with an entry has
		// to stay.
		_ = saveRegistry(fs, croot, entries)
		if now, readErr := loadRegistry(fs, croot, home); readErr == nil && !slices.ContainsFunc(now, func(en registryEntry) bool { return en.Store == name }) {
			err = errors.Join(err, fs.RemoveAll(dir))
		}
		return nil, err
	}
	return s, nil
}

// projectKeys returns the lexical keys a project path must be matched on: the
// caller's raw input and the symlink-resolved form.
//
// Two keys are needed because registry entries are only ever compared lexically.
// Matching on the resolved form alone would let a project registered under a
// path that has since become a symlink be registered a second time, and the
// resulting duplicate would be invisible to loadRegistry's lexical dedup —
// leaving two entries for one project, with resolution picking whichever it
// scanned into first. Every registry writer must use this, not just the ones
// that create entries.
func projectKeys(rawProject, project, home, croot string) map[string]bool {
	return map[string]bool{
		lexCanon(rawProject, home, croot): true,
		lexCanon(project, home, croot):    true,
	}
}

// nameTaken refuses a new store name that a registered one already holds, also
// in another case: a launcher may lower-case a link's store name, and a link
// opens the exact name first, so two names that differ only in case would let a
// link open the wrong store (CONFIG-SPEC §3).
func nameTaken(registered, name string) error {
	if registered == name {
		return fmt.Errorf("%w: central store %q", ErrStoreExists, name)
	}
	if strings.EqualFold(registered, name) {
		return fmt.Errorf("%w: central store %q differs from %q only in case", ErrStoreExists, registered, name)
	}
	return nil
}

// checkFree reports whether a new entry (name, project) can be added: both the
// store name and the project path must be unused (CONFIG-SPEC §3). The path is
// checked first, over every entry: a project that has a store already must not
// read that the name is taken and pick another.
func checkFree(entries []registryEntry, name, rawProject, project, home, croot string) error {
	keys := projectKeys(rawProject, project, home, croot)
	for _, en := range entries {
		if keys[lexCanon(en.Path, home, croot)] {
			return fmt.Errorf("a central store is already registered for %q: %q", project, en.Store)
		}
	}
	for _, en := range entries {
		if err := nameTaken(en.Store, name); err != nil {
			return err
		}
	}
	return nil
}

// MoveToCentral promotes the local store at projectPath into the central root:
// it registers name for projectPath and moves <projectPath>/.tasks to
// <central_root>/stores/<name>, returning the opened central store
// (CONFIG-SPEC §5).
//
// The registry entry is written *before* the files move, so a promote that dies
// between the two leaves the local store in place and still winning resolution;
// the reverse order would leave the store unreachable. When the move returns an
// error the entry is rolled back, so the command can simply be run again. A hard
// kill gets no such chance: it leaves the entry, which the next promote of the
// same project to the same name replaces (CONFIG-SPEC §5).
//
// An error leaves the store at projectPath (see copyStoreDir for a move between
// filesystems). Old files that cannot be removed after the move are not an
// error: they are logged as store_move_leftover at warn.
func MoveToCentral(projectPath, name string, opts ...Option) (*Store, error) {
	return moveToCentralWith(projectPath, name, vfs.NewOS(), env.NewOS(), opts)
}

func moveToCentralWith(projectPath, name string, fs vfs.FS, e env.Environment, opts []Option) (*Store, error) {
	if !validStoreName(name) {
		return nil, fmt.Errorf("%w %q: must match the store-name grammar (CONFIG-SPEC §3)", ErrInvalidStoreName, name)
	}
	home, croot, err := centralPaths(fs, e)
	if err != nil {
		return nil, err
	}
	project := canonicalize(fs, projectPath, home, croot)
	src := filepath.Join(project, DataDirName)
	if fi, err := fs.Stat(src); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("%w: %s", ErrNoStore, src)
	}
	// A rename would move the link and leave the store where it is.
	if real, err := fs.EvalSymlinks(src); err != nil {
		return nil, err
	} else if real != src {
		return nil, fmt.Errorf("%s is a symbolic link to the store %s; run the move in the project that holds the store, or replace the link with the store itself", src, real)
	}
	if _, err := openData(project, src, fs, e, opts); err != nil {
		return nil, err
	}
	// Without its own .tasks the project would resolve to a store above it.
	if _, outer, found, err := findLocalStore(fs, filepath.Dir(project)); err != nil {
		return nil, err
	} else if found {
		return nil, fmt.Errorf("the local store %s is above this project and would answer here once this store is central, because a local store wins; move that one first", outer)
	}

	unlock, err := lockCentral(fs, croot)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unlock() }()

	entries, err := loadRegistry(fs, croot, home)
	if err != nil {
		return nil, err
	}
	dst := filepath.Join(croot, storesSubdir, name)
	if entries, err = dropKilledPromote(fs, entries, name, dst, projectKeys(projectPath, project, home, croot), home, croot); err != nil {
		return nil, err
	}
	if err := checkFree(entries, name, projectPath, project, home, croot); err != nil {
		return nil, err
	}
	if _, err := fs.Stat(dst); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrStoreExists, dst)
	}
	if err := fs.MkdirAll(filepath.Join(croot, storesSubdir), 0o755); err != nil {
		return nil, err
	}

	if err := saveRegistry(fs, croot, append(entries, registryEntry{Path: project, Store: name})); err != nil {
		return nil, err
	}
	leftover, err := moveStoreDir(fs, src, dst)
	if errors.Is(err, errNotRestored) {
		return nil, err
	}
	if err != nil {
		// Undo the entry: it now points at files that are not there, and
		// leaving it would block every retry — under this name (taken) and
		// under any other (the project path is taken). Rolling back covers an
		// ordinary failure; a crash between the two writes still leaves the
		// entry, which resolution ignores as dangling (CONFIG-SPEC §3/§5).
		if rbErr := saveRegistry(fs, croot, entries); rbErr != nil {
			return nil, fmt.Errorf("%w (the registry entry %q could not be rolled back: %v — remove it from %s by hand)",
				err, name, rbErr, filepath.Join(croot, registryFileName))
		}
		return nil, err
	}
	s, err := openData(project, dst, fs, e, opts)
	if err != nil {
		return nil, err
	}
	s.name = name
	if leftover != "" {
		s.logger.LogAttrs(context.Background(), slog.LevelWarn, "store_move_leftover",
			slog.String("path", leftover),
			slog.String("store", dst),
		)
	}
	return s, nil
}

// dropKilledPromote returns entries without the one that a killed promote of the
// same project to the same name left behind. No store is at dst, so the entry
// names nothing, and it would refuse the promote that repairs it.
func dropKilledPromote(fs vfs.FS, entries []registryEntry, name, dst string, project map[string]bool, home, croot string) ([]registryEntry, error) {
	i := slices.IndexFunc(entries, func(en registryEntry) bool {
		return en.Store == name && project[lexCanon(en.Path, home, croot)]
	})
	if i < 0 {
		return entries, nil
	}
	st, err := storeStateOf(fs, dst)
	if err != nil || st != storeMissing {
		return entries, err
	}
	return slices.Delete(slices.Clone(entries), i, i+1), nil
}

// RenameCentral renames the central store oldName to newName: the subfolder
// under <central_root>/stores is renamed and the registry entry updated
// (CONFIG-SPEC §5). It returns the new store directory.
//
// The folder moves before the registry is rewritten; if the registry write
// fails the folder is moved back, so the untouched entry keeps finding it. Both
// steps are individually atomic, so only a hard kill can land in between — and
// it leaves the issues at the new folder with the entry still naming the old
// one, which resolution then skips as dangling. Recovering that means renaming
// the folder back by hand.
func RenameCentral(oldName, newName string) (string, error) {
	return renameCentralWith(oldName, newName, vfs.NewOS(), env.NewOS())
}

func renameCentralWith(oldName, newName string, fs vfs.FS, e env.Environment) (string, error) {
	if !validStoreName(newName) {
		return "", fmt.Errorf("%w %q: must match the store-name grammar (CONFIG-SPEC §3)", ErrInvalidStoreName, newName)
	}
	home, croot, err := centralPaths(fs, e)
	if err != nil {
		return "", err
	}

	unlock, err := lockCentral(fs, croot)
	if err != nil {
		return "", err
	}
	defer func() { _ = unlock() }()

	entries, err := loadRegistry(fs, croot, home)
	if err != nil {
		return "", err
	}
	idx := -1
	for i, en := range entries {
		// A store may change the case of its own name, never take its own name again.
		if err := nameTaken(en.Store, newName); err != nil && (en.Store != oldName || en.Store == newName) {
			return "", err
		}
		if en.Store == oldName {
			idx = i
		}
	}
	if idx < 0 {
		return "", fmt.Errorf("%w: %s", ErrStoreNotRegistered, oldName)
	}

	src := filepath.Join(croot, storesSubdir, oldName)
	dst := filepath.Join(croot, storesSubdir, newName)
	if fi, err := fs.Stat(src); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%w: %s", ErrNoStore, src)
	}
	if _, err := fs.Stat(dst); err == nil {
		return "", fmt.Errorf("%w: %s", ErrStoreExists, dst)
	}
	if _, err := moveStoreDir(fs, src, dst); errors.Is(err, errNotRestored) {
		// The store is at dst: the entry follows it, or no command finds it.
		entries[idx].Store = newName
		return "", errors.Join(err, saveRegistry(fs, croot, entries))
	} else if err != nil {
		return "", err
	}

	entries[idx].Store = newName
	if err := saveRegistry(fs, croot, entries); err != nil {
		// Put the folder back, so the entry that still names the old one keeps
		// finding it. Both directories are under stores/, so this is a rename.
		if rbErr := fs.MoveTree(dst, src); rbErr != nil {
			return "", fmt.Errorf("%w (the store could not be moved back from %s to %s: %v — the registry still names %q)",
				err, dst, src, rbErr, oldName)
		}
		// The write can fail after it replaced the file, so put the old name back.
		entries[idx].Store = oldName
		if now, readErr := loadRegistry(fs, croot, home); readErr != nil || !slices.Contains(now, entries[idx]) {
			err = errors.Join(err, saveRegistry(fs, croot, entries))
		}
		return "", err
	}
	return dst, nil
}

// RelinkCentral re-points the registry entry name at projectPath, for a project
// that moved on disk (CONFIG-SPEC §5). It touches no files and returns the
// canonical project path now recorded.
//
// It refuses when the store subfolder is missing, rather than writing an entry
// that resolution would ignore as dangling, and when projectPath does not exist,
// rather than pointing a live entry at nothing on a typo. projectPath must be
// absolute: a relative path would be resolved against the central root, not the
// caller's working directory.
func RelinkCentral(projectPath, name string) (string, error) {
	return relinkCentralWith(projectPath, name, vfs.NewOS(), env.NewOS())
}

func relinkCentralWith(projectPath, name string, fs vfs.FS, e env.Environment) (string, error) {
	home, croot, err := centralPaths(fs, e)
	if err != nil {
		return "", err
	}
	project := canonicalize(fs, projectPath, home, croot)
	// canonicalize falls back to the lexical path when the target does not
	// exist, so a typo'd path is indistinguishable from a real one unless it is
	// checked here.
	if fi, err := fs.Stat(project); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("project directory does not exist: %s", project)
	}

	unlock, err := lockCentral(fs, croot)
	if err != nil {
		return "", err
	}
	defer func() { _ = unlock() }()

	entries, err := loadRegistry(fs, croot, home)
	if err != nil {
		return "", err
	}
	idx := -1
	for i, en := range entries {
		if en.Store == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "", fmt.Errorf("%w: %s", ErrStoreNotRegistered, name)
	}
	// The folder must be a finished store, not merely a directory: resolution
	// requires config.yaml, so a bare Stat here would accept a folder left behind
	// by a half-done promote and report success on an entry the very next command
	// skips as dangling.
	dir := filepath.Join(croot, storesSubdir, name)
	if done, err := storeComplete(fs, dir); err != nil {
		return "", err
	} else if !done {
		return "", fmt.Errorf("%w: %s is not a finished store (no %s) — relinking it would write an entry that resolution skips",
			ErrNoStore, dir, ConfigFileName)
	}
	keys := projectKeys(projectPath, project, home, croot)
	for i, en := range entries {
		if i != idx && keys[lexCanon(en.Path, home, croot)] {
			return "", fmt.Errorf("a central store is already registered for %q", project)
		}
	}

	entries[idx].Path = project
	if err := saveRegistry(fs, croot, entries); err != nil {
		return "", err
	}
	return project, nil
}

// resolutionOrigin returns the absolute, cleaned resolution origin W: workDir if
// given (made absolute against the cwd when relative), else the cwd.
func resolutionOrigin(workDir string, fs vfs.FS) (string, error) {
	if workDir == "" {
		return absViaSeam(".", fs)
	}
	return absViaSeam(workDir, fs)
}

// absViaSeam makes p absolute and clean, using the vfs seam for the cwd (rather
// than os.Getwd) so resolution stays hermetically testable.
func absViaSeam(p string, fs vfs.FS) (string, error) {
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	wd, err := fs.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.Clean(filepath.Join(wd, p)), nil
}

// canonicalize applies the full path canonicalization of CONFIG-SPEC §4: the
// lexical part (expand ~, make absolute against base, clean) followed by symlink
// resolution via the seam where the path exists, falling back to the lexical
// form otherwise.
func canonicalize(fs vfs.FS, raw, home, base string) string {
	p := lexCanon(raw, home, base)
	if resolved, err := fs.EvalSymlinks(p); err == nil {
		return resolved
	}
	return p
}

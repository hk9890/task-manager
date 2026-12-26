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
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/hk9890/task-manager/sdk/tasks/internal/env"
	"github.com/hk9890/task-manager/sdk/tasks/internal/exec"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

const (
	// DataDirName is the per-project directory that holds all issue files.
	DataDirName = ".tasks"
	// ConfigFileName is the project config inside the data directory.
	ConfigFileName = "config.yaml"
	// FileExt is the extension of an issue file.
	FileExt = ".md"

	lockFileName  = ".lock"
	closedDirName = "closed"
)

// Errors returned by the store. Callers should test with errors.Is.
var (
	ErrNotFound      = errors.New("issue not found")
	ErrAlreadyExists = errors.New("issue already exists")
	ErrNoStore       = errors.New("no .tasks directory found")
	// ErrStoreExists is returned when a store already occupies the create or
	// move target. Its text names no location: a store may be a local .tasks or
	// a central subfolder, so every caller appends the specific one.
	ErrStoreExists = errors.New("store already exists")
	// ErrStoreNotRegistered is returned when a store name has no registry entry:
	// by Resolve for an explicit StoreName override (CONFIG-SPEC §4), and by
	// RenameCentral / RelinkCentral for the store they were asked to edit.
	ErrStoreNotRegistered = errors.New("no central store registered under that name")
	// ErrInvalidStoreName is returned when a store name to create, promote or
	// rename to does not match the store-name grammar (CONFIG-SPEC §3).
	ErrInvalidStoreName = errors.New("invalid store name")
	// ErrImmutable is returned when a caller attempts an in-place write to a
	// closed issue (which lives in closed/ and is immutable per TASK-STORAGE-SPEC §5).
	// Reopen is the only permitted mutation for a closed issue; comment appends
	// are also allowed (those go through the sidecar, not the task .md).
	ErrImmutable = errors.New("issue is closed and immutable")
	// ErrStoreBusy is returned by a write of a store opened WithLockTimeout when
	// another writer held the write lock for the whole timeout. Nothing was
	// written; the write can be tried again.
	ErrStoreBusy = errors.New("store busy")
	// ErrStoreMoved is returned by a read or a write when the store directory is
	// no longer at the path the Store was opened at: it was moved, renamed or
	// deleted. The store has to be resolved again. A write that was already
	// running when the directory went can have landed in part, so read the store
	// before you repeat that write.
	ErrStoreMoved = errors.New("store was moved or deleted")
)

var prefixRe = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// validatePrefix checks a store ID prefix against the grammar and length bound
// (TASK-STORAGE-SPEC §3, §4.2). The prefix is assumed already trimmed. The
// length bound keeps every allocated ID within maxIDLen by construction (see
// maxPrefixLen), which auto-allocated IDs otherwise rely on without checking.
func validatePrefix(prefix string) error {
	if !prefixRe.MatchString(prefix) {
		return fmt.Errorf("invalid prefix %q: must match %s", prefix, prefixRe.String())
	}
	if len(prefix) > maxPrefixLen {
		return fmt.Errorf("invalid prefix %q: must be at most %d characters", prefix, maxPrefixLen)
	}
	return nil
}

// errNotFound wraps ErrNotFound with the offending ID.
func errNotFound(id string) error {
	return fmt.Errorf("%w: %s", ErrNotFound, id)
}

// defaultNow is the production clock: UTC truncated to whole seconds, so
// timestamps stay readable and produce minimal git diffs.
func defaultNow() time.Time {
	return time.Now().UTC().Truncate(time.Second)
}

// Config is the persisted per-project configuration.
type Config struct {
	// Prefix is prepended to allocated issue IDs, e.g. "agt" -> "agt-3k9f2x".
	Prefix string `yaml:"prefix"`

	// HookTimeout is the store's per-hook wall-clock limit as a Go duration
	// string ("2s", "5m"); empty means the per-user hook_timeout, else 2s;
	// "0" disables it. It is
	// parsed and validated lazily on the first write (HOOK-SPEC §3.1/§3.4), not
	// on read, so a malformed value never breaks queries.
	HookTimeout string `yaml:"hook_timeout,omitempty"`

	// Use lists the hook packages this store takes its lifecycle gates from
	// (HOOK-SPEC §3.5, §3.6). Like HookTimeout the list is read lazily on the
	// first write; unknown keys within an entry are ignored for
	// forward-compatibility.
	//
	// This file travels with the repository, so an entry here applies to
	// everyone who works in it. A `name:` reference stays valid across machines;
	// a `path:` one resolves against this store's own directory, so a package
	// committed inside the store travels with it.
	Use []PackageRef `yaml:"use,omitempty"`

	// defects records what is wrong with this file's own package keys — the
	// withdrawn `hooks:` block, or a `use:` value that is not a list. They are
	// carried rather than raised as decode errors so reads keep working, and are
	// reported at every mutation and by `taskmgr package list` (packages.go).
	defects []configDefect
}

// UnmarshalYAML decodes a store config, modelling the `use:` list by hand and
// recording the file's package defects instead of failing on them (packages.go
// states why). Unknown keys are still ignored for forward-compatibility.
func (c *Config) UnmarshalYAML(node *yaml.Node) error {
	rest, use, defects := decodeConfigPackages(node)
	type plain Config
	v := plain(*c)
	if err := rest.Decode(&v); err != nil {
		return err
	}
	*c = Config(v)
	c.Use, c.defects = use, defects
	return nil
}

// Store is the single gateway to a project's issue files. Every read and write
// goes through it, so it is the one place that enforces the on-disk format,
// validation, and locking. Nothing else should touch the files directly.
type Store struct {
	root string // project root (the parent of the data dir)
	dir  string // absolute path to the data directory (.tasks)
	name string // central-registry name, or "" for a local store (CONFIG-SPEC §3)
	cfg  Config
	fs   vfs.FS // disk seam; always vfs.NewOS() in production

	// env is the user-environment seam (CONFIG-SPEC), used to locate the taskmgr
	// home when the global hooks block is read. It is env.NewOS() in production;
	// tests inject env.Fake. Never nil after construction.
	env env.Environment

	// runner is the process seam used to execute hooks (HOOK-SPEC). It is
	// exec.NewOS() in production; tests inject an exec.Fake to exercise hook
	// logic without spawning real processes. Never nil after construction.
	runner exec.Runner

	// mu serializes writes within a single process. It is acquired by withLock
	// before the advisory flock, so concurrent goroutines in one embedder never
	// interleave their mutations even when flock would allow it (flock is per-
	// process on Linux/macOS). Reads remain lock-free (SDK-SPEC §1/§7,
	// ARCHITECTURE-SPEC §6/§7, TASK-STORAGE-SPEC §7).
	mu sync.Mutex

	// lockTimeout bounds how long withLock waits for mu and the flock; zero
	// or less waits without a limit. Set by WithLockTimeout.
	lockTimeout time.Duration

	// now returns the current time; overridable in tests.
	now func() time.Time

	// logger receives structured observability records (MONITORING.md). It is a
	// discard logger unless the caller supplies one via WithLogger; the SDK never
	// reads the environment itself (the os import stays in the seams), so the CLI
	// configures level/destination from TASKMGR_LOG and injects the logger here.
	logger *slog.Logger

	// cfgMu guards cfg and the compiled hook set below. withLock's mu is held by
	// writers only, so it cannot serialize Config/Prefix/hooks against the write
	// that replaces both — those run on any goroutine, and the s.mu comment above
	// promises one embedder's goroutines never interleave.
	cfgMu sync.Mutex

	// hookBuilt guards the lazy compile of the hook configuration. Built on the
	// first write (via hooks()); never on a read, so a malformed hooks block
	// fails mutations closed (HOOK-SPEC §3.4) without affecting queries. A
	// configuration write clears it, so a long-lived handle runs what it wrote.
	hookBuilt bool
	hookSet   *hookSet
	hookErr   error
}

// hooks returns the compiled, validated hook configuration, building it once on
// first use. A configuration error (unknown event, empty run, unparseable when
// or hook_timeout) is returned here and, because this is called only from the
// write path, fails the mutation closed while leaving reads unaffected
// (HOOK-SPEC §3.4).
//
// The per-user config is read here rather than at open, which is what keeps the
// global hooks block off the read path entirely: a store that is only queried
// never touches the home, and the local walk-up in Resolve stays free of global
// config (CONFIG-SPEC §4). A home that cannot be located is not an error — there
// is then simply nothing to inherit.
func (s *Store) hooks() (*hookSet, error) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if !s.hookBuilt {
		s.hookSet, s.hookErr = s.compileHooks()
		s.hookBuilt = true
	}
	if s.hookErr == nil {
		return s.hookSet, nil
	}
	err := s.orMoved(s.hookErr)
	if errors.Is(err, ErrStoreMoved) {
		// A package inside the store is gone with the store. That is no verdict on
		// the configuration, so it is not kept for a store that comes back.
		s.hookBuilt = false
	}
	return nil, err
}

// compileHooks is hooks without the cache. The caller holds cfgMu.
func (s *Store) compileHooks() (*hookSet, error) {
	global, err := s.globalConfig()
	if err != nil {
		return nil, err
	}
	chain, _, err := packageChain(s.fs, s.env, s.dir, global, s.cfg)
	if err != nil {
		return nil, err
	}
	return buildHookSet(global.HookTimeout, s.cfg.HookTimeout, chain.hooks)
}

// InitWithVFS creates an initialised store at root using the provided FS seam
// with the given ID prefix. It is intended for test helpers that need to
// supply a custom FS (e.g. vfs.Mem) without going through the OS-backed Init.
// The FS must already have root visible (MkdirAll is called internally).
// Only packages under sdk/tasks/internal can call this because vfs.FS is
// itself internal; outside callers use Init or Open.
//
// It routes through the same initData as Init, so a store created on a test
// seam has the same invariants as one created in production — in particular
// the ErrStoreExists guard. A fixture that skipped that guard let a regression
// in it survive the whole fast suite.
func InitWithVFS(root, prefix string, fs vfs.FS, opts ...Option) (*Store, error) {
	return initWithSeams(root, prefix, fs, env.NewOS(), exec.NewOS(), opts...)
}

// initWithSeams is InitWithVFS with the environment and process seams given too.
func initWithSeams(root, prefix string, fs vfs.FS, e env.Environment, runner exec.Runner, opts ...Option) (*Store, error) {
	opts = append([]Option{withRunner(runner)}, opts...)
	return initData(root, filepath.Join(root, DataDirName), prefix, fs, e, opts)
}

// Init creates a new data directory under root with the given ID prefix and
// returns an open Store. It fails if a data directory already exists. Options
// (e.g. WithLogger) configure the store.
func Init(root, prefix string, opts ...Option) (*Store, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	return initData(absRoot, filepath.Join(absRoot, DataDirName), prefix, vfs.NewOS(), env.NewOS(), opts)
}

// initData creates a store whose data directory is dir, tracking project root,
// with the given ID prefix, using fs and the environment seam e. It fails
// (ErrStoreExists) if dir already exists. It is the shared creation path for Init
// (local: dir = root/.tasks) and InitCentral (central: dir =
// <central_root>/stores/<name>, root = project path).
//
// e travels with the store because a write reads the per-user config through it
// to inherit global hooks (HOOK-SPEC §3.5). Taking it as a parameter rather than
// calling env.NewOS() here is what lets a caller that already has a seam — the
// central paths, which resolve the home through one — hand the same one on.
func initData(root, dir, prefix string, fs vfs.FS, e env.Environment, opts []Option) (*Store, error) {
	prefix = strings.TrimSpace(prefix)
	if err := validatePrefix(prefix); err != nil {
		return nil, err
	}
	if _, err := fs.Stat(dir); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrStoreExists, dir)
	}
	if err := fs.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	cfg := Config{Prefix: prefix}
	s := &Store{root: root, dir: dir, cfg: cfg, fs: fs, env: e, runner: exec.NewOS(), logger: discardLogger, now: defaultNow}
	s.applyOptions(opts)
	if err := s.writeConfig(cfg); err != nil {
		return nil, err
	}
	return s, nil
}

// Open locates the data directory by walking up from start (or the current
// working directory if start is empty) and loads its config. It performs only
// local discovery — no global config or central registry; consumers that want
// the central fallback call Resolve (CONFIG-SPEC §4). Options configure the store.
func Open(start string, opts ...Option) (*Store, error) {
	fs := vfs.NewOS()
	if start == "" {
		wd, err := fs.Getwd()
		if err != nil {
			return nil, err
		}
		start = wd
	}
	abs, err := filepath.Abs(start)
	if err != nil {
		return nil, err
	}
	root, dir, found, err := findLocalStore(fs, abs)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNoStore
	}
	return openData(root, dir, fs, env.NewOS(), opts)
}

// findLocalStore walks up from start (which must be absolute) looking for a
// DataDirName directory. On success it returns the project root (the parent of
// the data dir) and the data dir itself. found is false when the filesystem root
// is reached without a match.
func findLocalStore(fs vfs.FS, start string) (root, dir string, found bool, err error) {
	abs := start
	for {
		d := filepath.Join(abs, DataDirName)
		if fi, statErr := fs.Stat(d); statErr == nil && fi.IsDir() {
			return abs, d, true, nil
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", "", false, nil
		}
		abs = parent
	}
}

// openData opens an existing store whose data directory is dir, tracking project
// root, using fs and the environment seam e, and loads its config. root is
// reported by Root() and used as the hook working directory — for a central store
// that is the tracked project path, not the parent of dir. It is the shared open
// path for Open (local) and Resolve (central / override).
//
// e is the caller's seam, not env.NewOS(): resolution already holds one, and a
// store that replaced it with the OS environment would read the real per-user
// config for its global hooks (HOOK-SPEC §3.5) however the resolution was
// injected — leaving that inheritance untestable anywhere but the real home.
func openData(root, dir string, fs vfs.FS, e env.Environment, opts []Option) (*Store, error) {
	s := &Store{root: root, dir: dir, fs: fs, env: e, runner: exec.NewOS(), logger: discardLogger, now: defaultNow}
	s.applyOptions(opts)
	cfg, err := s.readConfig()
	if err != nil {
		return nil, err
	}
	s.cfg = cfg
	return s, nil
}

// Root returns the project root directory.
func (s *Store) Root() string { return s.root }

// Dir returns the absolute path to the data directory.
func (s *Store) Dir() string { return s.dir }

// Name returns the central-registry name this store was opened under, or "" for
// a local store, which has no registry entry to take a name from (CONFIG-SPEC
// §3). It identifies the store across projects, which an issue ID does not: a
// prefix is derived from the project directory name, so two projects whose
// directories share a name share a prefix (CONFIG-SPEC §5).
func (s *Store) Name() string { return s.name }

// Prefix returns the configured ID prefix.
func (s *Store) Prefix() string {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.cfg.Prefix
}

// Config returns a copy of the store's configuration (TASK-STORAGE-SPEC §4.2).
// The `use:` list is copied too, so a caller editing the result cannot reach the
// configuration this store is already running with.
func (s *Store) Config() Config {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	cfg := s.cfg
	cfg.Use = clonePackageRefs(s.cfg.Use)
	return cfg
}

// UpdateConfig applies mutate to the store's configuration and writes the
// result (TASK-STORAGE-SPEC §4.2). The read, the mutation and the write all
// happen inside one hold of the store lock, so two processes editing different
// keys cannot discard each other's work — which is what a caller doing
// Config/edit/SetConfig around the lock does.
//
// mutate receives the configuration as it is on disk right now, not the snapshot
// the Store was opened with. Returning an error from it abandons the write.
//
// Prefix is immutable: it is baked into every filename and into every stored
// reference to an issue, so changing it would orphan the whole store. An empty
// or differing Prefix is a validation error rather than a silent no-op.
func (s *Store) UpdateConfig(mutate func(*Config) error) error {
	return s.withLock(func() error {
		cur, err := s.readConfig()
		if err != nil {
			return err
		}
		next := cur
		next.Use = clonePackageRefs(cur.Use)
		if err := mutate(&next); err != nil {
			return err
		}
		if strings.TrimSpace(next.Prefix) == "" {
			return invalid("prefix", "config prefix must not be empty")
		}
		if next.Prefix != cur.Prefix {
			return invalid("prefix", "prefix is immutable: %q is baked into every issue ID in this store, so it cannot be changed to %q", cur.Prefix, next.Prefix)
		}
		// Only what this write introduces is checked. An unusable package fails
		// every later mutation (HOOK-SPEC §3.4), so refusing to add one keeps the
		// failure at the command that caused it — but refusing to write while one
		// is already on disk would also block the command that removes it.
		if strings.TrimSpace(next.HookTimeout) != strings.TrimSpace(cur.HookTimeout) {
			if _, err := parseHookTimeout(next.HookTimeout); err != nil {
				return err
			}
		}
		if err := checkUseChange(cur.Use, next.Use); err != nil {
			return fmt.Errorf("store config: %w", err)
		}
		if err := s.writeConfig(next); err != nil {
			return err
		}
		s.cfgMu.Lock()
		defer s.cfgMu.Unlock()
		s.cfg = next
		// The compiled set is built once per Store. Drop it so a long-lived
		// handle runs the hooks it just wrote, not the ones it opened with.
		s.hookBuilt = false
		s.hookSet, s.hookErr = nil, nil
		return nil
	})
}

// SetConfig replaces the store's configuration wholesale, writing config.yaml
// under the store lock.
//
// It is last-writer-wins by construction: cfg was built from a read that happened
// outside the lock, so a concurrent edit made between that read and this call is
// overwritten. Use UpdateConfig to change one key without discarding the rest.
func (s *Store) SetConfig(cfg Config) error {
	return s.UpdateConfig(func(c *Config) error {
		*c = cfg
		return nil
	})
}

// Packages reports every `use:` entry that applies to this store — the per-user
// config's first, then the store's — with what each one resolves to on this
// machine (CONFIG-SPEC §2, TASK-STORAGE-SPEC §4.2).
//
// It never fails on an entry that will not load: an unusable package is reported
// as its status, because the whole point of the listing is to show the entries a
// mutation would refuse.
func (s *Store) Packages() ([]PackageInfo, error) {
	return scan(s, s.packages)
}

func (s *Store) packages() ([]PackageInfo, error) {
	global, err := s.globalConfig()
	if err != nil {
		return nil, err
	}
	_, infos, _ := packageChain(s.fs, s.env, s.dir, global, s.Config())
	return infos, nil
}

// HookChain returns the effective hook chain for this store, in the order the
// hooks run (HOOK-SPEC §3.5). It is the reading of the two config files plus the
// manifests they name, which is what makes the order inspectable rather than
// merely specified.
//
// Like Packages and GuideTopics it never fails on an entry that will not load:
// it returns the hooks that did. Returning the load error instead emptied the
// listing in precisely the state it exists to explain — one broken package and
// `taskmgr hook list` printed nothing, hiding every gate that was still running.
// What is wrong with an entry is Packages' to report, and it reports all of them
// rather than the first.
func (s *Store) HookChain() ([]HookInfo, error) {
	return scan(s, s.hookChain)
}

func (s *Store) hookChain() ([]HookInfo, error) {
	global, err := s.globalConfig()
	if err != nil {
		return nil, err
	}
	chain, infos, _ := packageChain(s.fs, s.env, s.dir, global, s.Config())
	return hookInfos(chain.hooks, infos), nil
}

// GuideTopics reports the guide fragments contributed by every package that
// applies to this store — the per-user config's first, then the store's, each
// package's fragments in manifest order (HOOK-SPEC §3.7).
//
// It never fails on a package that will not load, and never on a fragment that
// cannot be read: a caller asking for the guide is asking what it can learn, and
// answering "nothing, because one entry is broken" teaches it less than the
// fragments that did load. A package's trouble is `package list`'s to report.
func (s *Store) GuideTopics() ([]GuideTopic, error) {
	return scan(s, s.guideTopics)
}

func (s *Store) guideTopics() ([]GuideTopic, error) {
	global, err := s.globalConfig()
	if err != nil {
		return nil, err
	}
	chain, infos, _ := packageChain(s.fs, s.env, s.dir, global, s.Config())
	return guideTopics(s.fs, chain.guide, infos), nil
}

// InspectPackage reports what one `use:` entry would resolve to for this store,
// without writing it. A command adds an entry only after this says the package
// is usable, so a package that could never run is refused where it was named
// rather than at the next unrelated mutation (HOOK-SPEC §3.4).
func (s *Store) InspectPackage(ref PackageRef) PackageInfo {
	home, _ := taskmgrHome(s.env)
	global, _ := s.globalConfig()
	cfg := s.Config()
	return inspectRef(s.fs, ref, home, s.dir, scopeStore, priorSeen(s.fs, home, s.dir, global, cfg))
}

// globalConfig loads the per-user configuration through the store's seams,
// returning defaults when the home cannot be located (CONFIG-SPEC §1).
func (s *Store) globalConfig() (GlobalConfig, error) {
	home, err := taskmgrHome(s.env)
	if err != nil {
		return GlobalConfig{Version: 1}, nil
	}
	return loadGlobalConfig(s.fs, home)
}

// writeConfig persists cfg, editing the existing document rather than
// regenerating it, so unknown keys and comments survive (configdoc.go).
func (s *Store) writeConfig(cfg Config) error {
	path := filepath.Join(s.dir, ConfigFileName)
	old, err := s.fs.ReadFile(path)
	if err != nil && !vfs.IsNotExist(err) {
		return fmt.Errorf("read config: %w", err)
	}
	data, err := applyConfigToDoc(old, cfg)
	if err != nil {
		return err
	}
	return s.fs.WriteAtomic(path, data, 0o644)
}

func (s *Store) readConfig() (Config, error) {
	data, err := s.fs.ReadFile(filepath.Join(s.dir, ConfigFileName))
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}
	if cfg.Prefix == "" {
		return Config{}, fmt.Errorf("config %s has no prefix", ConfigFileName)
	}
	return cfg, nil
}

func (s *Store) filePath(id string) string {
	return filepath.Join(s.dir, id+FileExt)
}

// closedFilePath returns the path to the .md file for id in the closed/ partition.
func (s *Store) closedFilePath(id string) string {
	return filepath.Join(s.closedDir(), id+FileExt)
}

// closedDir returns the absolute path to the closed/ subdirectory.
func (s *Store) closedDir() string {
	return filepath.Join(s.dir, closedDirName)
}

// isInClosed reports whether the issue with the given id lives in the closed/
// partition (i.e. its .md is not in the hot directory).
func (s *Store) isInClosed(id string) (bool, error) {
	path, err := s.issueFilePath(id)
	return path == s.closedFilePath(id), err
}

// closedStatFn returns a function that checks whether an issue ID exists in the
// closed/ partition using a cheap vfs.Stat (no parse). The returned function is
// safe to call multiple times; each call performs one Stat.
//
// A value outside the ID grammar is in no partition and is never looked up:
// joined onto closed/, a stored "../<open-id>" names the open issue's own file,
// and the blocker would count as resolved while it is open.
//
// Only a missing file means "not closed". Any other failure is returned: a
// closed/ that cannot be read would otherwise turn each closed blocker into an
// open one.
func (s *Store) closedStatFn() closedStat {
	return func(id string) (bool, error) {
		if !validIssueID(id) {
			return false, nil
		}
		_, err := s.fs.Stat(s.closedFilePath(id))
		if vfs.IsNotExist(err) {
			return false, nil
		}
		return err == nil, err
	}
}

// getMutable loads an issue and rejects in-place edits to closed issues.
// Returns ErrImmutable (wrapped with the id) when the issue lives in closed/
// (TASK-STORAGE-SPEC §5). Caller holds the lock.
func (s *Store) getMutable(id string) (*Issue, error) {
	iss, err := s.get(id)
	if err != nil {
		return nil, err
	}
	inClosed, err := s.isInClosed(id)
	if err != nil {
		return nil, err
	}
	if inClosed {
		return nil, fmt.Errorf("%w: %s", ErrImmutable, id)
	}
	return iss, nil
}

// Get loads a single issue by ID. It first looks in the hot directory and
// falls through to closed/ when the file is absent from the hot set.
//
// An overflowed body is resolved transparently: the returned issue always
// carries its full Description, wherever the bytes were stored, and its internal
// flag is cleared so the result is safe to hand to Marshal. This is the single-
// issue path; the bulk read paths deliberately do not resolve (SDK-SPEC §4) —
// use ResolveBody on an issue that came from one of those.
func (s *Store) Get(id string) (*Issue, error) {
	iss, err := s.get(id)
	if err != nil {
		return nil, s.orMoved(err)
	}
	return iss, nil
}

// get is Get for a caller that holds the store lock: withLock checks for a
// moved store once the lock is released.
func (s *Store) get(id string) (*Issue, error) {
	iss, err := s.getUnresolved(id)
	if err != nil {
		return nil, err
	}
	if err := s.resolveBody(iss); err != nil {
		return nil, err
	}
	return iss, nil
}

// orMoved returns ErrStoreMoved when the store directory is gone, and err when
// it is there. A missing file is an ordinary answer in a store — no such issue,
// no comments, no closed/ — and means nothing in one that is gone.
func (s *Store) orMoved(err error) error {
	if errors.Is(err, ErrStoreMoved) {
		return err
	}
	fi, statErr := s.fs.Stat(s.dir)
	if vfs.IsNotExist(statErr) || vfs.IsNotDir(statErr) || (statErr == nil && !fi.IsDir()) {
		return fmt.Errorf("%w: %s", ErrStoreMoved, s.dir)
	}
	return err
}

// scan runs read, which reads several files, and checks the store directory
// after it even when read succeeds: a store that is moved during the read
// leaves a short answer and no error.
func scan[T any](s *Store, read func() (T, error)) (T, error) {
	out, err := read()
	if err := s.orMoved(err); err != nil {
		var none T
		return none, err
	}
	return out, nil
}

// getUnresolved is Get without the body: it performs the same hot→closed
// fall-through, but an overflowed issue comes back with an empty Description and
// bodyExternal set, exactly as the bulk read paths return it.
//
// This is the read primitive for callers that want metadata or mere existence —
// a ref lookup, a duplicate-ID check, the issue behind a comment mutation.
// Resolving inside the shared primitive made all of them read a whole body they
// never look at, and fail outright when the sidecar was missing: a comment on a
// 100 MB doc read 100 MB to learn the doc was there.
//
// A caller that goes on to WRITE the issue must use Get instead. writeFiles
// decides the layout from Description, so rewriting an unresolved issue would
// see an empty body, re-join it inline and delete the sidecar.
//
// A value outside the ID grammar names no issue and is never joined onto a store
// directory: "../<id>" would read the hot file through closed/, and the caller
// would act on an issue it was not given.
func (s *Store) getUnresolved(id string) (*Issue, error) {
	iss, err := s.getHot(id)
	if !errors.Is(err, ErrNotFound) {
		return iss, err
	}
	return s.readIssue(id, s.closedFilePath(id))
}

// getHot is getUnresolved for the hot directory alone.
func (s *Store) getHot(id string) (*Issue, error) {
	return s.readIssue(id, s.filePath(id))
}

func (s *Store) readIssue(id, path string) (*Issue, error) {
	if !validIssueID(id) {
		return nil, errNotFound(id)
	}
	data, err := s.fs.ReadFile(path)
	if vfs.IsNotExist(err) {
		return nil, errNotFound(id)
	}
	if err != nil {
		return nil, err
	}
	return parseIssue(id, id, data)
}

// parseIssue unmarshals the issue file named after id, naming the file label in
// the error. The file must hold that issue: a write takes its path from the id
// in the frontmatter, so a change to a copied file would overwrite the
// original, and a scan would answer for the original from the copy.
func parseIssue(id, label string, data []byte) (*Issue, error) {
	iss, err := Unmarshal(data)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", label, err)
	}
	if iss.ID != id {
		return nil, fmt.Errorf("parse %s: the file holds the id %q, not its own name; correct the id line, or rename or remove the file", label, iss.ID)
	}
	return iss, nil
}

// loadIssuesFromDir scans dir for issue files, skipping subdirectories,
// dot-files, and non-.md entries, and returns the parsed issues. Parse errors
// are wrapped as "parse <errPrefix><name>". The error from ReadDir is returned
// UNWRAPPED so callers can test it with vfs.IsNotExist (allClosed relies on this).
func (s *Store) loadIssuesFromDir(dir, errPrefix string) ([]*Issue, error) {
	entries, err := s.fs.ReadDir(dir)
	if err != nil {
		return nil, err // unwrapped on purpose: allClosed() does vfs.IsNotExist on this
	}
	var issues []*Issue
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, FileExt) {
			continue
		}
		data, err := s.fs.ReadFile(filepath.Join(dir, name))
		if vfs.IsNotExist(err) {
			// Reads take no lock: a close, a reopen or a delete moved the file
			// away after ReadDir listed it.
			continue
		}
		if err != nil {
			return nil, err
		}
		iss, err := parseIssue(strings.TrimSuffix(name, FileExt), errPrefix+name, data)
		if err != nil {
			return nil, err
		}
		issues = append(issues, iss)
	}
	return issues, nil
}

// All loads every issue in the store. Order is by ID for determinism.
func (s *Store) All() ([]*Issue, error) {
	return scan(s, s.allHot)
}

func (s *Store) allHot() ([]*Issue, error) {
	issues, err := s.loadIssuesFromDir(s.dir, "")
	if err != nil {
		return nil, err
	}
	sort.Slice(issues, func(i, j int) bool { return issues[i].ID < issues[j].ID })
	return issues, nil
}

// index loads all hot (active) issues into a map keyed by ID.
func (s *Store) index() (map[string]*Issue, []*Issue, error) {
	all, err := s.allHot()
	if err != nil {
		return nil, nil, err
	}
	m := make(map[string]*Issue, len(all))
	for _, iss := range all {
		m[iss.ID] = iss
	}
	return m, all, nil
}

// allClosed loads all issues from the closed/ partition. Returns an empty
// slice if closed/ does not exist.
func (s *Store) allClosed() ([]*Issue, error) {
	issues, err := s.loadIssuesFromDir(s.closedDir(), "closed/")
	if err != nil {
		if vfs.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return issues, nil
}

// nextID allocates a fresh, collision-resistant ID: a random base36 token (see
// newIDFromNames in ids.go). There is no counter file and no high-water scan, so
// issues created in parallel on different branches no longer collide on merge.
//
// This method reads BOTH the hot directory AND the closed/ subdirectory via the
// vfs seam and passes the union to newIDFromNames, which retries against those
// existing names as defence in depth so an ID never collides within one store.
// If closed/ does not yet exist, it is treated as empty (TASK-STORAGE-SPEC §3).
func (s *Store) nextID() (string, error) {
	if err := s.checkPrefix(); err != nil {
		return "", err
	}
	names, err := s.issueFileNames()
	if err != nil {
		return "", err
	}
	return newIDFromNames(s.cfg.Prefix, names), nil
}

// checkPrefix refuses to allocate an ID from a configured prefix that gives no
// valid one: no read would accept the ID, and a prefix with a path separator
// would put the file outside the store. Init refuses more, a prefix over
// maxPrefixLen; an older version accepted one, and its store stays writable.
func (s *Store) checkPrefix() error {
	if validIssueID(s.cfg.Prefix + "-" + strings.Repeat("0", idTokenLen)) {
		return nil
	}
	return fmt.Errorf("%s: invalid prefix %q: it gives no valid issue ID", filepath.Join(s.dir, ConfigFileName), s.cfg.Prefix)
}

// issueFileNames lists the entry names of the hot directory and of closed/: the
// names a fresh ID must not repeat.
func (s *Store) issueFileNames() ([]string, error) {
	hotEntries, err := s.fs.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(hotEntries))
	for _, e := range hotEntries {
		names = append(names, e.Name())
	}

	// Absent dir → treat as empty.
	closedEntries, err := s.fs.ReadDir(s.closedDir())
	if err != nil && !vfs.IsNotExist(err) {
		return nil, fmt.Errorf("scan closed dir: %w", err)
	}
	for _, e := range closedEntries {
		names = append(names, e.Name())
	}
	return names, nil
}

// validateNewID checks a caller-supplied issue ID (CreateInput.ID): it must
// match the ID grammar, carry the store prefix, and not already exist in any
// partition. Auto-allocated IDs skip this — they are well-formed by
// construction and unique by allocation.
func (s *Store) validateNewID(id string) error {
	if !validIssueID(id) {
		return invalid("id", "%q is not a valid issue ID", id)
	}
	if !strings.HasPrefix(id, s.cfg.Prefix+"-") {
		return invalid("id", "%q does not carry the store prefix %q", id, s.cfg.Prefix)
	}
	// Existence only — no reason to read an overflowed body to say "taken".
	if _, err := s.getUnresolved(id); err == nil {
		return fmt.Errorf("%w: %s", ErrAlreadyExists, id)
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}

// resolveID returns the issue ID to use: a freshly allocated one when raw is
// empty (after trimming), or raw itself once validated as a usable new ID.
// Caller holds the lock.
func (s *Store) resolveID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return s.nextID()
	}
	if err := s.validateNewID(id); err != nil {
		return "", err
	}
	return id, nil
}

// allocateIDs returns one ID per entry of a set: the entry's own when it supplies
// one, a fresh one otherwise, none repeated inside the set. The store is listed
// once for the whole set, and only when an entry needs a fresh ID. On a refusal,
// failed is the index of the entry at fault, or -1 when the store could not be
// listed. Caller holds the lock.
func (s *Store) allocateIDs(entries []BatchEntry) (ids []string, failed int, err error) {
	ids = make([]string, len(entries))
	var taken map[string]struct{}
	for i, e := range entries {
		id := strings.TrimSpace(e.ID)
		switch {
		case id == "":
			if taken == nil {
				if err := s.checkPrefix(); err != nil {
					return nil, -1, err
				}
				names, err := s.issueFileNames()
				if err != nil {
					return nil, -1, err
				}
				taken = idsOfNames(s.cfg.Prefix, names)
				for _, earlier := range ids[:i] {
					taken[earlier] = struct{}{}
				}
			}
			id = newID(s.cfg.Prefix, taken)
		case slices.Contains(ids[:i], id):
			return nil, i, fmt.Errorf("%w: %s", ErrAlreadyExists, id)
		default:
			if err := s.validateNewID(id); err != nil {
				return nil, i, err
			}
		}
		if taken != nil {
			taken[id] = struct{}{}
		}
		ids[i] = id
	}
	return ids, -1, nil
}

// buildIssue assembles an *Issue from the shared fields common to Create and
// Import, applying the identical defaulting both callers need: Title/Creator
// trimmed, Type defaulted to TypeTask when empty, Priority defaulted to
// PriorityDefault unless overridden, and Labels/BlockedBy/Related deduped. The
// status and timestamps are passed in by the caller; the closed end-state
// (Closed/CloseReason) is left to the caller (Import) since Create never sets it.
func buildIssue(id string, in issueFields, status Status, created, updated time.Time) *Issue {
	iss := &Issue{
		ID:          id,
		Title:       strings.TrimSpace(in.Title),
		Status:      status,
		Type:        in.Type,
		Priority:    PriorityDefault,
		Assignee:    in.Assignee,
		Creator:     strings.TrimSpace(in.Creator),
		Agent:       strings.TrimSpace(in.Agent),
		Session:     strings.TrimSpace(in.Session),
		Labels:      dedupe(in.Labels),
		Parent:      in.Parent,
		BlockedBy:   dedupe(in.BlockedBy),
		Related:     dedupe(in.Related),
		Created:     created,
		Updated:     updated,
		Description: in.Description,
	}
	if iss.Type == "" {
		iss.Type = TypeTask
	}
	if in.Priority != nil {
		iss.Priority = *in.Priority
	}
	return iss
}

// issueFields carries the issue payload shared by CreateInput and ImportInput
// so buildIssue can assemble the common end-state from either caller.
type issueFields struct {
	Title       string
	Description string
	Type        Type
	Priority    *int
	Assignee    string
	Creator     string
	Agent       string
	Session     string
	Labels      []string
	Parent      string
	BlockedBy   []string
	Related     []string
}

// writeIssue atomically writes an issue to disk via the FS seam. The
// caller must hold the store lock.
//
// Defense-in-depth (TASK-STORAGE-SPEC §5): if the issue's id already exists
// in closed/, writing to the hot dir would either duplicate it across both
// partitions or silently resurrect it. We detect this here as a belt-and-
// braces guard; callers are expected to check isInClosed before reaching this
// point, but this prevents any future caller from bypassing that check.
func (s *Store) writeIssue(iss *Issue) error {
	inClosed, err := s.isInClosed(iss.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if inClosed {
		return fmt.Errorf("%w: %s", ErrImmutable, iss.ID)
	}
	return s.writeFiles(iss, func(md []byte) error {
		return s.fs.WriteAtomic(s.filePath(iss.ID), md, 0o644)
	})
}

// withLock runs fn while holding both the in-process mutex and the advisory
// flock, so writers serialize across goroutines within one process AND across
// concurrent taskmgr processes on the same host.
//
// Lock order (must be consistent everywhere to avoid deadlock):
//  1. s.mu  — in-process mutex (acquired first)
//  2. flock — cross-process advisory lock (acquired second)
//
// All public mutation methods call withLock exactly once at their outermost
// level. Internal helpers (writeIssue, closeMove, reopenWrite, checkRefsWith,
// migrateInlineComments) run inside the fn closure — they must NOT call
// withLock themselves, or the non-reentrant Mutex will deadlock.
// Reads (Get, All, Comments, …) are intentionally lock-free.
//
// A failure is checked for a moved store after the lock is released. A denial
// keeps its own error: the gate decided, and nothing was written.
func (s *Store) withLock(fn func() error) error {
	err := s.runLocked(fn)
	var denied *HookDeniedError
	if err == nil || errors.As(err, &denied) {
		return err
	}
	return s.orMoved(err)
}

func (s *Store) runLocked(fn func() error) error {
	release, err := s.lock()
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

// lock takes mu and then the flock, and returns the func that releases both.
// Without a lock timeout it waits as long as a holder holds either. With one,
// a goroutine waits for both exactly as an unbounded writer does, so it keeps
// its place among the other waiters, and lock gives up with ErrStoreBusy when
// the timeout runs out first, and logs store_busy: the write wrote nothing.
// The goroutine then goes on waiting, and releases both locks as soon as it
// holds them: a flock wait cannot be cancelled.
func (s *Store) lock() (release func(), err error) {
	if s.lockTimeout <= 0 {
		return s.lockWait()
	}
	type taken struct {
		release func()
		err     error
	}
	got := make(chan taken, 1)
	go func() {
		release, err := s.lockWait()
		got <- taken{release, err}
	}()
	timer := time.NewTimer(s.lockTimeout)
	defer timer.Stop()
	select {
	case t := <-got:
		return t.release, t.err
	case <-timer.C:
		go func() {
			if t := <-got; t.err == nil {
				t.release()
			}
		}()
		s.logger.LogAttrs(context.Background(), slog.LevelWarn, "store_busy",
			slog.String("store", s.dir),
			slog.Int64("waited_ms", s.lockTimeout.Milliseconds()),
		)
		return nil, fmt.Errorf("%w: %s: another writer held the write lock for %s", ErrStoreBusy, s.dir, s.lockTimeout)
	}
}

// lockWait is lock without a time limit.
func (s *Store) lockWait() (release func(), err error) {
	s.mu.Lock()
	unlock, err := lockStoreDir(s.fs, s.dir)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	return func() {
		_ = unlock()
		s.mu.Unlock()
	}, nil
}

// lockStoreDir takes the advisory write lock of the store in dir, the flock
// half of withLock. A caller with no Store for the directory — a move — takes
// the lock every writer of that store serializes on.
func lockStoreDir(fs vfs.FS, dir string) (func() error, error) {
	unlock, err := fs.LockDir(dir, lockFileName)
	if errors.Is(err, vfs.ErrDirMoved) {
		return nil, fmt.Errorf("%w while this write waited for its lock: %s; run the command again", ErrStoreMoved, dir)
	}
	return unlock, err
}

// CreateInput describes a new issue. Zero values fall back to sensible
// defaults (TypeTask, PriorityDefault, StatusOpen).
type CreateInput struct {
	// ID, when non-empty, is used verbatim instead of allocating a fresh one.
	// It must carry the store prefix, match the ID grammar, and not already
	// exist. This is an escape hatch for import/migration (and test fixtures)
	// that need to preserve known IDs; normal callers leave it empty and let
	// the store allocate a collision-resistant ID.
	ID          string
	Title       string
	Description string
	Type        Type
	Priority    *int
	Assignee    string
	Creator     string
	// Agent and Session record the coding-agent session filing on the Creator's
	// behalf; leave both empty when a person is filing directly. The store takes
	// them verbatim — it never reads its own environment to guess them.
	Agent     string
	Session   string
	Labels    []string
	Parent    string
	BlockedBy []string
	Related   []string
}

// Create validates and writes a new issue, allocating its ID. It runs the
// create lifecycle hooks (HOOK-SPEC §4): a pre-create gate can refuse the write
// (returning *HookDeniedError, nothing written); post-create hooks notify after
// it commits. Hints and post-hook warnings are returned in the MutationResult.
func (s *Store) Create(in CreateInput) (*MutationResult, error) {
	results, _, err := s.createSet([]BatchEntry{{CreateInput: in}})
	if err != nil {
		return nil, err
	}
	return results[0], nil
}

func (in CreateInput) fields() issueFields {
	return issueFields{
		Title:       in.Title,
		Description: in.Description,
		Type:        in.Type,
		Priority:    in.Priority,
		Assignee:    in.Assignee,
		Creator:     in.Creator,
		Agent:       in.Agent,
		Session:     in.Session,
		Labels:      in.Labels,
		Parent:      in.Parent,
		BlockedBy:   in.BlockedBy,
		Related:     in.Related,
	}
}

// CreateBatch creates a set of issues that may reference each other, all or
// nothing. An entry's Parent, BlockedBy and Related accept the Ref of another
// entry as well as the ID of an existing issue, in any order.
//
// Under one lock it allocates every ID, validates every entry against the store
// as it will be once the whole set exists, and runs every entry's pre-create
// hooks — all before the first write. A refusal of any entry returns a
// *BatchEntryError and writes nothing. Post-create hooks run after the set is on
// disk, one issue at a time, in entry order. The results are in entry order.
//
// The guarantee covers refusal, not a crash: each file lands atomically, but a
// process killed between two of them leaves the earlier issues filed.
func (s *Store) CreateBatch(entries []BatchEntry) ([]*MutationResult, error) {
	if len(entries) == 0 {
		return nil, invalid("entries", "the set is empty")
	}
	if len(entries) > maxBatchEntries {
		return nil, invalid("entries", "too many entries: %d (max %d)", len(entries), maxBatchEntries)
	}
	var results []*MutationResult
	failed, err := edgeNamingNothing(entries)
	if err == nil {
		results, failed, err = s.createSet(entries)
	}
	// A store that is gone is no fault of the entry that met it.
	if failed >= 0 && !errors.Is(err, ErrStoreMoved) {
		refs, _ := batchRefs(entries)
		return nil, &BatchEntryError{Index: failed, Ref: refs[failed], Err: err}
	}
	return results, err
}

// createSet is the one create path: Create runs it with a single entry. When an
// entry is at fault, failed is its index and err the error for that entry alone;
// failed is -1 on success and for a failure no entry owns.
func (s *Store) createSet(entries []BatchEntry) (results []*MutationResult, failed int, err error) {
	hs, err := s.hooks()
	if err != nil {
		return nil, -1, err
	}
	issues := make([]*Issue, len(entries))
	preHints := make([][]string, len(entries))
	failed = -1
	err = s.withLock(func() error {
		ids, i, err := s.allocateIDs(entries)
		if err != nil {
			failed = i
			return err
		}
		inputs, i, err := resolveBatchRefs(s.cfg.Prefix, entries, ids)
		if err != nil {
			failed = i
			return err
		}
		now := s.now()
		for i, in := range inputs {
			issues[i] = buildIssue(in.ID, in.fields(), StatusOpen, now, now)
			if err := s.validateWrite(issues[i]); err != nil {
				failed = i
				return err
			}
		}
		idx, _, err := s.index()
		if err != nil {
			return err
		}
		for _, iss := range issues {
			idx[iss.ID] = iss
		}
		// The index holds the whole set, so an edge to a later entry resolves and
		// a cycle that runs through several entries is found.
		for i, iss := range issues {
			if err := s.checkRefsWith(iss, idx); err != nil {
				failed = i
				return namedByRef(err, entries, ids)
			}
		}
		var allowedHints []string
		for i, iss := range issues {
			hints, denial, err := s.runPre(hs, transCreate.preEvent(), nil, iss, idx)
			if denial != nil {
				// The hints of the entries that passed would otherwise be lost
				// with the set.
				denial.Hints = append(allowedHints, denial.Hints...)
				err = denial
			}
			if err != nil {
				failed = i
				return err
			}
			preHints[i] = hints
			allowedHints = append(allowedHints, hints...)
		}
		order := batchWriteOrder(issues)
		for n, i := range order {
			if err := s.writeIssue(issues[i]); err != nil {
				s.logIOError(string(transCreate), issues[i].ID, err)
				failed = i
				return errors.Join(err, s.removeCreated(issues, order[:n+1]))
			}
		}
		for _, iss := range issues {
			s.logWrite(transCreate, iss.ID)
		}
		return nil
	})
	if err != nil {
		return nil, failed, err
	}
	results = make([]*MutationResult, len(issues))
	for i, iss := range issues {
		results[i] = s.postFinish(hs, true, transCreate, nil, iss, preHints[i])
	}
	return results, -1, nil
}

// removeCreated deletes the files of the issues a failed set already wrote —
// those at the given indexes, the last of which may be half-written (a sidecar
// without its .md). It returns what it could not remove, so the caller's error
// names every issue left behind.
func (s *Store) removeCreated(all []*Issue, written []int) error {
	var left []error
	for _, i := range written {
		id := all[i].ID
		left = append(left, s.removeWritten(id, []string{s.filePath(id), s.contentPath(id)}))
	}
	return errors.Join(left...)
}

// removeWritten deletes those of paths, files of the issue id, that exist. It
// returns what it could not remove.
func (s *Store) removeWritten(id string, paths []string) error {
	var left []error
	for _, path := range paths {
		if err := s.fs.Remove(path); err != nil && !vfs.IsNotExist(err) {
			left = append(left, fmt.Errorf("%s was written and could not be removed: %w", id, err))
		}
	}
	return errors.Join(left...)
}

// undoOnFailure runs write, which writes the files of the new issue id. When it
// fails, undoOnFailure removes the files write created, and keeps a sidecar that
// was there before. The caller holds the store lock and got id from resolveID,
// so neither partition holds an issue file of that id.
func (s *Store) undoOnFailure(id string, write func() error) error {
	created := []string{s.filePath(id), s.closedFilePath(id)}
	for _, path := range []string{s.contentPath(id), s.commentsPath(id)} {
		_, err := s.fs.Stat(path)
		switch {
		case vfs.IsNotExist(err):
			created = append(created, path)
		case err != nil:
			return err
		}
	}
	if err := write(); err != nil {
		return errors.Join(err, s.removeWritten(id, created))
	}
	return nil
}

// UpdateInput holds partial changes. Nil pointer fields are left unchanged.
type UpdateInput struct {
	Title        *string
	Description  *string
	Status       *Status
	Type         *Type
	Priority     *int
	Assignee     *string
	Parent       *string
	SetLabels    []string // replace the label set wholesale
	AddLabels    []string
	RemoveLabels []string
	ClearLabels  bool // start from no labels; the other three then apply
}

// Update applies a partial update to an issue.
//
// Status routing (TASK-STORAGE-SPEC §5 / CLI-SPEC §4):
//   - Setting Status to StatusClosed routes through Close (moves .md to closed/).
//   - Setting Status to a non-closed value on a closed issue routes through Reopen
//     (moves .md back to hot dir), then applies the remaining field changes.
func (s *Store) Update(id string, in UpdateInput) (*MutationResult, error) {
	return s.runTransition(id, transitionRequest{
		method: transUpdate,
		status: in.Status,
		edit:   func(iss *Issue) { applyNonStatusFields(iss, in) },
	})
}

// transitionRequest is what Update, Close or Reopen asks of runTransition.
type transitionRequest struct {
	method transition   // the method called; the transition is requestedTransition's answer
	status *Status      // nil leaves the status as it is
	reason string       // "" leaves the close reason as it is
	edit   func(*Issue) // every other field change
}

// runTransition makes the one gated write behind Update, Close and Reopen, or
// none when the issue is already as requested (HOOK-SPEC §2.1).
func (s *Store) runTransition(id string, req transitionRequest) (*MutationResult, error) {
	hs, err := s.hooks()
	if err != nil {
		return nil, err
	}
	var old, newIss *Issue
	var trans transition
	var preHints []string
	var fired bool
	err = s.withLock(func() error {
		iss, err := s.get(id)
		if err != nil {
			return err
		}
		trans, err = s.requestedTransition(iss, req)
		if err != nil {
			return err
		}
		if trans == "" {
			newIss = iss
			return nil
		}

		old = cloneIssue(iss)
		if req.edit != nil {
			req.edit(iss)
		}
		var idx map[string]*Issue
		if trans == transClose && req.method == transUpdate {
			// Checked while the issue is still active: a change of partition makes
			// every stored edge count as new (edgesUnchanged), and a stored bad edge
			// must not stop a close.
			if idx, err = s.checkTransition(iss, req.method); err != nil {
				return err
			}
			s.applyStatus(iss, trans, req)
			iss.Updated = iss.Closed
		} else {
			s.applyStatus(iss, trans, req)
			iss.Updated = s.now()
			if trans == transUpdate && issuesEqualIgnoringUpdated(old, iss) {
				newIss = old
				return nil
			}
			if idx, err = s.checkTransition(iss, req.method); err != nil {
				return err
			}
		}

		preHints, err = s.gateWrite(hs, trans, old, iss, idx, func() error {
			switch trans {
			case transClose:
				return s.closeMove(iss)
			case transReopen:
				return s.reopenWrite(iss)
			default:
				return s.writeIssue(iss)
			}
		})
		if err != nil {
			return err
		}
		newIss, fired = iss, true
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.postFinish(hs, fired, trans, old, newIss, preHints), nil
}

// requestedTransition returns the transition req makes of the stored iss, or ""
// when Close or Reopen finds nothing to do.
//
// An issue can be closed by its status alone, outside closed/: a hand edit, or a
// close that stopped before its last rename, leaves that. Close then completes
// the move, and Reopen reopens it.
func (s *Store) requestedTransition(iss *Issue, req transitionRequest) (transition, error) {
	if req.method == transUpdate {
		requested := *iss
		if req.status != nil {
			requested.Status = *req.status
		}
		trans := classify(iss, &requested)
		if trans == transUpdate && iss.IsClosed() {
			return "", fmt.Errorf("%w: %s", ErrImmutable, iss.ID)
		}
		return trans, nil
	}
	inClosed, err := s.isInClosed(iss.ID)
	if err != nil {
		return "", err
	}
	if req.method == transClose && inClosed || req.method == transReopen && !inClosed && !iss.IsClosed() {
		return "", nil
	}
	return req.method, nil
}

// checkTransition refuses what the method may not write, before any hook runs.
// It returns the hot index when the check built one.
func (s *Store) checkTransition(iss *Issue, method transition) (map[string]*Issue, error) {
	switch method {
	case transReopen:
		// Not the other checks of Update: a closed issue takes no edit, so Reopen
		// has to accept a stored fault for it to be repaired at all (SDK-SPEC §4).
		return nil, reopenCycle(iss, s.getHot)
	case transClose:
		return nil, s.validateWrite(iss)
	default:
		return s.validateAndIndex(iss)
	}
}

// applyNonStatusFields applies all UpdateInput fields except Status to iss.
func applyNonStatusFields(iss *Issue, in UpdateInput) {
	if in.Title != nil {
		iss.Title = strings.TrimSpace(*in.Title)
	}
	if in.Description != nil {
		// As it will be stored, so that the same body again is no change.
		iss.Description = trimBody(*in.Description)
	}
	if in.Type != nil {
		iss.Type = *in.Type
	}
	if in.Priority != nil {
		iss.Priority = *in.Priority
	}
	if in.Assignee != nil {
		iss.Assignee = *in.Assignee
	}
	if in.Parent != nil {
		iss.Parent = *in.Parent
	}
	applyLabels(iss, in)
}

// applyStatus sets the requested status and the close fields that trans needs
// with it.
func (s *Store) applyStatus(iss *Issue, trans transition, req transitionRequest) {
	switch trans {
	case transClose:
		// A closed issue without a time is a hand edit of the status alone.
		if !iss.IsClosed() || iss.Closed.IsZero() {
			iss.Closed = s.now()
		}
		if req.reason != "" {
			iss.CloseReason = req.reason
		}
	case transReopen:
		iss.Closed = time.Time{}
		iss.CloseReason = ""
	}
	if req.status != nil {
		iss.Status = *req.status
	}
}

func applyLabels(iss *Issue, in UpdateInput) {
	switch {
	case in.SetLabels != nil:
		iss.Labels = dedupe(in.SetLabels)
	case in.ClearLabels:
		iss.Labels = nil
	}
	if len(in.AddLabels) > 0 {
		iss.Labels = dedupe(append(iss.Labels, in.AddLabels...))
	}
	if len(in.RemoveLabels) > 0 {
		remove := make(map[string]struct{}, len(in.RemoveLabels))
		for _, l := range in.RemoveLabels {
			remove[l] = struct{}{}
		}
		kept := iss.Labels[:0]
		for _, l := range iss.Labels {
			if _, drop := remove[l]; !drop {
				kept = append(kept, l)
			}
		}
		iss.Labels = kept
	}
}

// Close stamps the issue closed and moves its .md to closed/.
//
// Idempotent (CLI-SPEC §"taskmgr close", SDK-SPEC §4): if the issue is already
// closed, Close returns a successful no-op — the existing closed issue is
// returned and no file write occurs. The supplied reason is silently ignored
// on a re-close; the original close_reason from the first Close call is
// preserved. This keeps the "closed issues are immutable in place"
// (TASK-STORAGE-SPEC §5) invariant intact — no hot-dir write is attempted.
//
// To change the close_reason of an already-closed issue, Reopen it first,
// then Close again with the new reason.
//
// Use Reopen to restore mutability, or AddComment to append a post-close note.
func (s *Store) Close(id, reason string) (*MutationResult, error) {
	closed := StatusClosed
	return s.runTransition(id, transitionRequest{method: transClose, status: &closed, reason: reason})
}

// closeMove writes the issue to closed/ and removes its hot-dir file.
// It must be called while holding the store lock.
//
// Sequence (no-torn-state guarantee):
//  1. MkdirAll closed/ (idempotent).
//  2. WriteAtomic to closed/<id>.md — if this fails, the hot-dir file is
//     untouched and the caller sees an error with the issue still open.
//  3. vfs.Rename hot/<id>.md → closed/<id>.md — atomic rename over the
//     already-written closed file. This is the git rename that preserves
//     file history. If it fails, closed/ has the new content and hot/ has
//     the old; Get falls through to closed/ and returns the closed version —
//     a recoverable inconsistency that resolves on the next successful close.
//
// In practice (real osFS), WriteAtomic + Rename together behave like a
// single atomic move because WriteAtomic internally uses temp+rename within
// closed/, and the final Rename from hot to closed is the git history anchor.
func (s *Store) closeMove(iss *Issue) error {
	// Step 1: ensure closed/ exists.
	if err := s.fs.MkdirAll(s.closedDir(), 0o755); err != nil {
		return fmt.Errorf("create closed dir: %w", err)
	}
	// Steps 2-4 write the .md; the body sidecar, if any, is written first and
	// stays in content/ regardless of partition — only the .md moves on close
	// (TASK-STORAGE-SPEC §4.6, mirroring the comment sidecar rule in §4.4.6).
	return s.writeFiles(iss, func(data []byte) error {
		return s.closeMoveMD(iss.ID, data)
	})
}

// closeMoveMD performs steps 2-4 of the close: write the closed-state content to
// closed/<id>.md, write it to the hot path, then rename hot over closed so git
// records a rename rather than a delete plus an add.
func (s *Store) closeMoveMD(id string, data []byte) error {
	closedPath := s.closedFilePath(id)
	fi, err := s.fs.Stat(s.filePath(id))
	if vfs.IsNotExist(err) {
		// An import that lands closed: there is no hot file yet.
		return s.fs.WriteAtomic(closedPath, data, 0o644)
	}
	if err != nil {
		return err
	}
	if err := s.fs.WriteAtomic(closedPath, data, fi.Mode().Perm()); err != nil {
		return err
	}
	// Step 3: rename the hot-dir file over the closed-dir file (git rename).
	// This is a rename of the original hot file → closed, which git tracks as a
	// rename. WriteAtomic in step 2 wrote the updated content; the rename in
	// step 3 replaces it with the original-path-named file. To preserve both the
	// updated content AND the git rename, we write the updated content to the
	// hot-dir file first and then rename it over the closed/ file.
	hotPath := s.filePath(id)
	if err := s.fs.WriteAtomic(hotPath, data, 0o644); err != nil {
		// Hot-dir write failed; closed/ already has the new content. Return the
		// error; Get will fall through to closed/ and find the closed issue.
		return err
	}
	return s.fs.Rename(hotPath, closedPath)
}

// Reopen moves a closed issue back to the active set, clears its closed
// timestamp/reason, sets status open, and bumps updated. It runs the reopen
// lifecycle hooks (HOOK-SPEC §4): a pre-reopen gate can refuse; post-reopen
// hooks notify after the move commits.
func (s *Store) Reopen(id string) (*MutationResult, error) {
	open := StatusOpen
	return s.runTransition(id, transitionRequest{method: transReopen, status: &open})
}

// reopenWrite moves a reopened issue's .md from closed/ back to the hot dir,
// writing the supplied (already-materialized and validated) end-state. The
// caller holds the store lock. It renames the file to the hot dir, preserving git
// rename history, and writes the content there. An issue that is closed by its
// status alone is in the hot dir already.
func (s *Store) reopenWrite(iss *Issue) error {
	src := s.closedFilePath(iss.ID)
	dst := s.filePath(iss.ID)
	inClosed, err := s.isInClosed(iss.ID)
	if err != nil {
		return err
	}
	return s.writeFiles(iss, func(data []byte) error {
		if !inClosed {
			if err := s.fs.WriteAtomic(dst, data, 0o644); err != nil {
				return err
			}
			// A close that stopped before its last rename left a copy in closed/.
			// The reopen has landed, so a failure here is not one of the write: the
			// copy is inert, because the hot file wins.
			_ = s.fs.Remove(src)
			return nil
		}
		// Move first: a file in closed/ is never edited in place (§5).
		if err := s.fs.Rename(src, dst); err != nil {
			return err
		}
		if err := s.fs.WriteAtomic(dst, data, 0o644); err != nil {
			return errors.Join(err, s.fs.Rename(dst, src))
		}
		return nil
	})
}

// addEdge appends target to the edge list selected by list on issue id, then
// validates and writes. Adding an edge that is already present is a no-op and
// succeeds. field and selfMsg name the *ValidationError for a self-edge; op is
// the log op for an I/O failure. The caller must not hold the lock.
//
// A fault the list already stores refuses the add, as any violation in a field
// the write changes does: storedEdgeFault rewords it, with removeCmd.
func (s *Store) addEdge(id, target string, list edgeList, field, selfMsg, removeCmd, op string) error {
	return s.withLock(func() error {
		iss, err := s.getMutable(id)
		if err != nil {
			return err
		}
		if id == target {
			return invalid(field, "%s", selfMsg)
		}
		cur := list(iss)
		for _, existing := range *cur {
			if existing == target {
				return nil // already present; idempotent
			}
		}
		idx, _, err := s.index()
		if err != nil {
			return err
		}
		stored := *cur
		refused := func(err error) error {
			*cur = stored
			return storedEdgeFault(err, iss, idx, target, field, selfMsg, removeCmd)
		}
		*cur = append(*cur, target)
		iss.Updated = s.now()
		if err := s.checkRefsWith(iss, idx); err != nil {
			return refused(err)
		}
		if err := s.writeIssue(iss); err != nil {
			s.logIOError(op, iss.ID, err)
			return refused(err)
		}
		return nil
	})
}

// removeEdge drops target from the edge list selected by list on issue id.
// Removing an edge that is not present writes nothing: no Updated bump, no
// file rewrite, no log record. The caller must not hold the lock.
func (s *Store) removeEdge(id, target string, list edgeList, op string) error {
	return s.withLock(func() error {
		iss, err := s.getMutable(id)
		if err != nil {
			return err
		}
		if !dropEdge(list(iss), target) {
			return nil // absent; nothing to write
		}
		iss.Updated = s.now()
		if err := s.writeIssue(iss); err != nil {
			s.logIOError(op, iss.ID, err)
			return err
		}
		return nil
	})
}

// AddDep records that dependent is blocked by blocker.
func (s *Store) AddDep(dependent, blocker string) error {
	return s.addEdge(dependent, blocker, blockedByOf, "blocked_by", "issue cannot block itself", "dep rm", opDepAdd)
}

// RemoveDep removes a blocker from dependent. Removing a blocker that is not
// present is a no-op: nothing is written and Updated is not bumped.
func (s *Store) RemoveDep(dependent, blocker string) error {
	return s.removeEdge(dependent, blocker, blockedByOf, opDepRemove)
}

// AddRelated records a non-blocking "related" reference from issueID to otherID.
// Idempotent; rejects self-reference and dangling refs (no cycle check — related
// is non-blocking and legitimately symmetric). The edge is stored one-directional
// on issueID; the inverse is derived on read (Detail.RelatedRefs is the symmetric
// union), so the link surfaces from both issues.
func (s *Store) AddRelated(issueID, otherID string) error {
	return s.addEdge(issueID, otherID, relatedOf, "related", "issue cannot relate to itself", "rel rm", opRelAdd)
}

// RemoveRelated severs the related link between issueID and otherID. Because the
// relationship is symmetric, it removes the edge from BOTH sides' stored lists so
// the link is truly gone regardless of which side recorded it. The primary side
// (issueID) must be writable (closed → ErrImmutable, mirroring RemoveDep); the
// inverse side is best-effort (skipped if otherID is absent or closed/immutable).
func (s *Store) RemoveRelated(issueID, otherID string) error {
	return s.withLock(func() error {
		iss, err := s.getMutable(issueID)
		if err != nil {
			return err
		}
		if dropEdge(relatedOf(iss), otherID) {
			iss.Updated = s.now()
			if err := s.writeIssue(iss); err != nil {
				s.logIOError(opRelRemove, iss.ID, err)
				return err
			}
		}

		// Inverse side: best-effort. Absent or closed → leave it (a closed issue
		// is immutable, and the active view never derives inverses from closed/).
		// A value outside the ID grammar names no issue, so Get answers not-found
		// for it and it has no inverse side.
		other, err := s.get(otherID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil
			}
			return err
		}
		otherClosed, err := s.isInClosed(otherID)
		if err != nil {
			return err
		}
		if otherClosed {
			return nil
		}
		if dropEdge(relatedOf(other), issueID) {
			other.Updated = s.now()
			if err := s.writeIssue(other); err != nil {
				s.logIOError(opRelRemove, other.ID, err)
				return err
			}
		}
		return nil
	})
}

// checkRefsWith runs checkRefs on iss against the closed/ partition and the
// issue as stored. Caller holds the lock.
//
// The hot index is the caller's, and is overlaid with iss. A gated mutation
// builds it once and shares it between reference-checking and the hook `when`
// row, avoiding a second whole-store scan under the lock (HOOK-SPEC §8).
func (s *Store) checkRefsWith(iss *Issue, idx map[string]*Issue) error {
	idx[iss.ID] = iss // include the (possibly new) issue itself
	return checkRefs(iss, idx, s.closedStatFn(), s.getUnresolved)
}

// Labels returns the sorted set of distinct labels in use across all issues.
func (s *Store) Labels() ([]string, error) {
	all, err := s.All()
	if err != nil {
		return nil, err
	}
	set := map[string]struct{}{}
	for _, iss := range all {
		for _, l := range iss.Labels {
			set[l] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for l := range set {
		out = append(out, l)
	}
	sort.Strings(out)
	return out, nil
}

// Watch signals each change to the store, from any process and from this
// handle alike: an issue, a comment, a body sidecar or the configuration that
// is written, moved or removed, by the engine or by hand.
//
// A value on the channel says "the store changed since your last receive, read
// it again". It carries nothing else. Changes that arrive close together give
// one signal, and a signal that is not received yet absorbs the next one, so a
// slow consumer never falls behind. A signal can be redundant: it reports that
// files changed, not that any query now answers differently.
//
// The channel closes when ctx is done, when the store directory is removed or
// renamed, or when the operating system refuses the watch on a subdirectory
// that appeared after the start. The close carries no cause: call Watch again,
// and that call returns the error when the cause still holds. Call it on a new
// handle to follow a moved store. A rename of a directory above the store is
// not reported: the channel stays open, and a read through this handle returns
// ErrStoreMoved.
//
// Call Watch before the first read, or a change between the two is missed.
func (s *Store) Watch(ctx context.Context) (<-chan struct{}, error) {
	changes, err := s.fs.Watch(ctx, s.dir, []string{closedDirName, commentsDirName, contentDirName})
	if err != nil {
		return nil, s.orMoved(fmt.Errorf("watch store: %w", err))
	}
	return mergeChanges(changes), nil
}

func dedupe(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	var out []string
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

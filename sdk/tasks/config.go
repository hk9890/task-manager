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
	"fmt"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/hk9890/task-manager/sdk/tasks/internal/env"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

// This file is the imperative shell for the per-user configuration (CONFIG-SPEC
// §1–§2): locating the taskmgr home and loading the global config through the
// env and vfs seams. The read path never writes — a missing config yields
// built-in defaults.

const (
	// homeDirName is the default per-user home under the OS user home dir.
	homeDirName = ".taskmgr"
	// globalConfigName is the per-user config file inside the home.
	globalConfigName = "config.yaml"
	// registryFileName is the central registry inside the central root.
	registryFileName = "mapping.yaml"
	// storesSubdir holds the central stores under the central root.
	storesSubdir = "stores"
	// centralLockName is the advisory lock for registry writes (CONFIG-SPEC §3).
	centralLockName = ".lock"
	// publishLockName serializes whole publishes, push included, against each
	// other. No writer takes it, so holding it across the network stalls nothing
	// but another publish (SDK-SPEC §8).
	publishLockName = ".publish.lock"
	// publishStateName records what the last successful publish did, for
	// PublishStatus (SDK-SPEC §8). Only a holder of publishLockName writes it.
	publishStateName = ".publish.state"
	// publishAttemptName records when CheckPublish last asked for a publish,
	// and is the lock that lets one caller of a burst ask (SDK-SPEC §8).
	publishAttemptName = ".publish.attempt"
	// globalConfigLockName is the advisory lock for per-user config writes. It is
	// a second lock file rather than centralLockName because the two guard
	// different files: the home and the central root are the same directory only
	// by default (CONFIG-SPEC §2/§3).
	globalConfigLockName = ".config.lock"

	// envTaskmgrHome overrides the per-user home (CONFIG-SPEC §1).
	envTaskmgrHome = "TASKMGR_HOME"
	// envTaskmgrDir is the withdrawn store-directory override. It is read only
	// so resolution can refuse when it is set (CONFIG-SPEC §4) — a pin that is
	// silently ignored files work into the wrong store.
	envTaskmgrDir = "TASKMGR_DIR"
)

// GlobalConfig is the per-user configuration (CONFIG-SPEC §2). Every field is
// optional; the zero value plus defaults is valid. Unknown keys are ignored.
//
// HookTimeout and Use configure lifecycle gates for every store on this
// machine (HOOK-SPEC §3.5). Like a store's own packages they are read lazily on
// the first write, so an unusable package never breaks a read — but it then
// fails mutations in every store on the machine, not just one.
type GlobalConfig struct {
	Version     int    `yaml:"version"`
	CentralRoot string `yaml:"central_root,omitempty"`

	// HookTimeout is the fallback per-hook wall-clock limit for a store that
	// does not set its own (HOOK-SPEC §3.1); the store's value wins when both
	// are set.
	HookTimeout string `yaml:"hook_timeout,omitempty"`

	// Use lists the hook packages that apply to every store on this machine
	// (HOOK-SPEC §3.5, §3.6). Their hooks run before the store's own packages,
	// in list order. This file is machine-local — it does not travel with a
	// repository — so an invariant the data depends on belongs in the store's
	// config, not here.
	Use []PackageRef `yaml:"use,omitempty"`

	// MachineID names this machine to Publish (CONFIG-SPEC §2), which pushes
	// the central stores to the branch machine/<MachineID>. "" means one derived
	// from the hostname, which InitPublish and Publish do when they read it.
	MachineID string `yaml:"machine_id,omitempty"`

	// SyncInterval is how long after the last publish attempt CheckPublish
	// asks for the next one (CONFIG-SPEC §2): a duration, "" for the 2h
	// default, "0" for never.
	SyncInterval string `yaml:"sync_interval,omitempty"`

	// SyncWarnAfter is how old the last successful publish may get before
	// CheckPublish reports the mirror stale (CONFIG-SPEC §2): a duration, ""
	// for the 24h default, "0" for never.
	SyncWarnAfter string `yaml:"sync_warn_after,omitempty"`

	// defects records what is wrong with this file's own package keys, on the
	// same terms as a store config's (store.go). Here the reach is wider: a
	// defect in this file fails mutations in every store on the machine.
	defects []configDefect
}

// UnmarshalYAML decodes the per-user config, modelling the `use:` list by hand
// and recording the file's package defects instead of failing on them
// (packages.go states why).
func (g *GlobalConfig) UnmarshalYAML(node *yaml.Node) error {
	rest, use, defects := decodeConfigPackages(node)
	type plain GlobalConfig
	v := plain(*g)
	if err := rest.Decode(&v); err != nil {
		return err
	}
	*g = GlobalConfig(v)
	g.Use, g.defects = use, defects
	return nil
}

// taskmgrHome returns the per-user home (CONFIG-SPEC §1): $TASKMGR_HOME if set,
// else <user-home>/.taskmgr.
func taskmgrHome(e env.Environment) (string, error) {
	if h := e.Getenv(envTaskmgrHome); h != "" {
		return filepath.Clean(h), nil
	}
	home, err := e.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("locate taskmgr home: %w", err)
	}
	return filepath.Join(home, homeDirName), nil
}

// loadGlobalConfig reads <home>/config.yaml, returning built-in defaults when it
// is absent (CONFIG-SPEC §1/§2). A corrupt file is an error.
func loadGlobalConfig(fs vfs.FS, home string) (GlobalConfig, error) {
	cfg := GlobalConfig{Version: 1}
	data, err := fs.ReadFile(filepath.Join(home, globalConfigName))
	if err != nil {
		if vfs.IsNotExist(err) {
			return cfg, nil // defaults
		}
		return GlobalConfig{}, fmt.Errorf("read global config: %w", err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return GlobalConfig{}, fmt.Errorf("parse global config: %w", err)
	}
	return cfg, nil
}

// saveGlobalConfig writes cfg to <home>/config.yaml atomically. The caller must
// already hold the home's config lock (updateGlobalConfig is the only path in).
func saveGlobalConfig(fs vfs.FS, home string, cfg GlobalConfig) error {
	path := filepath.Join(home, globalConfigName)
	old, err := fs.ReadFile(path)
	if err != nil && !vfs.IsNotExist(err) {
		return fmt.Errorf("read global config: %w", err)
	}
	// Edit the document rather than regenerate it, so unknown keys and comments
	// survive a write (configdoc.go).
	data, err := applyGlobalConfigToDoc(old, cfg)
	if err != nil {
		return err
	}
	return fs.WriteAtomic(path, data, 0o644)
}

// updateGlobalConfig is UpdateGlobalConfig with injectable seams, for hermetic
// tests. Creating the home is expected here: unlike the read path (CONFIG-SPEC
// §1) this is a write command.
func updateGlobalConfig(fs vfs.FS, e env.Environment, mutate func(*GlobalConfig) error) error {
	home, err := taskmgrHome(e)
	if err != nil {
		return err
	}
	if err := fs.MkdirAll(home, 0o755); err != nil {
		return err
	}
	unlock, err := fs.Lock(filepath.Join(home, globalConfigLockName))
	if err != nil {
		return err
	}
	defer func() { _ = unlock() }()

	cur, err := loadGlobalConfig(fs, home)
	if err != nil {
		return err
	}
	next := cur
	next.Use = clonePackageRefs(cur.Use)
	if err := mutate(&next); err != nil {
		return err
	}
	if strings.TrimSpace(next.HookTimeout) != strings.TrimSpace(cur.HookTimeout) {
		if _, err := parseHookTimeout(next.HookTimeout); err != nil {
			return err
		}
	}
	if next.MachineID != cur.MachineID && next.MachineID != "" && !validMachineID(next.MachineID) {
		return invalidMachineID(next.MachineID)
	}
	if err := checkSyncDurationChange("sync_interval", cur.SyncInterval, next.SyncInterval); err != nil {
		return err
	}
	if err := checkSyncDurationChange("sync_warn_after", cur.SyncWarnAfter, next.SyncWarnAfter); err != nil {
		return err
	}
	if err := checkUseChange(cur.Use, next.Use); err != nil {
		return fmt.Errorf("per-user config: %w", err)
	}
	return saveGlobalConfig(fs, home, next)
}

// checkSyncDurationChange refuses a value of key the write introduces that is
// not a duration. A value already on disk is not checked again, as with
// hook_timeout, so the write that fixes a bad one can succeed.
func checkSyncDurationChange(key, cur, next string) error {
	if strings.TrimSpace(next) == strings.TrimSpace(cur) {
		return nil
	}
	_, err := parseSyncDuration(key, next, 0)
	return err
}

// LoadGlobalConfig reads the per-user configuration (CONFIG-SPEC §2), returning
// built-in defaults when the home or the file is absent. A corrupt file is an
// error.
func LoadGlobalConfig() (GlobalConfig, error) {
	home, err := taskmgrHome(env.NewOS())
	if err != nil {
		return GlobalConfig{}, err
	}
	return loadGlobalConfig(vfs.NewOS(), home)
}

// UpdateGlobalConfig applies mutate to the per-user configuration and writes the
// result (CONFIG-SPEC §2), creating the taskmgr home if needed. The read, the
// mutation and the write all happen inside one hold of the home's config lock,
// so two processes editing different keys cannot discard each other's work.
//
// mutate receives the configuration as it is on disk right now, not a snapshot
// read earlier. Returning an error from it abandons the write.
//
// A machine_id the write introduces must match the machine-ID grammar, or the
// write is refused with a *ValidationError naming the key (CONFIG-SPEC §2), and
// so is a sync_interval or sync_warn_after that is not a duration.
//
// A `use:` entry the write introduces is checked before anything is written: a
// malformed reference here blocks mutations in *every* store on the machine
// (HOOK-SPEC §3.4/§3.5), so it is refused at the command that adds it rather
// than left for the next write in some unrelated project to discover. An entry
// already on disk is not re-checked — that is what leaves the write that removes
// a bad one able to succeed.
func UpdateGlobalConfig(mutate func(*GlobalConfig) error) error {
	return updateGlobalConfig(vfs.NewOS(), env.NewOS(), mutate)
}

// SaveGlobalConfig writes cfg as the per-user configuration (CONFIG-SPEC §2),
// creating the taskmgr home if needed.
//
// It is last-writer-wins by construction: cfg was built from a read that happened
// outside the lock, so a concurrent edit made between that read and this call is
// overwritten. Use UpdateGlobalConfig to change one key without discarding the
// rest.
func SaveGlobalConfig(cfg GlobalConfig) error {
	return UpdateGlobalConfig(func(g *GlobalConfig) error {
		*g = cfg
		return nil
	})
}

// InspectGlobalPackage reports what one `use:` entry would resolve to in the
// per-user config, without writing it (CONFIG-SPEC §2). It needs no store.
func InspectGlobalPackage(ref PackageRef) (PackageInfo, error) {
	return inspectGlobalPackageWith(ref, vfs.NewOS(), env.NewOS())
}

func inspectGlobalPackageWith(ref PackageRef, fs vfs.FS, e env.Environment) (PackageInfo, error) {
	home, err := taskmgrHome(e)
	if err != nil {
		return PackageInfo{}, err
	}
	cur, err := loadGlobalConfig(fs, home)
	if err != nil {
		return PackageInfo{}, err
	}
	return inspectRef(fs, ref, home, home, scopeGlobal, priorSeen(fs, home, "", cur, Config{})), nil
}

// GlobalConfigPath returns the absolute path of the per-user config file
// (CONFIG-SPEC §1/§2), whether or not it exists. Callers report it in errors and
// in `taskmgr config list --global`.
func GlobalConfigPath() (string, error) {
	home, err := taskmgrHome(env.NewOS())
	if err != nil {
		return "", err
	}
	return filepath.Join(home, globalConfigName), nil
}

// centralRoot resolves the central store root (CONFIG-SPEC §2/§3): cfg.CentralRoot
// with a leading ~ expanded to the user's home directory and a relative value
// resolved against home, the taskmgr home, defaulting to home when unset.
func centralRoot(cfg GlobalConfig, e env.Environment, home string) (string, error) {
	if cfg.CentralRoot == "" {
		return home, nil
	}
	tilde, err := e.UserHomeDir()
	if err != nil && strings.HasPrefix(cfg.CentralRoot, "~") {
		return "", fmt.Errorf("expand central_root %q: %w", cfg.CentralRoot, err)
	}
	return lexCanon(cfg.CentralRoot, tilde, home), nil
}

// findCentralRoot is centralRoot for a caller that goes on to use the stores. It
// refuses a central_root with a leading ~ that has no registry where it points,
// but one where versions up to v0.18 looked, under the taskmgr home: to go on
// would show no store and lead to a second, empty one.
func findCentralRoot(fs vfs.FS, cfg GlobalConfig, e env.Environment, home string) (string, error) {
	croot, err := centralRoot(cfg, e, home)
	if err != nil {
		return "", err
	}
	old := lexCanon(cfg.CentralRoot, home, home)
	if old == croot || cfg.CentralRoot == "" {
		return croot, nil
	}
	if _, err := fs.Stat(filepath.Join(croot, registryFileName)); !vfs.IsNotExist(err) {
		return croot, nil
	}
	if _, err := fs.Stat(filepath.Join(old, registryFileName)); err != nil {
		return croot, nil
	}
	return "", fmt.Errorf("central_root %q is %s, which holds no stores; an earlier version read it as %s, and your stores are there: run 'taskmgr config set central_root %s --global' to keep them there, or move mapping.yaml and stores from there to %s",
		cfg.CentralRoot, croot, old, old, croot)
}

// tildeHome returns the directory a leading ~ in a path names, or "" when the
// environment has none, which leaves such a path unexpanded.
func tildeHome(e env.Environment) string {
	home, err := e.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

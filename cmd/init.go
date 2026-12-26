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

package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/hk9890/task-manager/sdk/tasks"
)

var initFlags struct {
	prefix string
	local  bool
}

// initDTO is the --json shape of `init`. Store is the registry name of a
// central store and is omitted for a local one, which has none.
type initDTO struct {
	StorePath string `json:"store_path"`
	Prefix    string `json:"prefix"`
	Store     string `json:"store,omitempty"`
}

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Create a store for the current project (central, or local with --local)",
	Long: `Initialize a new task-manager store under the per-user central root and
register it for this project path. --store-name sets its registry name (default:
the project directory name); the name is what an issue link names. The --prefix
sets the ID prefix for this project (e.g. "agt" -> agt-0001). If omitted, it is
derived from the directory name.

With --local the store is a .tasks directory in the project instead. A local store
has no registry name, so its issues have no links.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		root := flagDir
		if root == "" {
			wd, err := os.Getwd()
			if err != nil {
				return err
			}
			root = wd
		}
		// Both the prefix and the central store name are derived from the last
		// element of this path, so it has to be absolute before either is taken:
		// `-C .` otherwise derives from "." and falls back to the "task" prefix,
		// which is then immutable, and `-C ..` derives a name the store grammar
		// rejects. Init/InitCentral make it absolute too, but only afterwards.
		root, err := filepath.Abs(root)
		if err != nil {
			return err
		}
		prefix := initFlags.prefix
		if prefix == "" {
			// The engine owns this rule (CONFIG-SPEC §5) — the CLI must not
			// re-implement it, or `init` and `init --local` could drift apart.
			prefix = tasks.DerivePrefix(root)
		}

		if initFlags.local {
			if flagStoreName != "" {
				return fmt.Errorf("--store-name names a central store; a --local store has no registry name")
			}
			s, err := tasks.Init(root, prefix)
			if err != nil {
				return err
			}
			if flagJSON {
				return printJSON(initDTO{StorePath: s.Dir(), Prefix: s.Prefix()})
			}
			_, _ = fmt.Fprintf(stdout, "Initialized task-manager store at %s (prefix %q)\n", s.Dir(), s.Prefix())
			_, _ = fmt.Fprintln(stderr, "next: run 'taskmgr guide' to learn the workflow")
			return nil
		}

		// A local store at or above the project wins resolution, so a central
		// store registered beside it would never answer.
		if s, err := tasks.Open(root); err == nil {
			return fmt.Errorf("a local store at %s already serves this project: promote it with 'taskmgr store move --central'", s.Dir())
		} else if !errors.Is(err, tasks.ErrNoStore) {
			return fmt.Errorf("the local store that serves this project does not open, repair it first: %w", err)
		}
		name := flagStoreName
		if name == "" {
			name = filepath.Base(root)
		}
		s, err := tasks.InitCentral(root, name, prefix)
		if flagStoreName == "" && (errors.Is(err, tasks.ErrInvalidStoreName) || errors.Is(err, tasks.ErrStoreExists)) {
			return fmt.Errorf("%w — the name comes from the project directory: choose one with --store-name <name>, create a local store with --local, or, if this project moved here, run 'taskmgr store move --relink --to <name>' to keep its store", err)
		}
		if err != nil {
			return err
		}
		if flagJSON {
			return printJSON(initDTO{StorePath: s.Dir(), Prefix: s.Prefix(), Store: name})
		}
		_, _ = fmt.Fprintf(stdout, "Initialized central store %q at %s (prefix %q)\n", name, s.Dir(), s.Prefix())
		_, _ = fmt.Fprintln(stderr, "next: run 'taskmgr guide' to learn the workflow")
		return nil
	},
}

func init() {
	initCmd.Flags().StringVar(&initFlags.prefix, "prefix", "", "ID prefix for this project (default: derived from directory name)")
	initCmd.Flags().BoolVar(&initFlags.local, "local", false, "create a local .tasks store in the project instead of a central one")
	rootCmd.AddCommand(initCmd)
}

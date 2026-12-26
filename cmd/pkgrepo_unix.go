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

//go:build unix

package cmd

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// runWithChildren runs cmd, and ends it when its context is done.
//
// git does not end its transport (ssh, git-remote-https) when it is told to end,
// so cmd runs in a process group of its own, which one signal ends. With a
// terminal it stays in the group of taskmgr instead: ssh can ask for a passphrase
// only from the foreground group, and a Ctrl-C reaches it there. The end of cmd
// then leaves the transport to end by itself.
func runWithChildren(cmd *exec.Cmd) error {
	if hasTerminal() {
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		return cmd.Run()
	}
	return runInOwnGroup(cmd)
}

func hasTerminal() bool {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	_ = tty.Close()
	return true
}

// runInOwnGroup runs cmd in a process group of its own and ends that group when
// the context of cmd is done, or when taskmgr is told to end: a signal to the
// group of taskmgr does not reach it.
func runInOwnGroup(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	signalGroup := func(sig syscall.Signal) error { return syscall.Kill(-cmd.Process.Pid, sig) }
	canceled := false
	cmd.Cancel = func() error {
		canceled = true
		return signalGroup(syscall.SIGTERM)
	}

	signals := make(chan os.Signal, 1)
	for _, sig := range []os.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM} {
		// nohup and a background job of a shell start taskmgr with a signal
		// ignored, and Notify would end that.
		if !signal.Ignored(sig) {
			signal.Notify(signals, sig)
		}
	}
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan struct{})
	defer close(exited)
	go func() {
		select {
		case sig := <-signals:
			_ = signalGroup(syscall.SIGTERM)
			signal.Reset(sig)
			_ = syscall.Kill(os.Getpid(), sig.(syscall.Signal))
		case <-exited:
		}
	}()

	err := cmd.Wait()
	if canceled {
		_ = signalGroup(syscall.SIGKILL) // what ignored the SIGTERM
	}
	return err
}

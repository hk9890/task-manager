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

// publish_check_test.go — L2 for CheckPublish (SDK-SPEC §8): when it asks for a
// publish, the attempt it records, and when it reports the mirror stale, on
// the publish fixture of publishfixture_test.go.

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hk9890/task-manager/sdk/tasks/internal/env"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

var (
	publishAttemptPath = filepath.Join("/home", publishAttemptName)
	synced             = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
)

// syncedFixture is a set-up machine whose one successful publish ended at
// synced.
func syncedFixture(t *testing.T) (lockLog, env.Fake) {
	t.Helper()
	fs, e, runner, _ := publishFixture(t, true)
	if _, err := publishWith(fs, e, runner, clockAt(synced)); err != nil {
		t.Fatalf("publishWith: %v", err)
	}
	*fs.log = nil
	return fs, e
}

func checkAt(t *testing.T, fs vfs.FS, e env.Environment, at time.Time) PublishCheck {
	t.Helper()
	check, err := checkPublishWith(fs, e, clockAt(at))
	if err != nil {
		t.Fatalf("checkPublishWith: %v", err)
	}
	return check
}

func writeGlobalConfig(t *testing.T, fs vfs.FS, yaml string) {
	t.Helper()
	if err := fs.WriteAtomic("/home/config.yaml", []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckPublish_BeforeSyncInit_ReportsNothingWritesNothing(t *testing.T) {
	fs, e, _, _ := publishFixture(t, false)

	if check := checkAt(t, fs, e, synced); check != (PublishCheck{}) {
		t.Errorf("check = %+v, want the zero check", check)
	}
	if _, err := fs.ReadFile(publishAttemptPath); !vfs.IsNotExist(err) {
		t.Errorf("the attempt file exists before sync init: %v", err)
	}
}

// A .git with no remote recorded is a work tree sync init did not finish:
// nothing to publish to yet.
func TestCheckPublish_NoRemoteRecorded_ReportsNothing(t *testing.T) {
	fs, e, _, _ := publishFixture(t, true)

	if check := checkAt(t, fs, e, synced); check != (PublishCheck{}) {
		t.Errorf("check = %+v, want the zero check", check)
	}
}

func TestCheckPublish_NotDue_TakesNoLockAndWritesNothing(t *testing.T) {
	fs, e := syncedFixture(t)

	check := checkAt(t, fs, e, synced.Add(2*time.Hour-time.Second))
	if check.Start || check.Stale {
		t.Errorf("check = %+v, want no start and not stale", check)
	}
	if len(*fs.log) != 0 {
		t.Errorf("a check with nothing due took locks: %q", *fs.log)
	}
	if _, err := fs.ReadFile(publishAttemptPath); !vfs.IsNotExist(err) {
		t.Errorf("a check with nothing due wrote the attempt file: %v", err)
	}
}

// Of a burst of commands, one starts the publish: the attempt is recorded, so
// the next check finds nothing due.
func TestCheckPublish_Due_StartsOnceAndRecordsTheAttempt(t *testing.T) {
	fs, e := syncedFixture(t)
	at := synced.Add(2 * time.Hour)

	if check := checkAt(t, fs, e, at); !check.Start || !check.LastSync.Equal(synced) {
		t.Fatalf("first check = %+v, want a start and LastSync %s", check, synced)
	}
	if check := checkAt(t, fs, e, at); check.Start {
		t.Errorf("second check at the same time started again")
	}
	content, err := fs.ReadFile(publishAttemptPath)
	if err != nil || !decodePublishAttempt(content).Equal(at) {
		t.Errorf("attempt file = %q, %v, want %s", content, err, at)
	}
	if want := []string{"lock attempt", "unlock attempt"}; !slices.Equal(*fs.log, want) {
		t.Errorf("locks = %q, want %q", *fs.log, want)
	}
}

// A publish that keeps failing records no success, so the attempt alone holds
// the next one back: once per interval, not on every command.
func TestCheckPublish_AttemptWithoutSuccess_NextOneAfterTheInterval(t *testing.T) {
	fs, e := syncedFixture(t)
	attempt := synced.Add(2 * time.Hour)
	if !checkAt(t, fs, e, attempt).Start {
		t.Fatal("first check did not start")
	}

	if checkAt(t, fs, e, attempt.Add(2*time.Hour-time.Second)).Start {
		t.Error("started again within the interval of the last attempt")
	}
	if !checkAt(t, fs, e, attempt.Add(2*time.Hour)).Start {
		t.Error("did not start an interval after the last attempt")
	}
}

// A sync run by hand counts as an attempt: the interval runs from it.
func TestCheckPublish_SyncByHand_RestartsTheInterval(t *testing.T) {
	fs, e, runner, _ := publishFixture(t, true)
	if _, err := publishWith(fs, e, runner, clockAt(synced)); err != nil {
		t.Fatal(err)
	}
	if !checkAt(t, fs, e, synced.Add(2*time.Hour)).Start {
		t.Fatal("first check did not start")
	}
	byHand := synced.Add(3 * time.Hour)
	if _, err := publishWith(fs, e, runner, clockAt(byHand)); err != nil {
		t.Fatal(err)
	}

	if checkAt(t, fs, e, byHand.Add(2*time.Hour-time.Second)).Start {
		t.Error("started within the interval of the sync by hand")
	}
}

func TestCheckPublish_AttemptLockBusy_DoesNotStart(t *testing.T) {
	fs, e := syncedFixture(t)
	fs.busy["attempt"] = true

	check := checkAt(t, fs, e, synced.Add(2*time.Hour))
	if check.Start {
		t.Error("started while another caller held the attempt lock")
	}
	if _, err := fs.ReadFile(publishAttemptPath); !vfs.IsNotExist(err) {
		t.Errorf("wrote the attempt file without the lock: %v", err)
	}
}

func TestCheckPublish_ConfiguredInterval_IsTheOneUsed(t *testing.T) {
	fs, e := syncedFixture(t)
	writeGlobalConfig(t, fs, "version: 1\nsync_interval: 30m\n")

	if !checkAt(t, fs, e, synced.Add(30*time.Minute)).Start {
		t.Error("sync_interval 30m: no start 30m after the last sync")
	}
}

func TestCheckPublish_IntervalZero_NeverStartsStillWarns(t *testing.T) {
	fs, e := syncedFixture(t)
	writeGlobalConfig(t, fs, "version: 1\nsync_interval: \"0\"\n")

	check := checkAt(t, fs, e, synced.Add(100*time.Hour))
	if check.Start || !check.Stale {
		t.Errorf("check = %+v, want no start and stale", check)
	}
}

func TestCheckPublish_Stale_AfterWarnAfter(t *testing.T) {
	fs, e := syncedFixture(t)

	if checkAt(t, fs, e, synced.Add(24*time.Hour)).Stale {
		t.Error("stale at exactly sync_warn_after")
	}
	check := checkAt(t, fs, e, synced.Add(24*time.Hour+time.Second))
	if !check.Stale || check.WarnAfter != defaultSyncWarnAfter {
		t.Errorf("check = %+v, want stale with WarnAfter %s", check, defaultSyncWarnAfter)
	}
}

func TestCheckPublish_WarnAfterZero_NeverStale(t *testing.T) {
	fs, e := syncedFixture(t)
	writeGlobalConfig(t, fs, "version: 1\nsync_warn_after: \"0\"\n")

	if checkAt(t, fs, e, synced.Add(1000*time.Hour)).Stale {
		t.Error("stale with sync_warn_after 0")
	}
}

// Right after sync init nothing has succeeded yet: the mirror is stale, and
// a publish is due at once.
func TestCheckPublish_AfterInitBeforeAnySync_StaleAndStarts(t *testing.T) {
	fs, e, runner, _ := publishFixture(t, false)
	if _, err := initPublishWith("/remote.git", fs, e, runner); err != nil {
		t.Fatalf("initPublishWith: %v", err)
	}

	check := checkAt(t, fs, e, synced)
	if !check.Start || !check.Stale || !check.LastSync.IsZero() {
		t.Errorf("check = %+v, want a start, stale, no LastSync", check)
	}
}

// Where sync is not set up, nothing a check reads may fail a command: a home
// that cannot be located, a config that cannot be read, a duration that is
// none.
func TestCheckPublish_NotSetUp_NoErrorWhateverTheConfig(t *testing.T) {
	t.Run("no home", func(t *testing.T) {
		if check, err := checkPublishWith(vfs.NewMem(), env.Fake{}, clockAt(synced)); err != nil || check != (PublishCheck{}) {
			t.Errorf("check, err = %+v, %v, want the zero check and no error", check, err)
		}
	})
	for _, config := range []string{"version: [1\n", "version: 1\nsync_interval: often\n"} {
		t.Run(config, func(t *testing.T) {
			fs, e, _, _ := publishFixture(t, false)
			writeGlobalConfig(t, fs, config)
			if check, err := checkPublishWith(fs, e, clockAt(synced)); err != nil || check != (PublishCheck{}) {
				t.Errorf("check, err = %+v, %v, want the zero check and no error", check, err)
			}
		})
	}
}

// A claim that fails still says the mirror is stale.
func TestCheckPublish_ClaimFails_StillReportsStale(t *testing.T) {
	fs, e := syncedFixture(t)
	fs.FailOn("TryLock", publishAttemptPath, errors.New("read-only file system"))

	check, err := checkPublishWith(fs, e, clockAt(synced.Add(25*time.Hour)))
	if err == nil || check.Start || !check.Stale || !check.LastSync.Equal(synced) {
		t.Errorf("check, err = %+v, %v, want an error, no start, stale with LastSync %s", check, err, synced)
	}
}

// A sync recorded by a wrong clock must not make every call find one due.
func TestCheckPublish_SyncRecordedAfterNow_StartsOnceForEachInterval(t *testing.T) {
	fs, e := syncedFixture(t)
	early := synced.Add(-48 * time.Hour)
	if !checkAt(t, fs, e, early).Start {
		t.Fatal("the first check after the clock was set back starts no sync")
	}
	if checkAt(t, fs, e, early.Add(time.Minute)).Start {
		t.Error("the next check asks again although the attempt is a minute old")
	}
}

// After the clock was set back, a recorded time after now must not pause the
// schedule or hide the warning.
func TestCheckPublish_TimesAfterNow_DueAndStale(t *testing.T) {
	fs, e := syncedFixture(t)
	if !checkAt(t, fs, e, synced.Add(time.Hour*24*365)).Start {
		t.Fatal("first check did not start")
	}

	check := checkAt(t, fs, e, synced.Add(-time.Hour))
	if !check.Start || !check.Stale {
		t.Errorf("check an hour before the recorded sync = %+v, want a start and stale", check)
	}
}

func TestCheckPublish_InvalidConfiguredDuration_NamesTheKey(t *testing.T) {
	fs, e := syncedFixture(t)
	writeGlobalConfig(t, fs, "version: 1\nsync_warn_after: soon\n")

	_, err := checkPublishWith(fs, e, clockAt(synced))
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Field != "sync_warn_after" {
		t.Errorf("checkPublishWith = %v, want a *ValidationError on sync_warn_after", err)
	}
}

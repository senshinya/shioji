package supervisor

import (
	"os"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/store"
	"testing"
	"time"
)

func TestRuntimeHandoffFollowsTargetAcrossWriters(t *testing.T) {
	for _, phase := range []string{"blocked", "cancelled"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			db, err := store.Open(filepath.Join(dir, "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			device := db.DeviceID()
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			j := journal{filepath.Join(dir, "supervisor")}
			in := domain.WorkerReplacement{ID: "background", Policy: "when-idle", ExpectedBuildID: "old", BuildID: "next", RuntimeHandoff: true}
			candidate := domain.WorkerBuild{BuildID: "next", RuntimeHost: 3, Schema: store.SchemaVersion, RuntimeHostTarget: "host-A"}

			starts := 0
			begin := func() (Operation, error) {
				return StartRuntimeMigration(t.Context(), dir, device, in, candidate, func(*os.File) error { starts++; return nil })
			}
			first, err := begin()
			if err != nil {
				t.Fatal(err)
			}
			first.Phase = "waiting"
			first.SourceInstance = "original"
			first.SourcePID = 123
			if err = j.saveRecord(first); err != nil {
				t.Fatal(err)
			}
			if phase == "cancelled" {
				if err = atomicJSON(filepath.Join(dir, "supervisor", "cancel", "background.json"), struct{ ID string }{"background"}); err != nil {
					t.Fatal(err)
				}
				first.Phase = "failed"
			} else {
				first.Phase = "blocked"
			}
			if err = j.saveRecord(first); err != nil {
				t.Fatal(err)
			}
			in.ID = "client"
			joined, err := begin()
			if err != nil || starts != 1 || joined.Input.ID != "background" {
				t.Fatalf("automatic drain repeated after %s: starts=%d id=%s err=%v", phase, starts, joined.Input.ID, err)
			}
			in.ID = "retry"
			in.Explicit = true
			retry, err := begin()
			if err != nil || starts != 2 || retry.Input.ID != "retry" {
				t.Fatal("explicit retry did not create its own operation", retry, err)
			}
			retry.Phase = "failed"
			if err = j.saveRecord(retry); err != nil {
				t.Fatal(err)
			}
			in.ID = "new-host"
			in.Explicit = false
			candidate.RuntimeHostTarget = "host-B"
			if op, err := begin(); err != nil || op.Input.ID != in.ID || starts != 3 {
				t.Fatal("new installation swallowed", op, err)
			}

		})
	}
}

func TestLocalUpdateReadsCurrentEvenWithoutBootstrap(t *testing.T) {
	dir := t.TempDir()
	j := journal{filepath.Join(dir, "supervisor")}
	o := Operation{DeviceID: "device", Input: domain.WorkerReplacement{ID: "current", BuildID: "b"}, Phase: "switching", Created: time.Now()}
	if err := j.save(o); err != nil {
		t.Fatal(err)
	}
	if op, ok := LocalUpdateInProgress(dir, "device"); !ok || op.Input.ID != "current" {
		t.Fatal(op, ok)
	}
	if _, ok := LocalUpdateInProgress(dir, "other"); ok {
		t.Fatal("other device")
	}
	o.Phase = "applied"
	if err := j.save(o); err != nil {
		t.Fatal(err)
	}
	if _, ok := LocalUpdateInProgress(dir, "device"); ok {
		t.Fatal("applied historical operation")
	}
}

func TestBootstrapJoinWhileLeaseHeld(t *testing.T) {
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	device := db.DeviceID()
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	in := domain.WorkerReplacement{ID: "one", BuildID: "new", ExpectedBuildID: "old", Policy: "when-idle", RuntimeHandoff: true}
	build := domain.WorkerBuild{BuildID: "new", Schema: store.SchemaVersion, RuntimeHost: 3, RuntimeHostTarget: "installation"}
	if _, e = StartRuntimeMigration(t.Context(), dir, device, in, build, func(*os.File) error {
		other := in
		other.ID = "two"
		joined, err := StartRuntimeMigration(t.Context(), dir, device, other, build, func(*os.File) error { t.Fatal("duplicate"); return nil })
		if err != nil || joined.Input != in {
			t.Fatal(joined, err)
		}
		other.Policy = "immediate"
		other.Explicit = true
		if _, err = StartRuntimeMigration(t.Context(), dir, device, other, build, func(*os.File) error { t.Fatal("mixed policy"); return nil }); err == nil {
			t.Fatal("adopted incompatible policy")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

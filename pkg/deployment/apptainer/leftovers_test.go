package apptainer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRunLeftoversSelectOnlyTheRunsRecords(t *testing.T) {
	// A glob character in the path must not hide the records.
	state := filepath.Join(t.TempDir(), "exp[1]")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	managed := func(run string) map[string]string {
		return map[string]string{"aries.managed": "true", "aries.run": run}
	}
	for directory, current := range map[string]record{
		"hermes-a":   {Name: "hermes-a", Labels: managed("run-1")},
		"sandbox-a":  {Name: "sandbox-a", Labels: managed("run-1")},
		"sandbox-b":  {Name: "sandbox-b", Labels: managed("run-2")},
		"unmanaged":  {Name: "unmanaged", Labels: map[string]string{"aries.run": "run-1"}},
		"misplaced":  {Name: "elsewhere", Labels: managed("run-1")},
		"no-labels":  {Name: "no-labels"},
		"bridge-run": {},
	} {
		if err := os.Mkdir(filepath.Join(state, directory), 0o700); err != nil {
			t.Fatal(err)
		}
		if directory == "bridge-run" {
			continue // a bridge's workdir holds no instance record
		}
		raw, err := json.Marshal(current)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(state, directory, recordFile), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, run := range map[string]string{"bridge-run-1": "run-1", "bridge-run-2": "run-2"} {
		labels := managed(run)
		labels["aries.component"] = "bridge"
		raw, err := json.Marshal(processFile{Name: name, Labels: labels, Workdir: filepath.Join(state, name)})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(processRecordPath(filepath.Join(state, name)), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	instances, err := RunInstances(state, "run-1")
	if err != nil || !reflect.DeepEqual(instances, []Leftover{{Name: "hermes-a", Run: "run-1"}, {Name: "sandbox-a", Run: "run-1"}}) {
		t.Fatalf("instances=%v err=%v", instances, err)
	}
	processes, err := RunProcesses(state, "run-1")
	if err != nil || !reflect.DeepEqual(processes, []Leftover{{Name: "bridge-run-1", Run: "run-1"}}) {
		t.Fatalf("processes=%v err=%v", processes, err)
	}
	// Every run's: still only what ARIES labelled, each with its run.
	instances, err = RunInstances(state, "")
	if err != nil || !reflect.DeepEqual(instances, []Leftover{{Name: "hermes-a", Run: "run-1"}, {Name: "sandbox-a", Run: "run-1"}, {Name: "sandbox-b", Run: "run-2"}}) {
		t.Fatalf("every run's instances=%v err=%v", instances, err)
	}
	processes, err = RunProcesses(state, "")
	if err != nil || !reflect.DeepEqual(processes, []Leftover{{Name: "bridge-run-1", Run: "run-1"}, {Name: "bridge-run-2", Run: "run-2"}}) {
		t.Fatalf("every run's processes=%v err=%v", processes, err)
	}
}

func TestRunLeftoversOfAMissingStateDirectoryAreNone(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")
	instances, err := RunInstances(missing, "run-1")
	if err != nil || len(instances) != 0 {
		t.Fatalf("instances=%v err=%v", instances, err)
	}
	processes, err := RunProcesses(missing, "run-1")
	if err != nil || len(processes) != 0 {
		t.Fatalf("processes=%v err=%v", processes, err)
	}
}

func TestRunLeftoversFailOnARecordTheyCannotRead(t *testing.T) {
	state := t.TempDir()
	if err := os.Mkdir(filepath.Join(state, "broken"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "broken", recordFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RunInstances(state, "run-1"); err == nil {
		t.Fatal("an unreadable record could be this run's; it must not be skipped")
	}
	if err := os.WriteFile(filepath.Join(state, "bridge-x"+processRecordSuffix), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RunProcesses(state, "run-1"); err == nil {
		t.Fatal("an unreadable process record could be this run's; it must not be skipped")
	}
}

// listInstance puts an instance in Apptainer's listing without a record of it,
// as a run killed between the start and its record leaves one.
func listInstance(fake *fakeApptainer, name string, pid int) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.instances[name] = instanceInfo{Name: name, PID: pid, Image: testImage}
}

func TestUnrecordedInstancesAreTheOnesApptainerKnowsAndARIESCannotName(t *testing.T) {
	manager, fake, _ := newTestManager(t, Options{})
	recorded, err := manager.Create(context.Background(), testRequest())
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Start(context.Background(), recorded); err != nil {
		t.Fatal(err)
	}
	listInstance(fake, "aries-sandbox-fix-git-9f2c1a", 4242)
	listInstance(fake, "jupyter", 4243)
	left, err := manager.UnrecordedInstances(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := []Leftover{{Name: "aries-sandbox-fix-git-9f2c1a"}}; !reflect.DeepEqual(left, want) {
		t.Fatalf("unrecorded = %+v want %+v", left, want)
	}
}

func TestStopUnrecordedEndsAnInstanceNoRecordNamesAndIsRepeatable(t *testing.T) {
	manager, fake, _ := newTestManager(t, Options{})
	const name = "aries-sandbox-fix-git-9f2c1a"
	listInstance(fake, name, 4242)
	if err := manager.StopUnrecorded(context.Background(), name); err != nil {
		t.Fatal(err)
	}
	if stops := fake.callsWith("instance", "stop"); len(stops) != 1 {
		t.Fatalf("instance stops = %v", stops)
	}
	if left, err := manager.UnrecordedInstances(context.Background()); err != nil || len(left) != 0 {
		t.Fatalf("after the stop: %+v err=%v", left, err)
	}
	if err := manager.StopUnrecorded(context.Background(), name); err != nil {
		t.Fatalf("a repeated stop: %v", err)
	}
	if stops := fake.callsWith("instance", "stop"); len(stops) != 1 {
		t.Fatalf("the repeated stop stopped again: %v", stops)
	}
}

func TestStopUnrecordedRefusesWhatARecordOrAnotherNameClaims(t *testing.T) {
	manager, fake, _ := newTestManager(t, Options{})
	recorded, err := manager.Create(context.Background(), testRequest())
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Start(context.Background(), recorded); err != nil {
		t.Fatal(err)
	}
	if err := manager.StopUnrecorded(context.Background(), recorded); err == nil || !strings.Contains(err.Error(), "has an ARIES record") {
		t.Fatalf("a recorded instance: %v", err)
	}
	listInstance(fake, "jupyter", 4243)
	if err := manager.StopUnrecorded(context.Background(), "jupyter"); err == nil || !strings.Contains(err.Error(), "no ARIES name") {
		t.Fatalf("an instance of another program: %v", err)
	}
	if _, found, err := manager.instance(context.Background(), "jupyter"); err != nil || !found {
		t.Fatalf("the other program's instance was stopped: found=%v err=%v", found, err)
	}
}

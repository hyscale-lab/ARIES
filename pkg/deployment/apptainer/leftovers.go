package apptainer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/hyscale-lab/aries/pkg/core"
)

// Leftover is a runtime whose record in the state directory carries ARIES's
// labels, and the run they name. Apptainer has no daemon to hold labels, so
// the backend keeps them in its records.
type Leftover struct {
	Name string
	Run  string
}

// RunInstances lists the instances whose records in stateDir carry runID, or
// any run if runID is empty, running or not. Manager.Stop removes each, and
// refuses an instance that is no longer the one its record describes.
func RunInstances(stateDir, runID string) ([]Leftover, error) {
	entries, err := os.ReadDir(stateDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list Apptainer runtimes: %w", err)
	}
	var leftovers []Leftover
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(stateDir, entry.Name(), recordFile))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read Apptainer runtime record %s: %w", entry.Name(), err)
		}
		var current record
		if err := json.Unmarshal(raw, &current); err != nil {
			return nil, fmt.Errorf("decode Apptainer runtime record %s: %w", entry.Name(), err)
		}
		if current.Name == entry.Name() && runLabelled(current.Labels, runID) {
			leftovers = append(leftovers, Leftover{Name: current.Name, Run: current.Labels["aries.run"]})
		}
	}
	sortLeftovers(leftovers)
	return leftovers, nil
}

// RunProcesses lists the process runtimes, a run's bridge, whose records in
// stateDir carry runID, or any run if runID is empty. ProcessRuntime.Stop ends
// each one's process group, which also ends the run's network namespace, and
// removes its files.
func RunProcesses(stateDir, runID string) ([]Leftover, error) {
	paths, err := processRecordPaths(stateDir)
	if err != nil {
		return nil, err
	}
	var leftovers []Leftover
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read process runtime record: %w", err)
		}
		var current processFile
		if err := json.Unmarshal(raw, &current); err != nil {
			return nil, fmt.Errorf("decode process runtime record %s: %w", filepath.Base(path), err)
		}
		if runLabelled(current.Labels, runID) && current.Name != "" {
			leftovers = append(leftovers, Leftover{Name: current.Name, Run: current.Labels["aries.run"]})
		}
	}
	sortLeftovers(leftovers)
	return leftovers, nil
}

// runLabelled reports whether labels mark a runtime that ARIES started for
// runID, or for any run if runID is empty.
func runLabelled(labels map[string]string, runID string) bool {
	return labels["aries.managed"] == "true" && (runID == "" || labels["aries.run"] == runID)
}

func sortLeftovers(leftovers []Leftover) {
	sort.Slice(leftovers, func(i, j int) bool { return leftovers[i].Name < leftovers[j].Name })
}

// processRecordPaths lists the process runtime records directly in stateDir.
// The directory is read as a literal path: as a glob pattern, a state_dir with
// a character such as '[' would match nothing and hide every record.
func processRecordPaths(stateDir string) ([]string, error) {
	entries, err := os.ReadDir(stateDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list process runtime records: %w", err)
	}
	var paths []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), processRecordSuffix) {
			paths = append(paths, filepath.Join(stateDir, entry.Name()))
		}
	}
	return paths, nil
}

// UnrecordedInstances lists the instances Apptainer reports under a name ARIES
// gave but has no record for in the state directory. Create writes the record
// before it starts the instance, so a crash between the two leaves none; a
// state directory that was removed or replaced leaves one, so does another
// ARIES on this host that keeps its records elsewhere, and so does an instance
// someone else named. Nothing names the run such an instance belongs to, so
// cleanup reports it and removes it only when forced, which does not ask
// whether ARIES started it.
func (manager *Manager) UnrecordedInstances(ctx context.Context) ([]Leftover, error) {
	listed, err := manager.listInstances(ctx, "")
	if err != nil {
		return nil, err
	}
	var leftovers []Leftover
	for _, instance := range listed {
		if !strings.HasPrefix(instance.Name, core.RuntimePrefix) || validName(instance.Name) != nil {
			continue
		}
		if _, _, err := manager.loadRecord(instance.Name); err == nil {
			continue
		} else if !errors.Is(err, errMissing) {
			return nil, err
		}
		leftovers = append(leftovers, Leftover{Name: instance.Name})
	}
	sortLeftovers(leftovers)
	return leftovers, nil
}

// StopUnrecorded stops an instance that carries ARIES's name but no record,
// which Stop refuses because no record says what the instance is. Cleanup
// takes this path only under --force, where the decision is the caller's. The
// instance's files stay: only a record names them.
func (manager *Manager) StopUnrecorded(ctx context.Context, name string) error {
	if err := validName(name); err != nil {
		return err
	}
	if !strings.HasPrefix(name, core.RuntimePrefix) {
		return fmt.Errorf("Apptainer instance %q carries no ARIES name; refusing to stop it", name)
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if _, _, err := manager.loadRecord(name); err == nil {
		return fmt.Errorf("Apptainer instance %s has an ARIES record; stop it as the run that left it", name)
	} else if !errors.Is(err, errMissing) {
		return err
	}
	if _, found, err := manager.instance(ctx, name); err != nil || !found {
		return err
	}
	if _, err := manager.run(ctx, nil, "instance", "stop", "--timeout", strconv.Itoa(int(stopGrace.Seconds())), name); err != nil {
		if _, forceErr := manager.run(ctx, nil, "instance", "stop", "--force", name); forceErr != nil {
			return errors.Join(fmt.Errorf("stop Apptainer instance %s: %w", name, err), forceErr)
		}
	}
	if _, found, err := manager.instance(ctx, name); err != nil {
		return fmt.Errorf("verify Apptainer instance removal: %w", err)
	} else if found {
		return fmt.Errorf("Apptainer instance %s remains after removal", name)
	}
	return nil
}

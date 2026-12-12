package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/sirupsen/logrus"
)

// Leftover is one runtime, network or model server that a run left behind,
// with the removal its backend uses at the end of a run.
type Leftover struct {
	Kind string
	Name string
	// Run is the ID of the run that left it, from its label or marker.
	Run    string
	Remove func(context.Context) error
}

// CleanupOptions select how Cleanup treats a run.
type CleanupOptions struct {
	// DryRun lists what would be removed and removes nothing.
	DryRun bool
	// Force skips the check that the run's Runner has stopped.
	Force bool
	// All treats every run that left something on this host, not one run.
	All bool
}

// Cleanup removes what a run left behind when its Runner stopped without
// cleaning up, such as after a kill or a lost node. It refuses while that
// Runner may still be running, unless options.Force is set. A run that left
// nothing is reported as such, so the command is safe to repeat.
//
// With options.All, runID is empty and Cleanup treats every run whose labels
// or markers it finds the same way, run by run: a run whose Runner may still
// be running is skipped and reported, and the rest are removed.
func Cleanup(ctx context.Context, profilePath, runID string, options CleanupOptions, stdout io.Writer, dependencies Dependencies) (returnErr error) {
	logger := dependencies.Logger
	if logger == nil {
		logger = newLogger()
	}
	if options.All && runID != "" {
		return errors.New("cleanup --all takes no run ID")
	}
	if !options.All && !validRunID(runID) {
		return fmt.Errorf("run ID %q must be the name of a run directory", runID)
	}
	cfg, err := config.Load(profilePath)
	if err != nil {
		return err
	}
	if dependencies.Wiring.FindLeftovers == nil {
		return errors.New("cleanup wiring is incomplete")
	}
	stopped := func(run string) error {
		if options.Force {
			return nil
		}
		if !validRunID(run) {
			return errors.New("it carries no run ID, so ARIES cannot tell whether its run has stopped; check that it has, then use --force")
		}
		outputRoot, err := resolveOutputRoot(cfg.OutputDir, run)
		if err != nil {
			return err
		}
		return refuseLiveRunner(outputRoot, dependencies.hostname(), dependencies.processStart())
	}
	if !options.All {
		if err := stopped(runID); err != nil {
			return err
		}
	}
	leftovers, closeLeftovers, err := dependencies.Wiring.FindLeftovers(ctx, cfg, runID, logger)
	if err != nil {
		if options.All {
			return fmt.Errorf("find what runs left: %w", err)
		}
		return fmt.Errorf("find what run %s left: %w", runID, err)
	}
	if closeLeftovers != nil {
		defer func() { returnErr = errors.Join(returnErr, closeLeftovers()) }()
	}
	entry := logger.WithFields(logrus.Fields{"profile": cfg.Name, "component": "cleanup"})
	var skipped []string
	if options.All {
		leftovers, skipped, err = keepStoppedRuns(leftovers, stopped, stdout)
		if err != nil {
			return err
		}
	} else {
		entry = entry.WithField("run_id", runID)
	}
	if len(leftovers) == 0 && len(skipped) == 0 {
		if options.All {
			_, err := fmt.Fprintln(stdout, "no run left anything to remove")
			return err
		}
		_, err := fmt.Fprintf(stdout, "run %s left nothing to remove\n", runID)
		return err
	}
	var failures []error
	for _, leftover := range leftovers {
		name := leftover.Kind + " " + leftover.Name
		if options.All {
			name += " " + ofRun(leftover.Run)
		}
		if options.DryRun {
			if _, err := fmt.Fprintf(stdout, "would remove %s\n", name); err != nil {
				return err
			}
			continue
		}
		fields := logrus.Fields{"kind": leftover.Kind, "name": leftover.Name}
		if options.All {
			fields["run_id"] = leftover.Run
		}
		if removeErr := leftover.Remove(ctx); removeErr != nil {
			entry.WithError(removeErr).WithFields(fields).Error("leftover not removed")
			failures = append(failures, fmt.Errorf("%s: %w", name, removeErr))
			if _, err := fmt.Fprintf(stdout, "failed to remove %s\n", name); err != nil {
				return errors.Join(append(failures, err)...)
			}
			continue
		}
		entry.WithFields(fields).Info("leftover removed")
		if _, err := fmt.Fprintf(stdout, "removed %s\n", name); err != nil {
			return errors.Join(append(failures, err)...)
		}
	}
	var errs []error
	if len(failures) != 0 {
		if options.All {
			errs = append(errs, fmt.Errorf("%d of %d leftovers not removed: %w", len(failures), len(leftovers), errors.Join(failures...)))
		} else {
			errs = append(errs, fmt.Errorf("%d of %d left by run %s not removed: %w", len(failures), len(leftovers), runID, errors.Join(failures...)))
		}
	}
	if len(skipped) != 0 {
		errs = append(errs, fmt.Errorf("skipped %s, whose Runners ARIES cannot confirm have stopped; check, then use --force", strings.Join(skipped, ", ")))
	}
	return errors.Join(errs...)
}

// keepStoppedRuns drops the leftovers of each run that stopped refuses,
// reporting the run and why, and returns the rest with the runs it skipped.
func keepStoppedRuns(leftovers []Leftover, stopped func(string) error, stdout io.Writer) ([]Leftover, []string, error) {
	verdicts := make(map[string]error)
	var kept []Leftover
	var skipped []string
	for _, leftover := range leftovers {
		verdict, seen := verdicts[leftover.Run]
		if !seen {
			verdict = stopped(leftover.Run)
			verdicts[leftover.Run] = verdict
			if verdict != nil {
				label := "run " + leftover.Run
				if leftover.Run == "" {
					label = "leftovers without a run ID"
				}
				skipped = append(skipped, label)
				if _, err := fmt.Fprintf(stdout, "skipped %s: %v\n", label, verdict); err != nil {
					return nil, nil, err
				}
			}
		}
		if verdict == nil {
			kept = append(kept, leftover)
		}
	}
	return kept, skipped, nil
}

// ofRun names the run that left something in a removal report.
func ofRun(run string) string {
	if run == "" {
		return "without a run ID"
	}
	return "of run " + run
}

// validRunID reports whether runID can name a run directory.
func validRunID(runID string) bool {
	return runID != "" && runID == filepath.Base(runID) && runID != "." && runID != ".." && !strings.ContainsAny(runID, `/\`)
}

// refuseLiveRunner returns an error unless the run's runner record shows that
// its Runner, on this host, has stopped. Without a record, or on another host,
// ARIES cannot tell, and the operator decides with --force.
func refuseLiveRunner(outputRoot string, hostname func() (string, error), processStart func(int) (uint64, bool, error)) error {
	record, err := readRunnerRecord(outputRoot)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s has no %s, so ARIES cannot tell whether that run has stopped; check that it has, then use --force", outputRoot, runnerRecordName)
	}
	if err != nil {
		return fmt.Errorf("%w, so ARIES cannot tell whether that run has stopped; check that it has, then use --force", err)
	}
	host, err := hostname()
	if err != nil {
		return fmt.Errorf("read this host's name: %w", err)
	}
	if record.Host != host {
		return fmt.Errorf("the run's Runner ran on host %q, not %q; check that it has stopped, then use --force", record.Host, host)
	}
	started, alive, err := processStart(record.PID)
	if err != nil {
		return fmt.Errorf("check the run's Runner (PID %d): %w", record.PID, err)
	}
	if alive && started == record.Start {
		return fmt.Errorf("the run's Runner (PID %d) is still running; stop it first", record.PID)
	}
	return nil
}

# Session snapshot reuse

**Latest snapshot**: The most recent complete, successfully published checkpoint on this session's current branch. It includes the matching RAM, disk, CPU and device state. A newer live state can exist without a newer snapshot.
_Avoid_: Old snapshot.

**Reuse**: Release or leave stopped the session VM and use the latest snapshot as the starting state for the next guest execution. The harness retains replies and session metadata outside the VM.

**False reuse**: A reuse decision that loses a required effect, changes a permitted future observation, or interrupts required progress.

**Progress obligation**: Work the session requires to continue before the next request. A restorable checkpoint does not satisfy this obligation while the VM is stopped.

**Boundary**: The moment after a tool's reply at which the runner decides to publish a checkpoint, reuse the latest snapshot, or keep the VM live.
_Avoid_: checkpoint point, pause point, step.

**Pausable boundary**: A boundary where the VM can stop: the tool has finished, and the workload and the feed are idle.
_Avoid_: eligible boundary.

**Deadline veto**: The rule that keeps the VM live at a boundary when the next recorded request is already due.
_Avoid_: timing guard, next-request check.

# Arm comparison

**Arm**: One run configuration in a comparison. Arms differ only in the tracing and snapshot machinery they use.
_Avoid_: variant, bench, scenario, configuration.

**Precondition set**: Everything that is held equal across the arms of a comparison: the worker, the service launcher, the seed state, the kit, the meter and the recorded schedule.
_Avoid_: environment, env, setup.

**Seed state**: The state of the seed files in the host page cache when the replay starts. Cold: the seed files are not cached. Warm: they are cached and charged to the measured service.
_Avoid_: cache state.

**Tracing machinery**: The parts of the tracing infrastructure other than the syscall tracer itself: the wrapper that starts the traced tool, the per-call binding and probes, and the per-call export and verification.
_Avoid_: tracing overhead, tracer wrapper, infrastructure.

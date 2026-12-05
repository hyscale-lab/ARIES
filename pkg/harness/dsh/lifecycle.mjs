// Cordis extension for DSH 0.2.0-rc.2. The provider seams and tools/execute
// hook are native. RemoteProcess and job teardown internals are release-bound.
import { AsyncLocalStorage } from "node:async_hooks";
import { LocalJobRegistry } from "@deepseek-ai/dsh-jobs-local";
import { SshSubprocessRuntime } from "@deepseek-ai/dsh-subprocess-ssh";
import { z } from "zod";

const launches = new AsyncLocalStorage();

export class AriesSubprocess extends SshSubprocessRuntime {
  spawn(spec) {
    const process = super.spawn(spec);
    const launch = launches.getStore();
    if (launch) launch.resolve({ process, runtime: this });
    return process;
  }
}

export default class AriesJobs extends LocalJobRegistry {
  adopted = new Set();
  launches = new Map();

  constructor(ctx, config) {
    super(ctx, config);
    ctx.on("tools/execute", async (exec, next) => {
      const result = await next();
      if (exec.name !== "bash" || result.isError) return result;
      const { kind, jobId } = result.value;
      if (kind !== "background" && kind !== "promoted") return result;
      const launch = this.launches.get(jobId);
      if (!launch) return result; // already settled
      const remote = await launch.promise;
      if (!remote) return result; // job settled before starting a process
      const { process, runtime } = remote;
      await process.started;
      exec.signal?.throwIfAborted();
      await runtime.ctx.ssh.request("aries.process.preserve", { id: process.id }, z.null(), exec.signal);
      // Provider teardown no longer cancels this handle. Its native explicit
      // termination method and job_kill remain intact while the turn is alive.
      runtime.live.delete(process);
      if (this.launches.get(jobId) === launch) this.adopted.add(jobId);
      return result;
    });
  }

  start(spec) {
    if (spec.kind !== "bash") return super.start(spec);
    const launch = Promise.withResolvers();
    return super.start({
      ...spec,
      run: handle => {
        this.launches.set(handle.id, launch);
        const hooks = launches.run(launch, () => spec.run(handle));
        const clear = () => {
          launch.resolve();
          this.launches.delete(handle.id);
          this.adopted.delete(handle.id);
        };
        hooks.done.then(clear, clear);
        return hooks;
      },
    });
  }

  cancelForTeardown(jobs, reason) {
    const cancel = [];
    for (const job of jobs) {
      if (job.status === "running" && this.adopted.has(job.id)) job.markSettled();
      else cancel.push(job);
    }
    super.cancelForTeardown(cancel, reason);
  }
}

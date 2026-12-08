Central message. Agent sessions are stateful, but their execution state is often transient.

Observation. Agentic execution naturally externalizes state at tool boundaries. Results are returned to the agent, artifacts are written to the filesystem, and much of the volatile execution state becomes unnecessary. Yet conventional sandboxes bind the lifetime of an execution environment to the lifetime of an agent session.

Key insight. A session needs a persistent execution environment only when subsequent execution depends on volatile state that cannot otherwise be recovered. This dependency may change throughout an agent trajectory, independently of the computational complexity of individual tools.

Proposal.

• Track state liveness. At each tool boundary, conservatively determine whether session-relevant volatile state must survive.
• Decouple session and execution lifetimes. When no essential volatile state remains, preserve the filesystem and session metadata, release the VM, and write no session-specific memory checkpoint. Subsequent calls execute in a clean, shared-template environment.
• Preserve state selectively. When essential volatile state remains, retain the VM or checkpoint only the state necessary to preserve execution semantics.
• Adapt execution resources. Use lightweight isolated execution for eligible filesystem operations and native VMs for general execution, without permanently binding either environment to a session.

Hypothesis. By exploiting the transient nature of agent execution state, sandbox resource consumption can scale primarily with concurrent tool execution and essential live state, rather than the number of ongoing agent sessions.

Expected benefit. Higher session density and throughput under fixed resource budgets, reduced checkpoint I/O, and low tool latency without sacrificing isolation or execution semantics.

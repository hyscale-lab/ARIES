Means over replayed runs; times in seconds, CPU in percent of one core.

### openclaw, mb-cpu, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 31.77 |  |
| cold_startup_s |  |  | 18.15 |  |
| provisioning_s |  |  | 3.31 |  |
| harness_prepare_s |  |  | 2.83 |  |
| harness_start_s |  |  | 14.85 |  |
| cold_run_s |  |  | 13.62 |  |
| cold_model_s |  |  | 4.90 |  |
| cold_tool_exec_s |  |  | 5.01 |  |
| cold_harness_logic_s |  |  | 3.71 |  |
| cold_tool_s |  |  | 4.29 |  |
| warm_latency_s |  |  | 10.67 |  |
| warm_model_s |  |  | 3.86 |  |
| warm_tool_exec_s |  |  | 4.68 |  |
| warm_harness_logic_s |  |  | 2.13 |  |
| warm_tool_s |  |  | 4.35 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 51.29 |  |
| harness_collect_s |  |  | 0.57 |  |
| isolation_s |  |  | 3.02 |  |
| evaluation_s |  |  | 1.66 |  |
| cleanup_s |  |  | 3.60 |  |
| cold_tool_mean_ms |  |  | 857.24 |  |
| warm_tool_mean_ms |  |  | 869.80 |  |
| cold_harness_tool_mean_ms |  |  | 4066.20 |  |
| warm_harness_tool_mean_ms |  |  | 4074.00 |  |
| sandbox_cpu_mean |  |  | 17.26 |  |
| sandbox_cpu_peak |  |  | 108.21 |  |
| harness_cpu_peak |  |  | 286.06 |  |
| harness_memory_peak_mib |  |  | 934.91 |  |

### openclaw, mb-noop, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 22.77 |  |
| cold_startup_s |  |  | 17.95 |  |
| provisioning_s |  |  | 3.51 |  |
| harness_prepare_s |  |  | 3.00 |  |
| harness_start_s |  |  | 14.47 |  |
| cold_run_s |  |  | 4.82 |  |
| cold_model_s |  |  | 1.19 |  |
| cold_tool_exec_s |  |  | 0.00 |  |
| cold_harness_logic_s |  |  | 3.63 |  |
| cold_tool_s |  |  | 0.00 |  |
| warm_latency_s |  |  | 2.58 |  |
| warm_model_s |  |  | 0.74 |  |
| warm_tool_exec_s |  |  | 0.00 |  |
| warm_harness_logic_s |  |  | 1.84 |  |
| warm_tool_s |  |  | 0.00 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 33.90 |  |
| harness_collect_s |  |  | 0.57 |  |
| isolation_s |  |  | 2.85 |  |
| evaluation_s |  |  | 1.66 |  |
| cleanup_s |  |  | 3.48 |  |
| cold_tool_mean_ms |  |  |  |  |
| warm_tool_mean_ms |  |  |  |  |
| cold_harness_tool_mean_ms |  |  |  |  |
| warm_harness_tool_mean_ms |  |  |  |  |
| sandbox_cpu_mean |  |  | 0.93 |  |
| sandbox_cpu_peak |  |  | 11.03 |  |
| harness_cpu_peak |  |  | 192.21 |  |
| harness_memory_peak_mib |  |  | 788.19 |  |

### openclaw, mb-one-call, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 25.35 |  |
| cold_startup_s |  |  | 17.95 |  |
| provisioning_s |  |  | 3.38 |  |
| harness_prepare_s |  |  | 2.89 |  |
| harness_start_s |  |  | 14.60 |  |
| cold_run_s |  |  | 7.40 |  |
| cold_model_s |  |  | 2.35 |  |
| cold_tool_exec_s |  |  | 1.19 |  |
| cold_harness_logic_s |  |  | 3.85 |  |
| cold_tool_s |  |  | 0.62 |  |
| warm_latency_s |  |  | 5.49 |  |
| warm_model_s |  |  | 2.45 |  |
| warm_tool_exec_s |  |  | 0.96 |  |
| warm_harness_logic_s |  |  | 2.07 |  |
| warm_tool_s |  |  | 0.61 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 39.53 |  |
| harness_collect_s |  |  | 0.57 |  |
| isolation_s |  |  | 2.92 |  |
| evaluation_s |  |  | 1.65 |  |
| cleanup_s |  |  | 3.56 |  |
| cold_tool_mean_ms |  |  | 123.44 |  |
| warm_tool_mean_ms |  |  | 122.52 |  |
| cold_harness_tool_mean_ms |  |  | 320.00 |  |
| warm_harness_tool_mean_ms |  |  | 366.60 |  |
| sandbox_cpu_mean |  |  | 1.06 |  |
| sandbox_cpu_peak |  |  | 10.51 |  |
| harness_cpu_peak |  |  | 205.92 |  |
| harness_memory_peak_mib |  |  | 993.24 |  |

### openclaw, mb-output, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 26.10 |  |
| cold_startup_s |  |  | 17.80 |  |
| provisioning_s |  |  | 3.25 |  |
| harness_prepare_s |  |  | 2.77 |  |
| harness_start_s |  |  | 14.57 |  |
| cold_run_s |  |  | 8.30 |  |
| cold_model_s |  |  | 2.96 |  |
| cold_tool_exec_s |  |  | 1.45 |  |
| cold_harness_logic_s |  |  | 3.88 |  |
| cold_tool_s |  |  | 0.62 |  |
| warm_latency_s |  |  | 5.88 |  |
| warm_model_s |  |  | 3.08 |  |
| warm_tool_exec_s |  |  | 1.03 |  |
| warm_harness_logic_s |  |  | 1.78 |  |
| warm_tool_s |  |  | 0.61 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 40.53 |  |
| harness_collect_s |  |  | 0.57 |  |
| isolation_s |  |  | 2.93 |  |
| evaluation_s |  |  | 1.66 |  |
| cleanup_s |  |  | 3.40 |  |
| cold_tool_mean_ms |  |  | 123.24 |  |
| warm_tool_mean_ms |  |  | 122.92 |  |
| cold_harness_tool_mean_ms |  |  |  |  |
| warm_harness_tool_mean_ms |  |  |  |  |
| sandbox_cpu_mean |  |  | 1.06 |  |
| sandbox_cpu_peak |  |  | 10.66 |  |
| harness_cpu_peak |  |  | 183.94 |  |
| harness_memory_peak_mib |  |  | 1120.06 |  |

### openclaw, mb-ten-calls, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 43.08 |  |
| cold_startup_s |  |  | 17.17 |  |
| provisioning_s |  |  | 3.43 |  |
| harness_prepare_s |  |  | 2.94 |  |
| harness_start_s |  |  | 13.76 |  |
| cold_run_s |  |  | 25.91 |  |
| cold_model_s |  |  | 14.90 |  |
| cold_tool_exec_s |  |  | 6.80 |  |
| cold_harness_logic_s |  |  | 4.21 |  |
| cold_tool_s |  |  | 4.36 |  |
| warm_latency_s |  |  | 24.54 |  |
| warm_model_s |  |  | 15.79 |  |
| warm_tool_exec_s |  |  | 6.09 |  |
| warm_harness_logic_s |  |  | 2.67 |  |
| warm_tool_s |  |  | 4.31 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 76.22 |  |
| harness_collect_s |  |  | 0.57 |  |
| isolation_s |  |  | 2.98 |  |
| evaluation_s |  |  | 1.66 |  |
| cleanup_s |  |  | 3.38 |  |
| cold_tool_mean_ms |  |  | 106.27 |  |
| warm_tool_mean_ms |  |  | 105.22 |  |
| cold_harness_tool_mean_ms |  |  | 322.46 |  |
| warm_harness_tool_mean_ms |  |  | 301.80 |  |
| sandbox_cpu_mean |  |  | 1.51 |  |
| sandbox_cpu_peak |  |  | 11.41 |  |
| harness_cpu_peak |  |  | 188.09 |  |
| harness_memory_peak_mib |  |  | 927.31 |  |

Per-run rows: tasks.csv

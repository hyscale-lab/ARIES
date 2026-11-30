Means over replayed runs; times in seconds, CPU in percent of one core.

### hermes, mb-cpu, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 31.54 |  |
| cold_startup_s |  |  | 14.31 |  |
| provisioning_s |  |  | 3.13 |  |
| harness_prepare_s |  |  | 1.83 |  |
| harness_start_s |  |  | 12.06 |  |
| cold_run_s |  |  | 17.23 |  |
| cold_model_s |  |  | 2.66 |  |
| cold_tool_exec_s |  |  | 4.99 |  |
| cold_harness_logic_s |  |  | 9.58 |  |
| cold_tool_s |  |  | 5.38 |  |
| warm_latency_s |  |  | 8.02 |  |
| warm_model_s |  |  | 2.72 |  |
| warm_tool_exec_s |  |  | 4.87 |  |
| warm_harness_logic_s |  |  | 0.42 |  |
| warm_tool_s |  |  | 4.51 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 49.72 |  |
| harness_collect_s |  |  | 3.06 |  |
| isolation_s |  |  | 1.93 |  |
| evaluation_s |  |  | 1.68 |  |
| cleanup_s |  |  | 3.50 |  |
| cold_tool_mean_ms |  |  | 192.30 |  |
| warm_tool_mean_ms |  |  | 321.90 |  |
| cold_harness_tool_mean_ms |  |  | 4992.83 |  |
| warm_harness_tool_mean_ms |  |  | 4874.65 |  |
| sandbox_cpu_mean |  |  | 16.89 |  |
| sandbox_cpu_peak |  |  | 113.17 |  |
| harness_cpu_peak |  |  | 199.99 |  |
| harness_memory_peak_mib |  |  | 262.62 |  |

### hermes, mb-noop, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 24.59 |  |
| cold_startup_s |  |  | 14.19 |  |
| provisioning_s |  |  | 3.34 |  |
| harness_prepare_s |  |  | 2.02 |  |
| harness_start_s |  |  | 11.73 |  |
| cold_run_s |  |  | 10.40 |  |
| cold_model_s |  |  | 0.92 |  |
| cold_tool_exec_s |  |  | 0.00 |  |
| cold_harness_logic_s |  |  | 9.48 |  |
| cold_tool_s |  |  | 0.87 |  |
| warm_latency_s |  |  | 1.65 |  |
| warm_model_s |  |  | 1.28 |  |
| warm_tool_exec_s |  |  | 0.00 |  |
| warm_harness_logic_s |  |  | 0.36 |  |
| warm_tool_s |  |  | 0.00 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 36.34 |  |
| harness_collect_s |  |  | 3.11 |  |
| isolation_s |  |  | 1.80 |  |
| evaluation_s |  |  | 1.68 |  |
| cleanup_s |  |  | 3.51 |  |
| cold_tool_mean_ms |  |  | 62.21 |  |
| warm_tool_mean_ms |  |  |  |  |
| cold_harness_tool_mean_ms |  |  |  |  |
| warm_harness_tool_mean_ms |  |  |  |  |
| sandbox_cpu_mean |  |  | 1.16 |  |
| sandbox_cpu_peak |  |  | 10.52 |  |
| harness_cpu_peak |  |  | 171.17 |  |
| harness_memory_peak_mib |  |  | 272.17 |  |

### hermes, mb-one-call, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 27.99 |  |
| cold_startup_s |  |  | 14.99 |  |
| provisioning_s |  |  | 3.18 |  |
| harness_prepare_s |  |  | 1.86 |  |
| harness_start_s |  |  | 12.70 |  |
| cold_run_s |  |  | 13.00 |  |
| cold_model_s |  |  | 2.40 |  |
| cold_tool_exec_s |  |  | 1.23 |  |
| cold_harness_logic_s |  |  | 9.36 |  |
| cold_tool_s |  |  | 1.74 |  |
| warm_latency_s |  |  | 3.68 |  |
| warm_model_s |  |  | 2.07 |  |
| warm_tool_exec_s |  |  | 1.22 |  |
| warm_harness_logic_s |  |  | 0.39 |  |
| warm_tool_s |  |  | 0.86 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 41.96 |  |
| harness_collect_s |  |  | 3.07 |  |
| isolation_s |  |  | 2.09 |  |
| evaluation_s |  |  | 1.68 |  |
| cleanup_s |  |  | 3.46 |  |
| cold_tool_mean_ms |  |  | 61.99 |  |
| warm_tool_mean_ms |  |  | 61.76 |  |
| cold_harness_tool_mean_ms |  |  | 1232.95 |  |
| warm_harness_tool_mean_ms |  |  | 1221.86 |  |
| sandbox_cpu_mean |  |  | 1.63 |  |
| sandbox_cpu_peak |  |  | 10.84 |  |
| harness_cpu_peak |  |  | 236.63 |  |
| harness_memory_peak_mib |  |  | 273.75 |  |

### hermes, mb-output, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 27.29 |  |
| cold_startup_s |  |  | 14.26 |  |
| provisioning_s |  |  | 3.02 |  |
| harness_prepare_s |  |  | 1.72 |  |
| harness_start_s |  |  | 12.11 |  |
| cold_run_s |  |  | 13.03 |  |
| cold_model_s |  |  | 2.33 |  |
| cold_tool_exec_s |  |  | 1.24 |  |
| cold_harness_logic_s |  |  | 9.46 |  |
| cold_tool_s |  |  | 1.73 |  |
| warm_latency_s |  |  | 3.99 |  |
| warm_model_s |  |  | 2.39 |  |
| warm_tool_exec_s |  |  | 1.21 |  |
| warm_harness_logic_s |  |  | 0.39 |  |
| warm_tool_s |  |  | 0.86 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 41.27 |  |
| harness_collect_s |  |  | 3.08 |  |
| isolation_s |  |  | 1.85 |  |
| evaluation_s |  |  | 1.68 |  |
| cleanup_s |  |  | 3.38 |  |
| cold_tool_mean_ms |  |  | 61.96 |  |
| warm_tool_mean_ms |  |  | 61.61 |  |
| cold_harness_tool_mean_ms |  |  | 1239.80 |  |
| warm_harness_tool_mean_ms |  |  | 1209.65 |  |
| sandbox_cpu_mean |  |  | 1.46 |  |
| sandbox_cpu_peak |  |  | 10.59 |  |
| harness_cpu_peak |  |  | 178.39 |  |
| harness_memory_peak_mib |  |  | 273.74 |  |

### hermes, mb-ten-calls, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 42.52 |  |
| cold_startup_s |  |  | 13.93 |  |
| provisioning_s |  |  | 3.20 |  |
| harness_prepare_s |  |  | 1.90 |  |
| harness_start_s |  |  | 11.60 |  |
| cold_run_s |  |  | 28.59 |  |
| cold_model_s |  |  | 13.93 |  |
| cold_tool_exec_s |  |  | 4.33 |  |
| cold_harness_logic_s |  |  | 10.32 |  |
| cold_tool_s |  |  | 3.70 |  |
| warm_latency_s |  |  | 18.79 |  |
| warm_model_s |  |  | 13.72 |  |
| warm_tool_exec_s |  |  | 4.28 |  |
| warm_harness_logic_s |  |  | 0.79 |  |
| warm_tool_s |  |  | 2.84 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 71.38 |  |
| harness_collect_s |  |  | 3.10 |  |
| isolation_s |  |  | 1.90 |  |
| evaluation_s |  |  | 1.67 |  |
| cleanup_s |  |  | 3.40 |  |
| cold_tool_mean_ms |  |  | 57.75 |  |
| warm_tool_mean_ms |  |  | 56.72 |  |
| cold_harness_tool_mean_ms |  |  | 433.17 |  |
| warm_harness_tool_mean_ms |  |  | 427.58 |  |
| sandbox_cpu_mean |  |  | 1.74 |  |
| sandbox_cpu_peak |  |  | 11.39 |  |
| harness_cpu_peak |  |  | 215.34 |  |
| harness_memory_peak_mib |  |  | 270.07 |  |

### openclaw, mb-cpu, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 31.86 |  |
| cold_startup_s |  |  | 17.97 |  |
| provisioning_s |  |  | 3.29 |  |
| harness_prepare_s |  |  | 2.80 |  |
| harness_start_s |  |  | 14.69 |  |
| cold_run_s |  |  | 13.89 |  |
| cold_model_s |  |  | 4.90 |  |
| cold_tool_exec_s |  |  | 5.08 |  |
| cold_harness_logic_s |  |  | 3.91 |  |
| cold_tool_s |  |  | 4.45 |  |
| warm_latency_s |  |  | 10.66 |  |
| warm_model_s |  |  | 3.86 |  |
| warm_tool_exec_s |  |  | 4.50 |  |
| warm_harness_logic_s |  |  | 2.31 |  |
| warm_tool_s |  |  | 4.21 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 51.41 |  |
| harness_collect_s |  |  | 0.58 |  |
| isolation_s |  |  | 3.26 |  |
| evaluation_s |  |  | 1.66 |  |
| cleanup_s |  |  | 3.39 |  |
| cold_tool_mean_ms |  |  | 889.88 |  |
| warm_tool_mean_ms |  |  | 842.20 |  |
| cold_harness_tool_mean_ms |  |  | 4224.40 |  |
| warm_harness_tool_mean_ms |  |  | 3906.00 |  |
| sandbox_cpu_mean |  |  | 16.33 |  |
| sandbox_cpu_peak |  |  | 107.20 |  |
| harness_cpu_peak |  |  | 195.51 |  |
| harness_memory_peak_mib |  |  | 1076.45 |  |

### openclaw, mb-noop, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 23.05 |  |
| cold_startup_s |  |  | 18.20 |  |
| provisioning_s |  |  | 3.50 |  |
| harness_prepare_s |  |  | 2.99 |  |
| harness_start_s |  |  | 14.73 |  |
| cold_run_s |  |  | 4.84 |  |
| cold_model_s |  |  | 1.19 |  |
| cold_tool_exec_s |  |  | 0.00 |  |
| cold_harness_logic_s |  |  | 3.66 |  |
| cold_tool_s |  |  | 0.00 |  |
| warm_latency_s |  |  | 2.69 |  |
| warm_model_s |  |  | 0.74 |  |
| warm_tool_exec_s |  |  | 0.00 |  |
| warm_harness_logic_s |  |  | 1.96 |  |
| warm_tool_s |  |  | 0.00 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 34.03 |  |
| harness_collect_s |  |  | 0.56 |  |
| isolation_s |  |  | 2.80 |  |
| evaluation_s |  |  | 1.66 |  |
| cleanup_s |  |  | 3.28 |  |
| cold_tool_mean_ms |  |  |  |  |
| warm_tool_mean_ms |  |  |  |  |
| cold_harness_tool_mean_ms |  |  |  |  |
| warm_harness_tool_mean_ms |  |  |  |  |
| sandbox_cpu_mean |  |  | 0.87 |  |
| sandbox_cpu_peak |  |  | 9.56 |  |
| harness_cpu_peak |  |  | 238.71 |  |
| harness_memory_peak_mib |  |  | 779.51 |  |

### openclaw, mb-one-call, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 25.54 |  |
| cold_startup_s |  |  | 17.89 |  |
| provisioning_s |  |  | 3.43 |  |
| harness_prepare_s |  |  | 2.94 |  |
| harness_start_s |  |  | 14.49 |  |
| cold_run_s |  |  | 7.65 |  |
| cold_model_s |  |  | 2.35 |  |
| cold_tool_exec_s |  |  | 1.19 |  |
| cold_harness_logic_s |  |  | 4.11 |  |
| cold_tool_s |  |  | 0.62 |  |
| warm_latency_s |  |  | 5.25 |  |
| warm_model_s |  |  | 2.45 |  |
| warm_tool_exec_s |  |  | 1.01 |  |
| warm_harness_logic_s |  |  | 1.79 |  |
| warm_tool_s |  |  | 0.61 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 39.16 |  |
| harness_collect_s |  |  | 0.57 |  |
| isolation_s |  |  | 2.69 |  |
| evaluation_s |  |  | 1.65 |  |
| cleanup_s |  |  | 3.46 |  |
| cold_tool_mean_ms |  |  | 123.08 |  |
| warm_tool_mean_ms |  |  | 122.56 |  |
| cold_harness_tool_mean_ms |  |  | 321.60 |  |
| warm_harness_tool_mean_ms |  |  | 380.40 |  |
| sandbox_cpu_mean |  |  | 1.19 |  |
| sandbox_cpu_peak |  |  | 14.40 |  |
| harness_cpu_peak |  |  | 202.91 |  |
| harness_memory_peak_mib |  |  | 1042.15 |  |

### openclaw, mb-output, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 24.90 |  |
| cold_startup_s |  |  | 16.81 |  |
| provisioning_s |  |  | 3.30 |  |
| harness_prepare_s |  |  | 2.80 |  |
| harness_start_s |  |  | 13.53 |  |
| cold_run_s |  |  | 8.09 |  |
| cold_model_s |  |  | 2.96 |  |
| cold_tool_exec_s |  |  | 1.47 |  |
| cold_harness_logic_s |  |  | 3.65 |  |
| cold_tool_s |  |  | 0.61 |  |
| warm_latency_s |  |  | 6.03 |  |
| warm_model_s |  |  | 3.08 |  |
| warm_tool_exec_s |  |  | 1.02 |  |
| warm_harness_logic_s |  |  | 1.93 |  |
| warm_tool_s |  |  | 0.62 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 39.32 |  |
| harness_collect_s |  |  | 0.57 |  |
| isolation_s |  |  | 2.82 |  |
| evaluation_s |  |  | 1.65 |  |
| cleanup_s |  |  | 3.34 |  |
| cold_tool_mean_ms |  |  | 122.92 |  |
| warm_tool_mean_ms |  |  | 123.36 |  |
| cold_harness_tool_mean_ms |  |  |  |  |
| warm_harness_tool_mean_ms |  |  |  |  |
| sandbox_cpu_mean |  |  | 1.21 |  |
| sandbox_cpu_peak |  |  | 11.02 |  |
| harness_cpu_peak |  |  | 238.10 |  |
| harness_memory_peak_mib |  |  | 1005.57 |  |

### openclaw, mb-ten-calls, warm-parallel (solved: native 0/0, ARIES Docker 0/0, ARIES Kubernetes 5/5)

| Measure | Native | ARIES Docker | ARIES Kubernetes | Kubernetes − Docker |
| --- | --- | --- | --- | --- |
| cold_latency_s |  |  | 43.68 |  |
| cold_startup_s |  |  | 17.92 |  |
| provisioning_s |  |  | 3.25 |  |
| harness_prepare_s |  |  | 2.77 |  |
| harness_start_s |  |  | 14.69 |  |
| cold_run_s |  |  | 25.76 |  |
| cold_model_s |  |  | 14.90 |  |
| cold_tool_exec_s |  |  | 6.66 |  |
| cold_harness_logic_s |  |  | 4.19 |  |
| cold_tool_s |  |  | 4.31 |  |
| warm_latency_s |  |  | 24.61 |  |
| warm_model_s |  |  | 15.79 |  |
| warm_tool_exec_s |  |  | 6.06 |  |
| warm_harness_logic_s |  |  | 2.76 |  |
| warm_tool_s |  |  | 4.32 |  |
| agent_internal_s |  |  |  |  |
| task_s |  |  | 76.84 |  |
| harness_collect_s |  |  | 0.57 |  |
| isolation_s |  |  | 2.94 |  |
| evaluation_s |  |  | 1.66 |  |
| cleanup_s |  |  | 3.39 |  |
| cold_tool_mean_ms |  |  | 105.06 |  |
| warm_tool_mean_ms |  |  | 105.27 |  |
| cold_harness_tool_mean_ms |  |  | 310.74 |  |
| warm_harness_tool_mean_ms |  |  | 300.64 |  |
| sandbox_cpu_mean |  |  | 1.51 |  |
| sandbox_cpu_peak |  |  | 10.19 |  |
| harness_cpu_peak |  |  | 208.04 |  |
| harness_memory_peak_mib |  |  | 1041.14 |  |

Per-run rows: tasks.csv

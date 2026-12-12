# Tessariq factory pilot

**Status:** Draft

**Decision:** Test whether Tessariq earns a place between a factory and a coding agent. Give Taskrail a patch and a reliable account of one execution. Keep acceptance, retries, integration and publication with the factory. A separate evaluator can later ask Tessariq to run commands against a supplied candidate.

This is a proposal for replacing the **draft** v0.2.0 scope, not a new active spec. The v0.1.0 contract and its existing evidence readers remain in force. No release, cross-repository work or tracker transition follows from this document.

## Release intent

The first user is an operator running their own unattended Taskrail implementation loop. The second use is comparing agent runs under known conditions. Judge the pilot by reliability, operator effort, research value and total maintenance cost, in that order. No Tessariq account, hosted service or particular model vendor is required. Agents, registries and providers may have their own requirements.

**Budget assumption:** cap each stage at ten engineering days: controlled first slice, guarded Docker and Taskrail pilot, then comparative trial. These are stop points, not delivery estimates. Stop at each boundary if the outcome is missing, unsafe or no more useful than the wrapper. A thin wrapper winning is a useful research result.

**First slice:** one clean Git base, one repository task, one existing adapter, one worktree. A caller can consume a versioned result and reconstruct the candidate after the workspace disappears, including after an ordinary failed agent exit. Use controlled fixtures only. Do not wait for new sandbox checks, a policy language or Taskrail integration to test this. Do not enable unattended use on untrusted inputs at this stage.

## Decision boundaries

The interviews settled the agent-oriented interface with a custom command option, separate Taskrail adapter, Docker reference backend, patch-first handoff, check semantics and eventual independent checking. The following are delegated design defaults, reversible after the pilot:

| Decision | Default and cost |
| --- | --- |
| Q13: authority | The operator supplies the effective policy outside the checkout. Start with explicit inputs, no new policy language. Ignore repository policy for authority. Later allow restrictions only by intersection. This costs some repeated caller configuration. |
| Q14: reproducibility | Always record enough to reconstruct the request, explicitly identifying unavailable versions and mutable inputs. In strict mode require an immutable runtime digest, identified tools and disabled auto-update or refuse before launch. Caches, external dependencies and model behavior can still vary. Never promise identical outcomes. |
| Q15: credentials | Declare exposure per workload: none, readable scoped credentials, readable legacy mounts, or brokered access. Default to none for independent checks. Prefer short-lived scoped access where supported. A read-only mount is still readable. Require explicit approval of that exposure; refuse a broker-only request until a backend provides it. Do not build a broker for this pilot. |
| Compatibility | Add an opt-in factory path. Keep existing CLI defaults, local `attach`, host `--pre`/`--verify`, legacy status and explicit `promote`. No automatic branch creation. The factory path disallows host hooks. No silent reinterpretation of `--verify`. |

## Receipt and handoff

Select the factory contract with `run --factory --attempt <uuid> <task.md>`. The selector implies JSON. Do not change behavior through a formatting flag. Reject host hooks, interactive/attach flags and duplicate attempt keys. Only the guarded stage adds ordered, repeatable `--check` values, each a JSON argv array from the operator, never an implicit host shell.

After argument validation, emit one versioned stdout document and send diagnostics to stderr. For example, a refusal before allocation is `{"schema_version":1,"attempt":"9c918520-024a-4c72-b529-4ebf9fcf757e","state":"refused","reason":"dirty_repository","run_id":null}`. On allocation, atomically reserve the UUID for that repository in `.tessariq/attempts/<uuid>.json` with the run ID before provisioning resources. A caller reads that record and then `.tessariq/runs/<run_id>/receipt.json` directly, without polling or mutating the run. A missing mapping or final receipt after a lost process means unknown, never permission to retry.

Allocated receipts require `schema_version: 1`, `attempt`, `run_id`, `state`, `input` (task digest and reference, base, agent, model and available versions), `runtime`, `policy` (requested and effective), `started_at`, `finished_at`, `agent`, `candidate`, ordered `checks`, `cleanup` and local `evidence` references. Unobserved phases carry explicit reasons. After all cleanup attempts, persist the owner-only receipt atomically before returning it. Keep credentials and raw environment values out. Treat output files as sensitive.

- Distinguish agent exit, cancellation, timeout, launch failure and unknown outcome. Record candidate as available, no change, failed capture or unknown. Record each check separately, including skips. Distinguish workload termination, container cleanup, proxy teardown, credential-bearing runtime-state disposal and intentional workspace retention/removal. Report unresolved resources and recovery locators even when another phase already failed.
- Exit zero only for a completed successful execution with all required checks passed, durable evidence and resolved cleanup. A no-change result can be successful. Nonzero never implies no candidate. No `accepted` field. A missing, incomplete, contradictory or unsupported receipt means stop and reconcile by explicit ID; never infer success from `last`, an agent transcript or a trace. On writer failure return nonzero and identify the run if allocated. A killed runner may produce no final document.
- After stopping agent writes, capture the base SHA, binary-capable patch, patch digest and resulting Git tree ID **before** checks. Include non-ignored new files and deletions. Verify replay against the recorded base in a disposable checkout before handoff. Refuse mismatches, missing objects or unsupported changes. Do not promise integrity against a host that rewrites all local evidence. Existing `promote` keeps its cleanup and consistency guards. For new receipts verify the resulting tree before publishing a branch. No requirement to promote before export.
- `diff.patch` and `diffstat.txt` always describe the pre-check candidate. Store check changes separately. For factory runs, `status.json` projects the aggregate outcome onto legacy states, preserving timeout, kill or interrupt and mapping incomplete outcomes to failure. Mark factory runs in the manifest so a missing receipt cannot trigger legacy fallback. Earlier evidence remains readable. Only the receipt distinguishes all phases.

## Guarded execution

Trust the operator and host runner. Treat the agent, repository, tests and output as potentially compromised. This is single-operator infrastructure, not hostile multi-tenancy. The backend must enforce the requested filesystem, privilege, network and credential limits before code runs. Record effective limits. Reject unsupported controls, conflicting flags and unauthorized network expansion. The host must not execute candidate-provided hooks, filters or commands while reconstructing a candidate. Never give the workload a host Docker socket, writable evidence or host home.

Use one wall-clock budget for factory setup, agent and ordered checks. Cancellation or expiry stops new workloads. Allow a separately bounded host finalization period for termination, safe partial capture, replay, cleanup and receipt writing even after cancellation. Record overruns and capture failures separately. A successful check cannot clear an agent failure. A failed check cannot erase a candidate. If termination cannot be established, do not label a snapshot stable or start checks. Record why. The factory owns any retry decision.

Docker currently runs the agent as the container command. Waiting for that container to exit does not leave a running environment for checks. Before claiming reuse, demonstrate that the runner can end the agent workload and its descendants, retain the environment and control subsequent commands. If this cannot be demonstrated safely, block same-sandbox checks and bring back a design alternative. Do not substitute host execution or silently use a clean environment.

## Observed checks

Stop each check and its descendants before measuring its final tree or starting the next check. If any writer might remain, mark attribution unknown, skip later checks and perform bounded cleanup.

For factory runs with a stable candidate, execute operator-selected checks in order in the existing sandbox, including on a nonzero agent exit. Skip checks if no candidate exists, the budget expires, cancellation occurs or the environment is unsafe. Continue after individual failures while safe and within budget. Record command identity, target, environment, start/end, exit or skip reason, output references and before/after candidate identities. Suppress raw secrets in configuration; supply sensitive values through approved credential channels. If identity becomes unavailable, mark affected results unbound and stop when safety is uncertain.

**Discriminating case:** a formatter changes A to B and exits 1. Tests then pass on B. Export A, retain both results, identify B as the test input and report a nonzero command outcome. Do not claim that A passed. Ignore cache-only drift outside the exported tree. Boundary comparisons cannot detect temporary edits that were reverted. The reused environment may contain modified tools, tests and readable credentials. If the requested check exposure is stricter than the environment, refuse that combination before launch.

## Diagnostics

OpenTelemetry is optional host-side diagnostics. The initial implementation traces `run` and `promote` with command state, duration and run ID where available. Keep local evidence authoritative. No automatic logs, task contents, paths, command lines, patch data, credentials or raw errors in spans. Collector failure cannot change execution results. Explicit host export is independent of the sandbox's egress mode. Disable export when the operator requires no host network traffic.

Only after typed phase outcomes exist, consider child spans for setup, agent, capture, checks and cleanup, plus correlation with a trusted caller's trace. Keep IDs out of metric labels. Defer metrics, log forwarding and dashboards until a measured diagnosis problem justifies them. A missing span is never a missing check verdict.

## Comparative trial

First prove refusal of unauthorized network expansion and incompatible credential exposure, safe Git replay without host hook/filter invocation, termination of background writers and recovery after losing the runner during setup. Only then use the separate adapter with an explicitly permitted Taskrail task in a disposable checkout. The adapter must expose a failed attempt's patch and phase outcomes without marking the task accepted or publishing anything. Stop here if it cannot.

Before running trials, freeze the inputs, policies, agent versions, budgets and scoring sheet. Use a thin Git + sandbox + command wrapper with equivalent controls as the baseline. If it cannot enforce the controls, record the shortfall; never run a weaker configuration on untrusted work. Use identical scripted workloads first, then three permitted Taskrail tasks on both paths in alternating order. Use a second agent on one task as a research check, not a model ranking. Record model settings and any unavailable metadata. Keep task and model effects distinct from runtime failures.

Test clean success, no change, nonzero exit with a patch, check drift, timeout, cancellation, lost runner, cleanup failure and unavailable collector. For each record whether the operator can reconstruct the exact patch, identify the failing phase and decide whether to stop without reading the conversation. Record interventions, minutes to diagnose, wall time and adapter code maintained. An explicit unknown with actionable recovery is preferable to a false success; count unresolved outcomes separately.

**Proposed decision rule:** any false success, wrong-tree handoff or mandatory control violation blocks adoption. Prefer fewer unresolved outcomes across matched cases. If tied, require at least one repeated reduction in manual intervention on two different tasks without a reliability regression. Otherwise keep the wrapper unless a specific research benefit merits a separate, capped experiment. Missing access, incomparable setups or inconsistent results mean inconclusive, not a win. A small trial cannot establish a population failure rate.

## Release and deferred scope

Before release, compare the CLI and evidence against this contract and audit README, AGENTS.md, CLAUDE.md, command and runtime docs, development workflow, architecture notes, changelog and release checklist. Correct drift or block release. Preserve old evidence fixtures and the local workflow. Fall back to the legacy CLI for trusted local runs or pause the factory; do not downgrade an unattended policy. Spec activation, cross-repo changes, publishing images, tags and releases require separate authorization.

Defer `copy+patch`, `repo-rw`, resume, runtime baking, multiple backend implementations, portable bundles, attestation and an evidence standard. Keep a generic **agent** argv option, independent `check` against supplied candidates and a separate evaluator as future directions gated on a demonstrated consumer. No scheduler, scoring engine, automatic retry, acceptance, merge or full CI system in Tessariq.

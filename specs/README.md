# Tessariq Specs

This folder contains the versioned product specs for Tessariq.

## Reading order

1. Read [v0.1.0](tessariq-v0.1.0.md) for the active implementation contract.
2. Read the [factory pilot](factory-pilot.md) and [delivery plan](../docs/workflow/factory-pilot-plan.md) for the approved next experiment. The pilot has not replaced the active spec.
3. Consult the [future designs](#future-designs) before revisiting workspace modes, resume, custom runtimes or operator tools.

## Why the specs are versioned

- Each version has a clear release intent, so the team can verify whether the release actually taught us what it was supposed to teach.
- Versioned specs force scope discipline. Power-user and operator features should not blur the learning goals of the first release.
- Later versions inherit earlier invariants unless a spec explicitly changes them.

## Versions

### v0.1.0

Reasoning:
- Prove the core product loop before broadening the surface area.
- Validate the detached local workflow: `run -> attach if needed -> promote`.
- Validate evidence quality and proxy-based egress control with the simplest workspace model.
- Validate the agent/runtime split: selected agents, runtime-image override, minimal reference runtime, and read-only auth reuse.

Primary scope:
- `worktree` workspace only
- clean-repo-only execution
- core CLI only: `init`, `version`, `run`, `attach`, `promote`
- first-party agents: `claude-code`, `opencode`
- one official minimal reference runtime image

## Future designs

The version numbers below identify the original drafts. They do not reserve release slots. Keep both full designs, including their failure cases, acceptance scenarios and implementation notes, accessible in this checkout when the versioned specs change.

### v0.2.0

The [workspace draft](tessariq-v0.2.0.md) separates three needs. Reconsider them independently after the pilot:

- If callers cannot use worktrees, revisit [`copy+patch`](tessariq-v0.2.0.md#workspace-guarantees). Preserve a stable base, deterministic cumulative patches and single-commit promotion. A patch handoff alone does not require a new workspace mode.
- If operators need to work in a dirty checkout, revisit [`repo-rw` promotion](tessariq-v0.2.0.md#promote-rules-by-workspace). Require explicit unsafe opt-in, preserve pre-existing edits and refuse promotion after `HEAD` moves. Keep this outside the unattended pilot.
- If restarting lost work is costly, revisit [same-mode resume](tessariq-v0.2.0.md#resume-rules) and [lineage evidence](tessariq-v0.2.0.md#evidence-additions). Retain untracked non-ignored files and refuse live, mismatched or unreconstructable parents.

### v0.3.0

The [custom runtime draft](tessariq-v0.3.0.md) is useful even if no additional workspace mode ships. Revisit `runtime bake` when teams repeatedly build derived images by hand. Keep the embedded safe baseline, user-chosen tools, non-root execution, read-only auth, [provenance](tessariq-v0.3.0.md#runtime-provenance) and [agent validation](tessariq-v0.3.0.md#runtime-validation). The original inheritance section describes the earlier roadmap, not a prerequisite for baking.

### Later versions

- After baking proves useful, consider [devcontainer-derived runtimes](tessariq-v0.3.0.md#deferred-devcontainer-support). Treat configuration as build input and retain Tessariq's safety policy.
- Use recurring operator problems to prioritize `inspect`, `logs`, `list`, `stop`, `clean` and `doctor`. Keep cleanup distinct from the decision to discard recoverable work.
- The [pilot's deferred scope](factory-pilot.md#release-and-deferred-scope) also retains custom agent commands, independent checks, portable bundles, additional backends and attestation. Evaluation belongs in a separate project.

## Authoring conventions

- Each versioned spec must declare a document `Status` in the header.
- The `Status` line must contain only one of these values: `Draft`, `In Progress`, or `Done`.
- `Draft` means the version is exploratory or planned and is not yet the active implementation baseline.
- `In Progress` means the version is the active implementation baseline and remains normative while delivery is underway.
- `Done` means the version is shipped or otherwise contract-locked; further behavior changes should be introduced in a newer versioned spec.
- Each versioned spec must include a `Release intent` section.
- Specs should state both what is in scope and what is intentionally deferred.
- Versioned specs should optimize for user-visible contracts, guarantees, and acceptance scenarios rather than runtime internals.
- Each versioned spec may include an `Implementation Notes (Informative)` section for version-specific runtime detail.
- Informative sections describe likely implementation shape, but the normative sections in the same file define release behavior.
- Repo-tracked Markdown belongs in `specs/` at the repository root; generated runtime state belongs in `<repo>/.tessariq/`.

## Terminology

- `Status` refers to spec-document maturity in the document header.
- `run state` or `run outcome` refers to Tessariq runtime behavior such as `status.json` and lifecycle transitions.
- `workspace mode` refers to how Tessariq exposes repository contents to a run, such as `worktree`, `copy+patch`, or `repo-rw`.
- `evidence artifact` refers to a durable file emitted under `<repo>/.tessariq/runs/<run_id>/`.
- `agent` refers to the selected coding tool Tessariq invokes, such as `claude-code` or `opencode`.
- `runtime` refers to the container execution environment for a run.
- `runtime image` refers to the Docker image used to provide that runtime.

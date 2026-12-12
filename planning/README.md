# Planning Scope

`planning/tasks/` is usually milestone-scoped tracked work, but it is not restricted to milestone delivery only.

Current default scope:

- active milestone: `v0.1.0`
- active spec: `specs/tessariq-v0.1.0.md`

Exceptions:

- bug fixes may be tracked outside the current milestone when they need immediate repair
- small nice-to-have tasks may be tracked when they are intentionally accepted outside the current milestone theme

Rules:

- `planning/STATE.md` declares the current default milestone/spec scope
- milestone-scoped tasks must match that declared scope
- exception tasks must still declare a correct `spec_ref` and should only diverge from the default scope intentionally
- every task `spec_ref` must point to a live heading in the referenced spec

Use Taskrail's spec workflow when the default milestone changes; never hand-edit managed `planning/STATE.md` state.

## Factory pilot backlog

The [approved plan](../docs/workflow/factory-pilot-plan.md) sequences the ten existing tasks and the [17 new task drafts](drafts/factory-pilot.json). F01–F17 are stable planning labels, not allocated Taskrail IDs. The draft targets the future `specs/v0.2.0.md` using headings from the [pilot contract](../specs/factory-pilot.md). It intentionally stays outside `planning/tasks/` while v0.1.0 is active.

| Work | When to proceed |
| --- | --- |
| [F01–F06: recovery](../docs/workflow/factory-pilot-plan.md#stage-1-recover-a-candidate-without-a-workspace) | Begin with the one-day wrapper baseline. Resolve T-102 and T-122 before F02, then T-104 and T-101 before F04. Stop if recovery offers no advantage. |
| [F07–F14: containment and handoff](../docs/workflow/factory-pilot-plan.md#stage-2-prove-containment-before-the-taskrail-pilot) | Require a positive F06 decision. F07 must prove sandbox reuse before F08. F12 must pass before the adapter trial. F14 requires explicit task access. |
| [F15–F17: comparison and release audit](../docs/workflow/factory-pilot-plan.md#stage-3-decide-whether-to-continue) | Require a successful F14 handoff. Only an F15 win permits F16, which also needs T-105 and T-125. Require T-106 for image-tag changes. F17 does not authorize publication. |

To read a task without importing it, for example F01:

```sh
jq -r '.tasks[] | select(.key == "f01") | .title, .body' planning/drafts/factory-pilot.json
```

### Before creating live tasks

1. Follow the [migration order](../docs/workflow/factory-pilot-plan.md#reconcile-the-ten-existing-open-tasks). After T-123, separately approved activation and T-124, confirm every draft anchor against `taskrail spec show v0.2.0 --anchors --json`. Reconcile any changed paths, open dependencies and covered areas before allocating IDs.
2. Keep automation paused. Create only the next cleared group of tasks through Taskrail. Resolve earlier draft keys to the actual IDs returned by the CLI. Do not import the entire file into the live queue: dependency completion cannot express whether an experiment succeeded.
3. **Taskrail v0.4.0 scaffolds tasks but omits the draft `body` on import.** Populate each generated Description and Acceptance section from the matching JSON body. Preserve generated metadata and verification sections. Check titles, priorities, dependencies, references and complete acceptance text against the draft. Inspect partial writes before retrying to avoid duplicate IDs.
4. Run `taskrail validate`, `taskrail coverage --json` and `taskrail next --json`. Stop on a placeholder description, missing acceptance, unresolved reference or unexpected eligible task. Treat the stage limits, documentation and manual verification rules in the plan as part of every task.

# Codex App-Server Migration Plan

## Goal

Upgrade `rhcode`'s Codex integration from a single-backend `codex exec --json`
runtime to a dual-backend design:

- `exec_json` backend: current behavior, preserved for compatibility
- `app_server` backend: long-lived Codex app-server transport, inspired by
  `cc-connect`

The migration must preserve the current `rhcode` control plane:

- session manager remains the lifecycle owner
- IM / Web APIs remain stable
- approvals / console events / scheduler keep using the current runtime event
  model

## Why

The current `exec_json` runtime is simple and structured, but it launches a new
Codex subprocess for each turn. In practice this causes weaker execution
continuity than native Codex usage:

- more re-entry overhead between turns
- weaker long-running execution behavior
- more chances for interruption in multi-step tasks

`cc-connect`, `CodexMonitor`, and `Remodex` all point to a more capable
direction: long-lived Codex app-server sessions with structured notifications.

## Non-Goals

- Replacing the primary runtime protocol with PTY text parsing
- Reworking IM / Web UX in the same change
- Solving Web terminal rendering in the same phase

## Architecture

### Current

`internal/runtime/codex/session.go` combines:

- public `runtime.Session` facade
- `codex exec --json` lifecycle
- event parsing
- resume handling

### Target

Split Codex runtime into:

- `internal/runtime/codex/backend.go`
  - internal backend interface
- `internal/runtime/codex/session.go`
  - thin facade implementing `runtime.Session`
- `internal/runtime/codex/exec_backend.go`
  - existing `codex exec --json` behavior
- `internal/runtime/codex/appserver_backend.go`
  - new app-server backend

The public `runtime.Session` contract should remain unchanged.

## Phase Plan

### Phase 1

Create the backend abstraction and move the current `exec_json` logic behind it.

Deliverables:

- `codexBackend` interface
- facade `Session`
- `exec_backend.go`
- tests migrated with behavior unchanged

### Phase 2

Implement app-server MVP.

Deliverables:

- start `codex app-server`
- `initialize`
- `thread/start`
- `thread/resume`
- `turn/start`
- notification parsing for:
  - `turn/started`
  - `item/started`
  - `item/completed`
  - `turn/completed`
  - `error`

### Phase 3

Close functional gaps for production use.

Deliverables:

- interrupt support
- timeout / error recovery
- usage + context telemetry
- resume fallback
- approval integration if protocol supports it

### Phase 4

Expose backend choice and observability.

Deliverables:

- config support
- API surface for backend metadata
- Web session detail diagnostics
- structured console metadata for backend/resume/fallback

### Phase 5

Gray rollout and default strategy.

Deliverables:

- workspace-level rollout
- comparison metrics
- rollback path
- docs

## Current Status

As of the latest implementation:

- Phase 1 completed: dual-backend abstraction landed
- Phase 2 completed: app-server MVP landed
- Phase 3 partially completed:
  - interrupt support landed
  - explicit approval server-request bridging landed for:
    - `item/commandExecution/requestApproval`
    - `item/fileChange/requestApproval`
    - `item/permissions/requestApproval`
  - thread token/context metadata capture landed
  - resume fallback is implemented at the transport level:
    - if `thread/resume` fails, backend falls back to `thread/start`
  - still missing from the original Phase 3 target:
    - richer timeout / reconnect recovery strategy
    - rate-limit snapshots beyond context metadata
    - console surfacing for `item/autoApprovalReview/*`
    - broader app-server request handling such as MCP elicitation / user-input requests
- Phase 4 partially completed:
  - config support landed
  - API session detail now exposes runtime diagnostics
  - Web session detail shows backend / thread / context diagnostics
  - still missing from the original Phase 4 target:
    - broader console metadata for backend / resume / fallback on all relevant runtime events
    - richer observability on list/session summary surfaces
- Phase 5 partially completed:
  - rollback path exists via config switch back to `exec_json`
  - docs/config reference updated
  - still missing from the original Phase 5 target:
    - workspace-level rollout controls
    - built-in comparison metrics collection
    - a measured default-backend decision based on production comparison data

## Remaining Gaps Vs Plan

The remaining items are not blockers for trying `app_server`, but they are still
gaps relative to the original plan:

1. Timeout / recovery is still basic.
   Current behavior relies on request timeout and process-close handling; there is
   no reconnect loop or restart-and-rebind strategy yet.

2. Approval coverage is good for core command/file/permission prompts, but not full.
   Auxiliary approval-related notifications are not yet surfaced into the console,
   and other app-server request types are not yet integrated.

3. Observability is present but still shallow.
   Session detail now exposes backend/thread/context usage, but there is no
   first-class comparison dashboard or rate-limit telemetry surface.

4. Rollout remains global-by-config.
   The backend can be switched per deployment/config, but not yet per workspace
   or via a dedicated rollout policy.

## Recommended Next Steps

If the project continues along this path, the next highest-value items are:

1. Surface `item/autoApprovalReview/*` into durable console events.
2. Add explicit rate-limit / usage API fields beyond raw context metadata.
3. Add workspace-level backend override support if real rollout needs it.
4. Capture comparison metrics before changing the default backend from
   `exec_json` to `app_server`.

## Suggested Config

```toml
[codex]
default_model = ""
full_auto = false
backend = "exec_json"   # exec_json | app_server
app_server_url = "stdio://"
codex_home = ""
```

## Success Criteria

- `exec_json` path remains fully compatible
- `app_server` backend can be enabled per config without touching IM / Web code
- Codex thread resume continuity improves measurably
- runtime event quality does not regress

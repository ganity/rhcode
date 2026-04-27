# Session Console Architecture and Implementation Plan

## Goal

`rhcode` needs a unified, persistent view of every important interaction in a session.
The Web UI may be offline while work continues through IM, so session history must be
durable and replayable. IM should remain a filtered, low-noise view of the current active
session. Web should be the complete view.

This document defines the final direction:

- `Session` is the shared control object.
- `SessionConsoleEvent` is the durable history and realtime stream.
- IM and Web write to the same session, but render different views.
- A real PTY terminal can exist later as a sidecar, not as the main IM data source.

## Non-Goals

- Do not make IM consume raw PTY bytes.
- Do not make the current xterm panel the source of truth.
- Do not require Web to be online to capture session history.
- Do not force background sessions to stream ordinary output into IM.

## Key Principles

1. **ConsoleEvent is the user-visible source of truth.**
   Runtime events, IM input, Web input, and control actions are all projected into one
   durable event stream.

2. **IM is single-active-session scoped.**
   An IM scope can send to and receive ordinary output from one active session at a time.
   Other sessions can run in the background, but only important notifications are pushed.

3. **Web is multi-session and replayable.**
   Web can open any session and replay persisted console events.

4. **Terminal sidecar is optional.**
   If a true PTY terminal is added later, it must be sidecar capability. It should not
   replace structured IM rendering.

## Console Event Model

```go
type ConsoleEvent struct {
    ID        string         `json:"id"`
    SessionID string        `json:"session_id"`
    Seq       int64         `json:"seq"`
    Type      string        `json:"type"`
    Source    string        `json:"source"`
    Role      string        `json:"role,omitempty"`
    Text      string        `json:"text,omitempty"`
    ToolName  string        `json:"tool_name,omitempty"`
    Status    string        `json:"status,omitempty"`
    Metadata  map[string]any `json:"metadata,omitempty"`
    CreatedAt int64          `json:"created_at"`
}
```

Initial event types:

- `user.input`
- `assistant.text`
- `assistant.thinking`
- `tool.use`
- `tool.result`
- `permission.request`
- `permission.resolved`
- `session.control`
- `session.status`
- `session.done`
- `session.error`

Initial sources:

- `im`
- `web`
- `runtime`
- `system`

## Persistence

SQLite table:

```sql
CREATE TABLE IF NOT EXISTS session_console_events (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  type TEXT NOT NULL,
  source TEXT NOT NULL DEFAULT '',
  role TEXT DEFAULT '',
  text TEXT DEFAULT '',
  tool_name TEXT DEFAULT '',
  status TEXT DEFAULT '',
  metadata TEXT DEFAULT '',
  created_at INTEGER NOT NULL,
  UNIQUE(session_id, seq)
);

CREATE INDEX IF NOT EXISTS idx_console_events_session_seq
  ON session_console_events(session_id, seq);

CREATE INDEX IF NOT EXISTS idx_console_events_session_time
  ON session_console_events(session_id, created_at);
```

Large payload rule:

- Store normal content directly.
- Truncate very large tool results before persistence in the first implementation.
- Later, add artifacts for full large outputs.

## API

### List Session Console Events

```http
GET /api/sessions/{id}/console-events?limit=500&after_seq=0
```

Returns:

```json
{
  "events": [
    {
      "session_id": "sess-1",
      "seq": 1,
      "type": "user.input",
      "source": "im",
      "text": "帮我分析这个问题"
    }
  ]
}
```

### Realtime Console Events

```text
GET /ws/session-console/{id}?after_seq=N
```

Behavior:

- Replays persisted events with `seq > after_seq`.
- Streams new events for the session.

## Write Points

### Phase 1

- `SessionManager.forwardRuntimeEvents`
  - runtime events become console events.
- API endpoint and WebSocket expose persisted/realtime console stream.

### Phase 2

- `SendInput` and `SendInputWithAttachments`
  - publish `user.input` with source.
- Feishu and Web pass the source to `SessionManager`.

### Phase 3

- `SetSessionModel`, `SetApprovalMode`, pause/resume/stop
  - publish `session.control` and `session.status`.

### Phase 4

- Web UI adds `ConsolePanel` and switches the session page default view from old terminal to console.
- Old `/ws/session/{id}` stays as legacy compatibility.

### Phase 5

- IM output routing respects single-active-session semantics.
- Background sessions publish full events to Web but only notify IM on approval/error/done summary.

### Phase 6

- Optional true PTY terminal sidecar, borrowing ideas from `tlive`:
  - hub
  - binary WebSocket
  - output replay
  - size/exit control messages

## Task List

### P1: Durable Console Events

- [ ] Add `ConsoleEvent` model.
- [ ] Extend store interface.
- [ ] Add SQLite table and migrations.
- [ ] Implement save/list/next-seq logic.
- [ ] Add manager publish/subscribe console event pipeline.
- [ ] Project runtime events into console events.
- [ ] Add HTTP history endpoint.
- [ ] Add WebSocket console endpoint.
- [ ] Add tests.

### P2: Input Visibility

- [ ] Publish `user.input` from IM input.
- [ ] Publish `user.input` from Web input.
- [ ] Include source metadata.
- [ ] Add tests for IM/Web visibility.

### P3: Control Event Visibility

- [ ] Publish `/model` changes.
- [ ] Publish `/mode` changes.
- [ ] Publish pause/resume/stop.
- [ ] Add tests.

### P4: Web Console

- [ ] Add frontend API hook for console events.
- [ ] Add `ConsolePanel`.
- [ ] Render user/assistant/tool/control events.
- [ ] Keep old `TerminalPanel` behind a legacy/debug tab.

### P5: IM Background Semantics

- [ ] Enforce active-session-only ordinary output.
- [ ] Add background done/error summary notification.
- [ ] Add switch/open-web actions on background cards.

### P6: Terminal Sidecar

- [ ] Add terminal session manager.
- [ ] Add PTY hub and output replay.
- [ ] Add binary WebSocket terminal endpoint.
- [ ] Add Terminal tab for sessions with sidecar terminal.

## Acceptance Criteria

Phase 1 is done when:

- Runtime assistant/tool/done/error events are persisted.
- Web can fetch session console history after being offline.
- WebSocket can replay missed events with `after_seq`.

Phase 2 is done when:

- IM input is visible in Web console history.
- Web input is visible in Web console history.

Phase 5 is done when:

- IM receives ordinary output only from the active session.
- Background sessions produce completion/error summaries without streaming all output.

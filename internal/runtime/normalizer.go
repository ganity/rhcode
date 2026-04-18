package runtime

import "github.com/user/rhcode/internal/core"

// ToCoreEventType maps structured runtime events to existing persisted core event types.
func ToCoreEventType(eventType EventType) core.EventType {
	switch eventType {
	case EventPermissionRequest:
		return core.EventApprovalRequested
	case EventPermissionResolved:
		return core.EventApprovalResolved
	case EventSessionError:
		return core.EventAgentCrashed
	default:
		return core.EventAgentOutput
	}
}

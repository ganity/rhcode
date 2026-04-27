package approval

import (
	"fmt"
	"sync"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/hook"
	"github.com/user/rhcode/internal/store"
)

// Broker manages approval requests and their resolution.
type Broker struct {
	mu       sync.RWMutex
	store    store.Store
	pending  map[string]*core.ApprovalRequest
	pushCh   chan PushEvent
	timeout  time.Duration
	// onResolved is called when an approval is resolved.
	// This signals the Hook handler to unblock and return the decision to the agent.
	onResolved func(sessionID string, idempotencyKey string, approved bool)
}

// PushEvent is sent when an approval needs to be pushed to channels.
type PushEvent struct {
	Approval *core.ApprovalRequest
	Action   string // "created", "resolved"
}

// Config holds broker configuration.
type Config struct {
	Store           store.Store
	ApprovalTimeout time.Duration
	PushChannel     chan PushEvent
	OnResolved      func(sessionID string, idempotencyKey string, approved bool)
}

// NewBroker creates a new approval broker.
func NewBroker(cfg Config) *Broker {
	return &Broker{
		store:      cfg.Store,
		pending:    make(map[string]*core.ApprovalRequest),
		pushCh:     cfg.PushChannel,
		timeout:    cfg.ApprovalTimeout,
		onResolved: cfg.OnResolved,
	}
}

// RequestApproval creates a new approval request from a hook event.
func (b *Broker) RequestApproval(event hook.ApprovalEvent) (*core.ApprovalRequest, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	// Check idempotency - if this approval already exists, return existing
	existing, err := b.store.GetApprovalByIdempotencyKey(event.IdempotencyKey)
	if err != nil {
		return nil, fmt.Errorf("failed to check idempotency: %w", err)
	}
	if existing != nil {
		return existing, nil
	}

	id := generateApprovalID()
	now := time.Now().Unix()
	expiresAt := now + int64(b.timeout.Seconds())

	req := &core.ApprovalRequest{
		ID:             id,
		SessionID:      event.SessionID,
		AgentType:      deriveAgentType(b.store, event.SessionID),
		Tool:           event.Tool,
		Description:    event.Description,
		Severity:       event.Severity,
		Status:         core.ApprovalPending,
		CreatedAt:      now,
		ExpiresAt:      expiresAt,
		IdempotencyKey: event.IdempotencyKey,
	}

	if err := b.store.SaveApproval(req); err != nil {
		return nil, fmt.Errorf("failed to save approval: %w", err)
	}

	b.pending[id] = req

	// Push to channels
	if b.pushCh != nil {
		select {
		case b.pushCh <- PushEvent{Approval: req, Action: "created"}:
		default:
		}
	}

	// Start timeout timer
	go b.watchTimeout(id, expiresAt)

	return req, nil
}

func deriveAgentType(store store.Store, sessionID string) core.AgentType {
	if store == nil || sessionID == "" {
		return core.AgentClaude
	}
	sess, err := store.GetSession(sessionID)
	if err != nil || sess == nil || sess.AgentType == "" {
		return core.AgentClaude
	}
	return sess.AgentType
}

// ResolveApproval processes a user's approval decision.
func (b *Broker) ResolveApproval(id string, approved bool, via string) (*core.ApprovalRequest, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	req, ok := b.pending[id]
	if !ok {
		// Check store
		stored, err := b.store.GetApproval(id)
		if err != nil {
			return nil, fmt.Errorf("approval %s not found: %w", id, err)
		}
		if stored == nil {
			return nil, fmt.Errorf("approval %s not found", id)
		}
		if stored.Status != core.ApprovalPending {
			return stored, nil // Already resolved - idempotent
		}
		req = stored
	}

	if req.Status != core.ApprovalPending {
		return req, nil // Already resolved - idempotent response
	}

	now := time.Now().Unix()
	if approved {
		req.Status = core.ApprovalApproved
	} else {
		req.Status = core.ApprovalRejected
	}
	req.ResolvedAt = &now
	req.ResolvedVia = via

	if err := b.store.SaveApproval(req); err != nil {
		return nil, fmt.Errorf("failed to update approval: %w", err)
	}

	delete(b.pending, id)

	// Notify the hook handler about the resolution so it can unblock the
	// waiting Hook HTTP request and return the decision to the agent.
	if b.onResolved != nil {
		go b.onResolved(req.SessionID, req.IdempotencyKey, approved)
	}

	// Push resolution to channels
	if b.pushCh != nil {
		select {
		case b.pushCh <- PushEvent{Approval: req, Action: "resolved"}:
		default:
		}
	}

	return req, nil
}

// GetPending returns all pending approvals.
func (b *Broker) GetPending() []*core.ApprovalRequest {
	b.mu.RLock()
	defer b.mu.RUnlock()

	result := make([]*core.ApprovalRequest, 0, len(b.pending))
	for _, req := range b.pending {
		result = append(result, req)
	}
	return result
}

// GetApproval retrieves an approval by ID.
func (b *Broker) GetApproval(id string) (*core.ApprovalRequest, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	if req, ok := b.pending[id]; ok {
		return req, nil
	}

	return b.store.GetApproval(id)
}

// ProcessHookEvent is a convenience method that creates an approval from a hook event.
func (b *Broker) ProcessHookEvent(event hook.ApprovalEvent) (*core.ApprovalRequest, error) {
	return b.RequestApproval(event)
}

// watchTimeout handles approval timeout.
func (b *Broker) watchTimeout(id string, expiresAt int64) {
	duration := time.Until(time.Unix(expiresAt, 0))
	if duration <= 0 {
		duration = 0
	}

	time.Sleep(duration)

	b.mu.Lock()
	defer b.mu.Unlock()

	req, ok := b.pending[id]
	if !ok {
		return
	}

	if req.Status != core.ApprovalPending {
		return
	}

	now := time.Now().Unix()
	req.Status = core.ApprovalExpired
	req.ResolvedAt = &now
	req.ResolvedVia = "timeout"

	b.store.SaveApproval(req)
	delete(b.pending, id)

	// Signal the Hook handler that this approval expired (treated as rejection)
	if b.onResolved != nil {
		go b.onResolved(req.SessionID, req.IdempotencyKey, false)
	}

	// Push expiration event
	if b.pushCh != nil {
		select {
		case b.pushCh <- PushEvent{Approval: req, Action: "resolved"}:
		default:
		}
	}
}

// generateApprovalID creates a unique approval ID.
func generateApprovalID() string {
	return fmt.Sprintf("appr-%d", time.Now().UnixNano())
}

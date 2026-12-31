package main

import (
	"slices"
	"sort"
	"sync"
	"time"
)

// pendingApprovals is an in-memory, supervisor-local approval state machine.
// Trusted adapters authenticate callers and pre-filter operations before
// calling Request or Reply.
type pendingApprovals struct {
	mu      sync.Mutex
	timeout time.Duration
	now     func() time.Time
	open    map[pendingApprovalBinding]*pendingApprovalEntry
	closed  map[pendingApprovalBinding]struct{}
}

type pendingApprovalBinding struct {
	Scope     string
	Task      string
	Thread    string
	Turn      string
	Item      string
	RequestID string
}

type pendingApprovalRequest struct {
	Binding            pendingApprovalBinding
	Allowed            []string
	TrustedInteraction bool
	TaskDeadline       time.Time
	RequestedAt        time.Time
}

type pendingApprovalAction string

const (
	approvalApprove pendingApprovalAction = "approve"
	approvalReject  pendingApprovalAction = "reject"
	approvalCancel  pendingApprovalAction = "cancel"
)

type pendingApprovalReply struct {
	Binding    pendingApprovalBinding
	Action     pendingApprovalAction
	Operations []string
	Trusted    bool
}

type pendingApprovalOutcome string

const (
	approvalGranted  pendingApprovalOutcome = "granted"
	approvalRejected pendingApprovalOutcome = "rejected"
)

const (
	approvalReasonNoTrustedInteraction = "no_trusted_interaction"
	approvalReasonForbidden            = "forbidden"
	approvalReasonTimeout              = "timeout"
	approvalReasonTaskDeadline         = "task_deadline"
	approvalReasonRejected             = "rejected"
	approvalReasonCancelled            = "cancelled"
	approvalReasonInterrupted          = "interrupted"
	approvalReasonTaskTerminal         = "task_terminal"
	approvalReasonDisconnected         = "disconnected"
)

type pendingApprovalDecision struct {
	Binding    pendingApprovalBinding
	Outcome    pendingApprovalOutcome
	Operations []string
	Reason     string
}

type pendingApprovalView struct {
	Binding    pendingApprovalBinding
	Operations []string
	Deadline   time.Time
}

type pendingApprovalEntry struct {
	binding        pendingApprovalBinding
	allowed        []string
	deadline       time.Time
	deadlineReason string
}

func newPendingApprovals(timeout time.Duration, now func() time.Time) *pendingApprovals {
	if now == nil {
		now = time.Now
	}
	return &pendingApprovals{
		timeout: timeout,
		now:     now,
		open:    make(map[pendingApprovalBinding]*pendingApprovalEntry),
		closed:  make(map[pendingApprovalBinding]struct{}),
	}
}

func (b pendingApprovalBinding) complete() bool {
	return b.Scope != "" && b.Task != "" && b.Thread != "" && b.Turn != "" && b.Item != "" && b.RequestID != ""
}

func validApprovalOperations(in []string) ([]string, bool) {
	if len(in) == 0 {
		return nil, false
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, op := range in {
		if op == "" {
			return nil, false
		}
		if _, duplicate := seen[op]; duplicate {
			return nil, false
		}
		seen[op] = struct{}{}
		out = append(out, op)
	}
	return out, true
}

func selectedApprovalOperations(allowed, requested []string) ([]string, bool) {
	if len(requested) == 0 || len(requested) > len(allowed) {
		return nil, false
	}
	selected := make(map[string]bool, len(requested))
	for _, op := range requested {
		selected[op] = true
	}
	out := make([]string, 0, len(requested))
	for _, op := range allowed {
		if selected[op] {
			out = append(out, op)
		}
	}
	if len(out) != len(requested) {
		return nil, false
	}
	return out, true
}

// Request queues a request only when the trusted adapter has interactive
// capability and at least one pre-approved operation. Other requests are
// rejected immediately and never appear in List.
func (p *pendingApprovals) Request(req pendingApprovalRequest) (*pendingApprovalDecision, bool) {
	if !req.Binding.complete() {
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.open[req.Binding]; ok {
		return nil, false
	}
	if _, ok := p.closed[req.Binding]; ok {
		return nil, false
	}
	if !req.TrustedInteraction {
		p.closed[req.Binding] = struct{}{}
		return &pendingApprovalDecision{Binding: req.Binding, Outcome: approvalRejected, Reason: approvalReasonNoTrustedInteraction}, false
	}
	allowed, ok := validApprovalOperations(req.Allowed)
	if !ok {
		p.closed[req.Binding] = struct{}{}
		return &pendingApprovalDecision{Binding: req.Binding, Outcome: approvalRejected, Reason: approvalReasonForbidden}, false
	}
	now := p.now()
	started := req.RequestedAt
	if started.IsZero() || started.After(now) {
		started = now
	}
	deadline := started.Add(p.timeout)
	deadlineReason := approvalReasonTimeout
	if req.TaskDeadline.Before(deadline) {
		deadline = req.TaskDeadline
		deadlineReason = approvalReasonTaskDeadline
	}
	if !deadline.After(now) {
		p.closed[req.Binding] = struct{}{}
		return &pendingApprovalDecision{Binding: req.Binding, Outcome: approvalRejected, Reason: deadlineReason}, false
	}
	p.open[req.Binding] = &pendingApprovalEntry{
		binding:        req.Binding,
		allowed:        allowed,
		deadline:       deadline,
		deadlineReason: deadlineReason,
	}
	return nil, true
}

// List returns read-only snapshots of still-pending requests for one scope.
// It never closes entries; expiry decisions are emitted by Expire or Reply.
func (p *pendingApprovals) List(scope string) []pendingApprovalView {
	if scope == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	var out []pendingApprovalView
	for _, entry := range p.open {
		if entry.binding.Scope != scope || !entry.deadline.After(now) {
			continue
		}
		out = append(out, pendingApprovalView{
			Binding:    entry.binding,
			Operations: slices.Clone(entry.allowed),
			Deadline:   entry.deadline,
		})
	}
	sort.Slice(out, func(i, j int) bool { return pendingApprovalBindingLess(out[i].Binding, out[j].Binding) })
	return out
}

// Reply resolves one open request. An in-window valid reply grants only the
// selected subset, rejects, or cancels. A valid-binding reply at or after the
// deadline produces the single expiry rejection instead of granting. Invalid,
// mismatched, repeated, and already-closed replies change nothing.
func (p *pendingApprovals) Reply(reply pendingApprovalReply) (pendingApprovalDecision, bool) {
	if !reply.Trusted || !reply.Binding.complete() {
		return pendingApprovalDecision{}, false
	}
	if reply.Action != approvalApprove && reply.Action != approvalReject && reply.Action != approvalCancel {
		return pendingApprovalDecision{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.open[reply.Binding]
	if !ok {
		return pendingApprovalDecision{}, false
	}
	now := p.now()
	if !now.Before(entry.deadline) {
		p.closeLocked(entry)
		return pendingApprovalDecision{Binding: entry.binding, Outcome: approvalRejected, Reason: entry.deadlineReason}, true
	}
	var selected []string
	if reply.Action == approvalApprove {
		if selected, ok = selectedApprovalOperations(entry.allowed, reply.Operations); !ok {
			return pendingApprovalDecision{}, false
		}
	}
	p.closeLocked(entry)
	switch reply.Action {
	case approvalApprove:
		return pendingApprovalDecision{Binding: entry.binding, Outcome: approvalGranted, Operations: selected}, true
	case approvalReject:
		return pendingApprovalDecision{Binding: entry.binding, Outcome: approvalRejected, Reason: approvalReasonRejected}, true
	default:
		return pendingApprovalDecision{Binding: entry.binding, Outcome: approvalRejected, Reason: approvalReasonCancelled}, true
	}
}

func (p *pendingApprovals) Expire() []pendingApprovalDecision {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	var out []pendingApprovalDecision
	for _, entry := range p.open {
		if !now.Before(entry.deadline) {
			p.closeLocked(entry)
			out = append(out, pendingApprovalDecision{Binding: entry.binding, Outcome: approvalRejected, Reason: entry.deadlineReason})
		}
	}
	sortApprovalDecisions(out)
	return out
}

func (p *pendingApprovals) Interrupt(scope, task, thread, turn string) []pendingApprovalDecision {
	if scope == "" || task == "" || thread == "" || turn == "" {
		return nil
	}
	return p.closeMatching(func(b pendingApprovalBinding) bool {
		return b.Scope == scope && b.Task == task && b.Thread == thread && b.Turn == turn
	}, approvalReasonInterrupted)
}

func (p *pendingApprovals) TaskTerminal(scope, task string) []pendingApprovalDecision {
	if scope == "" || task == "" {
		return nil
	}
	return p.closeMatching(func(b pendingApprovalBinding) bool {
		return b.Scope == scope && b.Task == task
	}, approvalReasonTaskTerminal)
}

// Disconnect closes unconfirmed requests for the disconnected worker. Closed
// bindings remain tombstoned so reconnect cannot replay their replies.
func (p *pendingApprovals) Disconnect(scope, task string) []pendingApprovalDecision {
	if scope == "" || task == "" {
		return nil
	}
	return p.closeMatching(func(b pendingApprovalBinding) bool {
		return b.Scope == scope && b.Task == task
	}, approvalReasonDisconnected)
}

func (p *pendingApprovals) closeMatching(match func(pendingApprovalBinding) bool, reason string) []pendingApprovalDecision {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	var out []pendingApprovalDecision
	for _, entry := range p.open {
		if !match(entry.binding) {
			continue
		}
		p.closeLocked(entry)
		closeReason := reason
		if !now.Before(entry.deadline) {
			closeReason = entry.deadlineReason
		}
		out = append(out, pendingApprovalDecision{Binding: entry.binding, Outcome: approvalRejected, Reason: closeReason})
	}
	sortApprovalDecisions(out)
	return out
}

func (p *pendingApprovals) closeLocked(entry *pendingApprovalEntry) {
	delete(p.open, entry.binding)
	p.closed[entry.binding] = struct{}{}
}

func pendingApprovalBindingLess(a, b pendingApprovalBinding) bool {
	return slices.Compare([]string{a.Scope, a.Task, a.Thread, a.Turn, a.Item, a.RequestID}, []string{b.Scope, b.Task, b.Thread, b.Turn, b.Item, b.RequestID}) < 0
}

func sortApprovalDecisions(in []pendingApprovalDecision) {
	sort.Slice(in, func(i, j int) bool { return pendingApprovalBindingLess(in[i].Binding, in[j].Binding) })
}

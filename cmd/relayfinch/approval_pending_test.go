package main

import (
	"slices"
	"testing"
	"time"
)

func pendingApprovalTestStart() time.Time {
	return time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
}

func pendingApprovalTestClock(start time.Time, timeout time.Duration) (*pendingApprovals, *time.Time) {
	now := start
	return newPendingApprovals(timeout, func() time.Time { return now }), &now
}

func pendingApprovalTestBinding() pendingApprovalBinding {
	return pendingApprovalBinding{
		Scope:     "scope-1",
		Task:      "task-1",
		Thread:    "thread-1",
		Turn:      "turn-1",
		Item:      "item-1",
		RequestID: "request-1",
	}
}

func pendingApprovalTestRequest(binding pendingApprovalBinding, deadline time.Time) pendingApprovalRequest {
	return pendingApprovalRequest{
		Binding:            binding,
		Allowed:            []string{"read", "write", "exec"},
		TrustedInteraction: true,
		TaskDeadline:       deadline,
	}
}

func pendingApprovalDecisionIsZero(decision pendingApprovalDecision) bool {
	return decision.Binding == (pendingApprovalBinding{}) &&
		decision.Outcome == "" &&
		len(decision.Operations) == 0 &&
		decision.Reason == ""
}

func TestPendingApprovalQueueListAndDuplicate(t *testing.T) {
	start := pendingApprovalTestStart()
	state, now := pendingApprovalTestClock(start, 2*time.Minute)
	taskDeadline := start.Add(time.Hour)

	first := pendingApprovalTestBinding()
	request := pendingApprovalTestRequest(first, taskDeadline)
	request.Allowed = []string{"read", "write"}
	decision, queued := state.Request(request)
	if !queued || decision != nil {
		t.Fatalf("Request(first) = (%v, %v), want queued without decision", decision, queued)
	}
	request.Allowed[0] = "mutated-input"

	views := state.List("scope-1")
	if len(views) != 1 {
		t.Fatalf("List(scope-1) len = %d, want 1", len(views))
	}
	if views[0].Binding != first || !slices.Equal(views[0].Operations, []string{"read", "write"}) {
		t.Fatalf("List view = %+v, want binding %+v with original operations", views[0], first)
	}
	if !views[0].Deadline.Equal(start.Add(2 * time.Minute)) {
		t.Fatalf("deadline = %v, want %v", views[0].Deadline, start.Add(2*time.Minute))
	}
	if got := state.List(""); len(got) != 0 {
		t.Fatalf("List(empty scope) len = %d, want 0", len(got))
	}
	if got := state.List("scope-2"); len(got) != 0 {
		t.Fatalf("List(other scope) len = %d, want 0", len(got))
	}

	views[0].Binding.Scope = "mutated-scope"
	views[0].Operations[0] = "mutated-view"
	again := state.List("scope-1")
	if len(again) != 1 || again[0].Binding != first || !slices.Equal(again[0].Operations, []string{"read", "write"}) {
		t.Fatalf("List after view mutation = %+v, want original entry", again)
	}

	duplicate, duplicateQueued := state.Request(pendingApprovalTestRequest(first, taskDeadline))
	if duplicate != nil || duplicateQueued {
		t.Fatalf("duplicate Request = (%v, %v), want ignored", duplicate, duplicateQueued)
	}

	second := first
	second.Task = "task-2"
	second.RequestID = "request-2"
	if decision, queued := state.Request(pendingApprovalTestRequest(second, taskDeadline)); !queued || decision != nil {
		t.Fatalf("Request(second) = (%v, %v), want queued", decision, queued)
	}
	other := first
	other.Scope = "scope-2"
	other.RequestID = "request-3"
	if decision, queued := state.Request(pendingApprovalTestRequest(other, taskDeadline)); !queued || decision != nil {
		t.Fatalf("Request(other) = (%v, %v), want queued", decision, queued)
	}

	*now = start.Add(15 * time.Second)
	views = state.List("scope-1")
	if len(views) != 2 || views[0].Binding != first || views[1].Binding != second {
		t.Fatalf("List(scope-1) = %+v, want first then second", views)
	}
	if !views[0].Deadline.Equal(start.Add(2*time.Minute)) || !views[1].Deadline.Equal(start.Add(2*time.Minute)) {
		t.Fatalf("list deadlines moved after clock advance: %v, %v", views[0].Deadline, views[1].Deadline)
	}

	*now = start.Add(2 * time.Minute)
	if got := state.List("scope-1"); len(got) != 0 {
		t.Fatalf("List(expired scope-1) len = %d, want 0", len(got))
	}
	if got := state.List("scope-2"); len(got) != 0 {
		t.Fatalf("List(expired scope-2) len = %d, want 0", len(got))
	}
	expired := state.Expire()
	if len(expired) != 3 {
		t.Fatalf("Expire len = %d, want 3", len(expired))
	}
	wantBindings := []pendingApprovalBinding{first, second, other}
	for i, want := range wantBindings {
		if expired[i].Binding != want || expired[i].Outcome != approvalRejected || expired[i].Reason != approvalReasonTimeout {
			t.Fatalf("Expire[%d] = %+v, want timeout rejection for %+v", i, expired[i], want)
		}
	}
	if got := state.Expire(); len(got) != 0 {
		t.Fatalf("second Expire len = %d, want 0", len(got))
	}
}

func TestPendingApprovalImmediateRejections(t *testing.T) {
	start := pendingApprovalTestStart()
	taskDeadline := start.Add(time.Hour)

	t.Run("no trusted interaction", func(t *testing.T) {
		state, _ := pendingApprovalTestClock(start, time.Minute)
		binding := pendingApprovalTestBinding()
		request := pendingApprovalTestRequest(binding, taskDeadline)
		request.TrustedInteraction = false
		decision, queued := state.Request(request)
		if queued || decision == nil || decision.Binding != binding ||
			decision.Outcome != approvalRejected || decision.Reason != approvalReasonNoTrustedInteraction {
			t.Fatalf("Request = (%+v, %v), want immediate no-trusted-interaction rejection", decision, queued)
		}
		if got := state.List(binding.Scope); len(got) != 0 {
			t.Fatalf("List len = %d, want 0", len(got))
		}
		if decision, queued := state.Request(pendingApprovalTestRequest(binding, taskDeadline)); decision != nil || queued {
			t.Fatalf("retry after rejection = (%+v, %v), want ignored", decision, queued)
		}
	})

	for _, allowed := range [][]string{nil, {}, {"read", "read"}, {"", "read"}} {
		t.Run("forbidden operations", func(t *testing.T) {
			state, _ := pendingApprovalTestClock(start, time.Minute)
			binding := pendingApprovalTestBinding()
			request := pendingApprovalTestRequest(binding, taskDeadline)
			request.Allowed = allowed
			decision, queued := state.Request(request)
			if queued || decision == nil || decision.Outcome != approvalRejected || decision.Reason != approvalReasonForbidden {
				t.Fatalf("Request(%q) = (%+v, %v), want immediate forbidden rejection", allowed, decision, queued)
			}
			if got := state.List(binding.Scope); len(got) != 0 {
				t.Fatalf("List len = %d, want 0", len(got))
			}
			if decision, queued := state.Request(pendingApprovalTestRequest(binding, taskDeadline)); decision != nil || queued {
				t.Fatalf("retry after forbidden = (%+v, %v), want ignored", decision, queued)
			}
		})
	}

	t.Run("expired task deadline", func(t *testing.T) {
		state, _ := pendingApprovalTestClock(start, time.Minute)
		binding := pendingApprovalTestBinding()
		decision, queued := state.Request(pendingApprovalTestRequest(binding, start))
		if queued || decision == nil || decision.Outcome != approvalRejected || decision.Reason != approvalReasonTaskDeadline {
			t.Fatalf("Request = (%+v, %v), want immediate task-deadline rejection", decision, queued)
		}
		if got := state.List(binding.Scope); len(got) != 0 {
			t.Fatalf("List len = %d, want 0", len(got))
		}
		if decision, queued := state.Request(pendingApprovalTestRequest(binding, taskDeadline)); decision != nil || queued {
			t.Fatalf("retry with later deadline = (%+v, %v), want ignored", decision, queued)
		}
	})

	t.Run("zero timeout", func(t *testing.T) {
		state, _ := pendingApprovalTestClock(start, 0)
		binding := pendingApprovalTestBinding()
		decision, queued := state.Request(pendingApprovalTestRequest(binding, taskDeadline))
		if queued || decision == nil || decision.Outcome != approvalRejected || decision.Reason != approvalReasonTimeout {
			t.Fatalf("Request = (%+v, %v), want immediate timeout rejection", decision, queued)
		}
		if got := state.List(binding.Scope); len(got) != 0 {
			t.Fatalf("List len = %d, want 0", len(got))
		}
	})

	t.Run("incomplete binding", func(t *testing.T) {
		state, _ := pendingApprovalTestClock(start, time.Minute)
		binding := pendingApprovalTestBinding()
		binding.RequestID = ""
		decision, queued := state.Request(pendingApprovalTestRequest(binding, taskDeadline))
		if queued || decision != nil {
			t.Fatalf("Request = (%+v, %v), want ignored without decision", decision, queued)
		}
		if got := state.List(binding.Scope); len(got) != 0 {
			t.Fatalf("List len = %d, want 0", len(got))
		}
	})
}

func TestPendingApprovalApproveSubset(t *testing.T) {
	start := pendingApprovalTestStart()
	state, now := pendingApprovalTestClock(start, time.Minute)
	binding := pendingApprovalTestBinding()
	request := pendingApprovalTestRequest(binding, start.Add(time.Hour))
	if decision, queued := state.Request(request); !queued || decision != nil {
		t.Fatalf("Request = (%+v, %v), want queued", decision, queued)
	}

	base := pendingApprovalReply{
		Binding:    binding,
		Action:     approvalApprove,
		Operations: []string{"read"},
		Trusted:    true,
	}
	untrusted := base
	untrusted.Trusted = false
	if decision, applied := state.Reply(untrusted); applied || !pendingApprovalDecisionIsZero(decision) {
		t.Fatalf("untrusted Reply = (%+v, %v), want ignored", decision, applied)
	}

	mismatches := []struct {
		name   string
		mutate func(*pendingApprovalBinding)
	}{
		{"scope", func(b *pendingApprovalBinding) { b.Scope = "other" }},
		{"task", func(b *pendingApprovalBinding) { b.Task = "other" }},
		{"thread", func(b *pendingApprovalBinding) { b.Thread = "other" }},
		{"turn", func(b *pendingApprovalBinding) { b.Turn = "other" }},
		{"item", func(b *pendingApprovalBinding) { b.Item = "other" }},
		{"request", func(b *pendingApprovalBinding) { b.RequestID = "other" }},
	}
	for _, tc := range mismatches {
		t.Run("mismatch "+tc.name, func(t *testing.T) {
			reply := base
			tc.mutate(&reply.Binding)
			if decision, applied := state.Reply(reply); applied || !pendingApprovalDecisionIsZero(decision) {
				t.Fatalf("mismatched Reply = (%+v, %v), want ignored", decision, applied)
			}
		})
	}

	invalid := []pendingApprovalReply{
		{Binding: binding, Action: approvalApprove, Trusted: true},
		{Binding: binding, Action: approvalApprove, Operations: []string{"admin"}, Trusted: true},
		{Binding: binding, Action: approvalApprove, Operations: []string{"read", "read"}, Trusted: true},
		{Binding: binding, Action: pendingApprovalAction("approve-all"), Operations: []string{"read"}, Trusted: true},
	}
	for _, reply := range invalid {
		if decision, applied := state.Reply(reply); applied || !pendingApprovalDecisionIsZero(decision) {
			t.Fatalf("invalid Reply %+v = (%+v, %v), want ignored", reply, decision, applied)
		}
	}
	if got := state.List(binding.Scope); len(got) != 1 {
		t.Fatalf("List after invalid replies len = %d, want 1", len(got))
	}

	reply := base
	reply.Operations = []string{"exec", "read"}
	decision, applied := state.Reply(reply)
	if !applied || decision.Binding != binding || decision.Outcome != approvalGranted ||
		!slices.Equal(decision.Operations, []string{"read", "exec"}) || decision.Reason != "" {
		t.Fatalf("Reply = (%+v, %v), want granted subset in original order", decision, applied)
	}
	if got := state.List(binding.Scope); len(got) != 0 {
		t.Fatalf("List after approval len = %d, want 0", len(got))
	}

	if decision, applied := state.Reply(reply); applied || !pendingApprovalDecisionIsZero(decision) {
		t.Fatalf("duplicate Reply = (%+v, %v), want ignored", decision, applied)
	}
	expand := base
	expand.Operations = []string{"read", "write", "exec"}
	if decision, applied := state.Reply(expand); applied || !pendingApprovalDecisionIsZero(decision) {
		t.Fatalf("expansion Reply = (%+v, %v), want ignored", decision, applied)
	}
	if decision, queued := state.Request(request); queued || decision != nil {
		t.Fatalf("replayed Request = (%+v, %v), want ignored", decision, queued)
	}

	*now = start.Add(time.Hour)
	if got := state.Expire(); len(got) != 0 {
		t.Fatalf("Expire after approval len = %d, want 0", len(got))
	}
}

func TestPendingApprovalRejectAndCancel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action pendingApprovalAction
		reason string
	}{
		{"reject", approvalReject, approvalReasonRejected},
		{"cancel", approvalCancel, approvalReasonCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := pendingApprovalTestStart()
			state, now := pendingApprovalTestClock(start, time.Minute)
			binding := pendingApprovalTestBinding()
			request := pendingApprovalTestRequest(binding, start.Add(time.Hour))
			if decision, queued := state.Request(request); !queued || decision != nil {
				t.Fatalf("Request = (%+v, %v), want queued", decision, queued)
			}

			reply := pendingApprovalReply{Binding: binding, Action: tc.action, Trusted: false}
			if decision, applied := state.Reply(reply); applied || !pendingApprovalDecisionIsZero(decision) {
				t.Fatalf("untrusted Reply = (%+v, %v), want ignored", decision, applied)
			}
			if got := state.List(binding.Scope); len(got) != 1 {
				t.Fatalf("List after untrusted reply len = %d, want 1", len(got))
			}

			reply.Trusted = true
			decision, applied := state.Reply(reply)
			if !applied || decision.Binding != binding || decision.Outcome != approvalRejected ||
				decision.Reason != tc.reason || len(decision.Operations) != 0 {
				t.Fatalf("Reply = (%+v, %v), want %s rejection", decision, applied, tc.reason)
			}
			if got := state.List(binding.Scope); len(got) != 0 {
				t.Fatalf("List after %s len = %d, want 0", tc.name, len(got))
			}
			if decision, applied := state.Reply(reply); applied || !pendingApprovalDecisionIsZero(decision) {
				t.Fatalf("duplicate Reply = (%+v, %v), want ignored", decision, applied)
			}
			if decision, queued := state.Request(request); queued || decision != nil {
				t.Fatalf("replayed Request = (%+v, %v), want ignored", decision, queued)
			}
			*now = start.Add(time.Hour)
			if got := state.Expire(); len(got) != 0 {
				t.Fatalf("Expire after %s len = %d, want 0", tc.name, len(got))
			}
		})
	}
}

func TestPendingApprovalDeadlines(t *testing.T) {
	t.Run("request timeout earlier than task deadline", func(t *testing.T) {
		start := pendingApprovalTestStart()
		state, now := pendingApprovalTestClock(start, 90*time.Second)
		binding := pendingApprovalTestBinding()
		if decision, queued := state.Request(pendingApprovalTestRequest(binding, start.Add(10*time.Minute))); !queued || decision != nil {
			t.Fatalf("Request = (%+v, %v), want queued", decision, queued)
		}
		views := state.List(binding.Scope)
		if len(views) != 1 || !views[0].Deadline.Equal(start.Add(90*time.Second)) {
			t.Fatalf("initial List = %+v, want deadline %v", views, start.Add(90*time.Second))
		}

		*now = start.Add(30 * time.Second)
		views = state.List(binding.Scope)
		if len(views) != 1 || !views[0].Deadline.Equal(start.Add(90*time.Second)) {
			t.Fatalf("advanced List = %+v, want unchanged deadline", views)
		}
		*now = start.Add(89 * time.Second)
		if got := state.Expire(); len(got) != 0 {
			t.Fatalf("early Expire len = %d, want 0", len(got))
		}

		*now = start.Add(90 * time.Second)
		if got := state.List(binding.Scope); len(got) != 0 {
			t.Fatalf("List at deadline len = %d, want 0", len(got))
		}
		expired := state.Expire()
		if len(expired) != 1 || expired[0].Binding != binding || expired[0].Outcome != approvalRejected ||
			expired[0].Reason != approvalReasonTimeout || len(expired[0].Operations) != 0 {
			t.Fatalf("Expire at deadline = %+v, want one timeout rejection", expired)
		}
		if got := state.Expire(); len(got) != 0 {
			t.Fatalf("second Expire len = %d, want 0", len(got))
		}
		reply := pendingApprovalReply{Binding: binding, Action: approvalApprove, Operations: []string{"read"}, Trusted: true}
		if decision, applied := state.Reply(reply); applied || !pendingApprovalDecisionIsZero(decision) {
			t.Fatalf("late Reply = (%+v, %v), want ignored", decision, applied)
		}
	})

	t.Run("task deadline earlier than request timeout", func(t *testing.T) {
		start := pendingApprovalTestStart()
		state, now := pendingApprovalTestClock(start, 10*time.Minute)
		binding := pendingApprovalTestBinding()
		if decision, queued := state.Request(pendingApprovalTestRequest(binding, start.Add(30*time.Second))); !queued || decision != nil {
			t.Fatalf("Request = (%+v, %v), want queued", decision, queued)
		}
		views := state.List(binding.Scope)
		if len(views) != 1 || !views[0].Deadline.Equal(start.Add(30*time.Second)) {
			t.Fatalf("List = %+v, want task deadline %v", views, start.Add(30*time.Second))
		}
		*now = start.Add(30 * time.Second)
		expired := state.Expire()
		if len(expired) != 1 || expired[0].Binding != binding || expired[0].Outcome != approvalRejected ||
			expired[0].Reason != approvalReasonTaskDeadline {
			t.Fatalf("Expire = %+v, want one task-deadline rejection", expired)
		}
		if got := state.Expire(); len(got) != 0 {
			t.Fatalf("second Expire len = %d, want 0", len(got))
		}
	})

	t.Run("late approval becomes one expiry rejection", func(t *testing.T) {
		start := pendingApprovalTestStart()
		state, now := pendingApprovalTestClock(start, time.Minute)
		binding := pendingApprovalTestBinding()
		if decision, queued := state.Request(pendingApprovalTestRequest(binding, start.Add(time.Hour))); !queued || decision != nil {
			t.Fatalf("Request = (%+v, %v), want queued", decision, queued)
		}
		*now = start.Add(time.Minute)
		reply := pendingApprovalReply{Binding: binding, Action: approvalApprove, Operations: []string{"read"}, Trusted: true}
		decision, applied := state.Reply(reply)
		if !applied || decision.Binding != binding || decision.Outcome != approvalRejected ||
			decision.Reason != approvalReasonTimeout || len(decision.Operations) != 0 {
			t.Fatalf("late Reply = (%+v, %v), want timeout rejection", decision, applied)
		}
		if got := state.Expire(); len(got) != 0 {
			t.Fatalf("Expire after late Reply len = %d, want 0", len(got))
		}
		if decision, applied := state.Reply(reply); applied || !pendingApprovalDecisionIsZero(decision) {
			t.Fatalf("duplicate late Reply = (%+v, %v), want ignored", decision, applied)
		}
	})
}

func TestPendingApprovalClosures(t *testing.T) {
	start := pendingApprovalTestStart()
	state, now := pendingApprovalTestClock(start, time.Minute)
	taskDeadline := start.Add(time.Hour)

	a := pendingApprovalTestBinding()
	b := a
	b.Turn = "turn-2"
	b.Item = "item-2"
	b.RequestID = "request-2"
	c := a
	c.Task = "task-2"
	c.Thread = "thread-2"
	c.Item = "item-3"
	c.RequestID = "request-3"
	d := a
	d.Scope = "scope-2"
	d.RequestID = "request-4"
	for _, binding := range []pendingApprovalBinding{a, b, c, d} {
		if decision, queued := state.Request(pendingApprovalTestRequest(binding, taskDeadline)); !queued || decision != nil {
			t.Fatalf("Request(%+v) = (%+v, %v), want queued", binding, decision, queued)
		}
	}

	if got := state.Interrupt("scope-1", "task-1", "thread-1", ""); len(got) != 0 {
		t.Fatalf("Interrupt with empty turn = %+v, want none", got)
	}
	if got := state.TaskTerminal("", "task-1"); len(got) != 0 {
		t.Fatalf("TaskTerminal with empty scope = %+v, want none", got)
	}
	if got := state.Disconnect("scope-1", ""); len(got) != 0 {
		t.Fatalf("Disconnect with empty task = %+v, want none", got)
	}
	if len(state.List("scope-1")) != 3 || len(state.List("scope-2")) != 1 {
		t.Fatalf("pending counts changed after empty filters: scope-1=%d scope-2=%d", len(state.List("scope-1")), len(state.List("scope-2")))
	}

	interrupted := state.Interrupt("scope-1", "task-1", "thread-1", "turn-1")
	if len(interrupted) != 1 || interrupted[0].Binding != a || interrupted[0].Outcome != approvalRejected ||
		interrupted[0].Reason != approvalReasonInterrupted {
		t.Fatalf("Interrupt = %+v, want interrupted rejection for %+v", interrupted, a)
	}
	if got := state.Interrupt("scope-1", "task-1", "thread-1", "turn-1"); len(got) != 0 {
		t.Fatalf("second Interrupt = %+v, want none", got)
	}

	terminal := state.TaskTerminal("scope-1", "task-1")
	if len(terminal) != 1 || terminal[0].Binding != b || terminal[0].Outcome != approvalRejected ||
		terminal[0].Reason != approvalReasonTaskTerminal {
		t.Fatalf("TaskTerminal = %+v, want task-terminal rejection for %+v", terminal, b)
	}
	if got := state.List("scope-1"); len(got) != 1 || got[0].Binding != c {
		t.Fatalf("List after TaskTerminal = %+v, want only %+v", got, c)
	}

	disconnected := state.Disconnect("scope-1", "task-2")
	if len(disconnected) != 1 || disconnected[0].Binding != c || disconnected[0].Outcome != approvalRejected ||
		disconnected[0].Reason != approvalReasonDisconnected {
		t.Fatalf("Disconnect = %+v, want disconnected rejection for %+v", disconnected, c)
	}
	if len(state.List("scope-1")) != 0 || len(state.List("scope-2")) != 1 {
		t.Fatalf("pending counts after disconnect: scope-1=%d scope-2=%d", len(state.List("scope-1")), len(state.List("scope-2")))
	}

	for _, closed := range []pendingApprovalBinding{a, b, c} {
		reply := pendingApprovalReply{Binding: closed, Action: approvalApprove, Operations: []string{"read"}, Trusted: true}
		if decision, applied := state.Reply(reply); applied || !pendingApprovalDecisionIsZero(decision) {
			t.Fatalf("Reply to closed %+v = (%+v, %v), want ignored", closed, decision, applied)
		}
		if decision, queued := state.Request(pendingApprovalTestRequest(closed, taskDeadline)); queued || decision != nil {
			t.Fatalf("replayed Request %+v = (%+v, %v), want ignored", closed, decision, queued)
		}
	}

	fresh := c
	fresh.RequestID = "request-new"
	if decision, queued := state.Request(pendingApprovalTestRequest(fresh, taskDeadline)); !queued || decision != nil {
		t.Fatalf("fresh Request = (%+v, %v), want queued after reconnect", decision, queued)
	}
	reply := pendingApprovalReply{Binding: fresh, Action: approvalApprove, Operations: []string{"write"}, Trusted: true}
	if decision, applied := state.Reply(reply); !applied || decision.Binding != fresh || decision.Outcome != approvalGranted ||
		!slices.Equal(decision.Operations, []string{"write"}) {
		t.Fatalf("fresh Reply = (%+v, %v), want granted write", decision, applied)
	}

	*now = start.Add(time.Minute)
	expired := state.Expire()
	if len(expired) != 1 || expired[0].Binding != d || expired[0].Outcome != approvalRejected ||
		expired[0].Reason != approvalReasonTimeout {
		t.Fatalf("Expire = %+v, want timeout rejection for %+v", expired, d)
	}
}

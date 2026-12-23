package main

import "time"

// Only aggregates are persisted. A restored task has no monotonic clock or
// active item set, so resuming it cannot extend the original observation.
type phaseTiming struct {
	ObservedMS     int64  `json:"observed_ms"`
	StartupMS      int64  `json:"startup_ms"`
	SendMS         int64  `json:"send_ms"`
	ToolMS         int64  `json:"tool_ms"`
	ReasoningMS    int64  `json:"reasoning_ms"`
	UnattributedMS int64  `json:"unattributed_ms"`
	LongestGapMS   int64  `json:"longest_gap_ms"`
	GapStartMS     int64  `json:"gap_start_ms"`
	GapPhase       string `json:"gap_phase,omitempty"`
	Complete       bool   `json:"complete"`

	origin time.Time
	stage  string
	active map[string]string
	tools  int
}

func newPhaseTiming(at time.Time) *phaseTiming {
	return &phaseTiming{origin: at, stage: "startup", active: make(map[string]string)}
}

func (p *phaseTiming) phase() string {
	if p.tools > 0 {
		return "tool"
	}
	if len(p.active) > 0 {
		return "reasoning"
	}
	return p.stage
}

// Charge each interval exactly once. Rounding absolute offsets instead of
// individual intervals keeps sub-millisecond transitions from losing time.
func (p *phaseTiming) advance(at time.Time) {
	offset := at.Sub(p.origin).Milliseconds()
	delta := offset - p.ObservedMS
	phase := p.phase()
	if delta > p.LongestGapMS {
		p.LongestGapMS, p.GapStartMS, p.GapPhase = delta, p.ObservedMS, phase
	}
	switch phase {
	case "startup":
		p.StartupMS += delta
	case "send":
		p.SendMS += delta
	case "tool":
		p.ToolMS += delta
	case "reasoning":
		p.ReasoningMS += delta
	default:
		p.UnattributedMS += delta
	}
	p.ObservedMS = offset
}

func (p *phaseTiming) stop() {
	p.origin = time.Time{}
	p.active = nil
}

func (p *phaseTiming) observe(at time.Time, event, kind, id string) {
	if p == nil || p.origin.IsZero() {
		return
	}
	if at.Sub(p.origin) < time.Duration(p.ObservedMS)*time.Millisecond {
		p.stop()
		return
	}
	switch event {
	case "send":
		if p.stage == "startup" {
			p.advance(at)
			p.stage = "send"
			return
		}
	case "ack":
		if p.stage == "send" {
			p.advance(at)
			p.stage = "unattributed"
			return
		}
	case "finish":
		if p.stage == "unattributed" && len(p.active) == 0 {
			p.advance(at)
			p.Complete = true
		}
	case "start", "end":
		if p.stage != "unattributed" {
			break
		}
		switch kind {
		case "commandExecution", "fileChange", "mcpToolCall", "reasoning":
			// IDs are transient. Stop at a broken pair rather than charging
			// the remaining turn to a tool whose end is unknown.
			if id == "" {
				break
			}
			if event == "start" {
				if p.active[id] != "" || len(p.active) >= 256 {
					break
				}
				p.advance(at)
				p.active[id] = kind
				if kind != "reasoning" {
					p.tools++
				}
			} else {
				if p.active[id] != kind {
					break
				}
				p.advance(at)
				delete(p.active, id)
				if kind != "reasoning" {
					p.tools--
				}
			}
			return
		default:
			p.advance(at)
			return
		}
	}
	// Missing, out-of-order or disconnected stream: freeze the known prefix.
	p.stop()
}

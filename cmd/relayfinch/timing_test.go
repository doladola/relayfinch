package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPhaseTimingOverlap(t *testing.T) {
	base := time.Unix(123, 0)
	p := newPhaseTiming(base)
	event := func(ms int, name, kind, id string) {
		p.observe(base.Add(time.Duration(ms)*time.Millisecond), name, kind, id)
	}
	event(10, "send", "", "")
	event(30, "ack", "", "")
	event(40, "start", "reasoning", "private-id")
	event(45, "start", "commandExecution", "private-command")
	event(50, "start", "fileChange", "private-path")
	event(60, "end", "commandExecution", "private-command")
	if strings.Contains(encode(p), "private") || p.Complete {
		t.Fatal("snapshot leaked an active item or claimed completeness")
	}
	event(80, "end", "fileChange", "private-path")
	event(110, "end", "reasoning", "private-id")
	event(320, "start", "agentMessage", "private-text")
	event(330, "end", "agentMessage", "private-text")
	event(340, "finish", "", "")
	if !p.Complete || p.StartupMS != 10 || p.SendMS != 20 || p.ToolMS != 35 ||
		p.ReasoningMS != 35 || p.UnattributedMS != 240 || p.ObservedMS != 340 ||
		p.LongestGapMS != 210 || p.GapStartMS != 110 || p.GapPhase != "unattributed" {
		t.Fatalf("unexpected timing: %s", encode(p))
	}
}

func TestPhaseTimingIncomplete(t *testing.T) {
	base := time.Unix(123, 0)
	for _, c := range []struct{ event, kind, id string }{
		{"disconnect", "", ""},
		{"finish", "", ""},
		{"start", "commandExecution", "a"},
		{"end", "commandExecution", "missing"},
		{"end", "reasoning", "a"},
		{"start", "mcpToolCall", ""},
	} {
		t.Run(c.event+c.kind+c.id, func(t *testing.T) {
			p := newPhaseTiming(base)
			p.observe(base, "send", "", "")
			p.observe(base, "ack", "", "")
			p.observe(base.Add(time.Second), "start", "commandExecution", "a")
			p.observe(base.Add(2*time.Second), c.event, c.kind, c.id)
			p.observe(base.Add(time.Hour), "end", "commandExecution", "a")
			p.observe(base.Add(time.Hour), "finish", "", "")
			if p.Complete || p.ObservedMS != 1000 || p.ToolMS != 0 {
				t.Fatalf("invented a duration after broken stream: %s", encode(p))
			}
		})
	}
}

func TestPhaseTimingRestored(t *testing.T) {
	var old task
	old.Timing.observe(time.Now(), "ack", "", "")
	if strings.Contains(encode(old), "Timing") {
		t.Fatal("legacy task gained timing data")
	}
	base := time.Unix(123, 0)
	p := newPhaseTiming(base)
	p.observe(base.Add(900*time.Microsecond), "send", "", "")
	p.observe(base.Add(1800*time.Microsecond), "ack", "", "")
	if p.SendMS != 1 || p.ObservedMS != 1 {
		t.Fatal("fractional milliseconds lost")
	}
	raw := encode(p)
	var restored phaseTiming
	if err := json.Unmarshal([]byte(raw), &restored); err != nil {
		t.Fatal(err)
	}
	restored.observe(base.Add(time.Hour), "finish", "", "")
	p.observe(base, "finish", "", "")
	if encode(&restored) != raw || encode(p) != raw {
		t.Fatal("history or backward clock extended the observation")
	}
}

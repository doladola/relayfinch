package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func newInsightTask(permission string) (*task, *debugTrace) {
	x := &task{
		ID: "trace-test", Permission: permission, State: "completed",
		Created: time.Now().Unix() - 10, Usage: obj{},
	}
	d := newDebugTrace("full", x.Created)
	d.captureDeclared(permission)
	x.trace = d
	return x, d
}

func buildTestReport(t *testing.T, x *task, d *debugTrace) debugReport {
	t.Helper()
	ensureTimelineSeq(d.Timeline)
	ins := d.Insights
	if ins == nil {
		ins = d.ensureInsights()
	}
	return buildTraceReport(x, d, ins, true)
}

func commandItem(id, command string) obj {
	return obj{
		"type": "commandExecution", "id": id, "command": command,
		"status": "completed", "exitCode": float64(0), "aggregatedOutput": "ok",
	}
}

func TestTraceOutputAccounting(t *testing.T) {
	x, d := newInsightTask("explore")
	truncatedText := "private-output-head\n[output truncated after 100 lines]\nprivate-output-tail"
	first := obj{
		"type": "commandExecution", "id": "cmd-1", "command": "Get-Content private-command-token",
		"status": "completed", "exitCode": float64(0), "durationMs": float64(40),
		"aggregatedOutput": truncatedText, "originalOutputBytes": float64(4500),
		"wrappedOutputBytes": float64(4800), "modelOutputBytes": float64(9999),
		"outputTokens":   float64(1200),
		"commandActions": []any{obj{"type": "read", "path": "private-file-token.go"}},
	}
	x.recordEvidenceWithFileChanges(first, x.Created+2, []byte("salt"), 0, false)
	second := commandItem("cmd-2", "Get-Content another-private-file")
	second["aggregatedOutput"] = "plain output"
	x.recordEvidenceWithFileChanges(second, x.Created+3, []byte("salt"), 0, false)
	missing := commandItem("cmd-3", "private-missing-command")
	delete(missing, "aggregatedOutput")
	x.recordEvidenceWithFileChanges(missing, x.Created+4, []byte("salt"), 0, false)

	report := buildTestReport(t, x, d)
	if report.Output.ToolOutputBytes != int64(len(truncatedText)+len("plain output")) ||
		report.Output.UnknownOutputCommands != 1 ||
		report.Output.ObservedOutputCommands == nil || *report.Output.ObservedOutputCommands != 2 ||
		report.Output.TruncationMarkerDetectedCommands == nil || *report.Output.TruncationMarkerDetectedCommands != 1 ||
		report.Output.TruncationMarkerNotDetectedCommands == nil || *report.Output.TruncationMarkerNotDetectedCommands != 1 ||
		report.Output.TruncationUnknownCommands == nil || *report.Output.TruncationUnknownCommands != 1 ||
		report.Output.TruncatedCommands == nil || *report.Output.TruncatedCommands != 1 ||
		report.Output.ObservableBytesOfTruncatedCommands != int64(len(truncatedText)) {
		t.Fatalf("output totals = %+v", report.Output)
	}
	if report.Output.ObservableToolResultBytes != nil || report.Output.RawToolBytes != nil || report.Output.ModelReceivedBytes != nil ||
		report.Output.WrapperOverheadBytes != nil || report.Output.OutputTokens != nil {
		t.Fatalf("partial metadata must not be summed: %+v", report.Output)
	}
	if len(report.Output.LargestOperations) != 2 {
		t.Fatalf("largest operations = %+v", report.Output.LargestOperations)
	}
	top := report.Output.LargestOperations[0]
	if top.CommandKind != "read" || top.ObservableBytes == nil || *top.ObservableBytes != int64(len(truncatedText)) ||
		top.TruncationMarker != "detected" || top.Truncated == nil || !*top.Truncated ||
		top.ObservableToolResultBytes == nil || *top.ObservableToolResultBytes != 4800 ||
		top.RawToolBytes == nil || *top.RawToolBytes != 4500 ||
		top.ModelReceivedBytes != nil || top.WrapperOverheadBytes != nil ||
		top.OutputTokens == nil || *top.OutputTokens != 1200 || top.EventSeq == 0 {
		t.Fatalf("largest output accounting = %+v", top)
	}
	if report.Output.Sources.ObservableToolResultBytes == "" ||
		report.Output.Sources.ModelReceivedBytes == "" ||
		report.Output.Sources.WrapperOverheadBytes == "" ||
		report.Output.Sources.TruncationMarker == "" {
		t.Fatal("missing output data sources")
	}
	encoded := encode(report) + encode(d)
	for _, secret := range []string{"private-output", "private-command-token", "private-file-token", "Get-Content"} {
		if strings.Contains(encoded, secret) {
			t.Fatalf("trace retained private value %q", secret)
		}
	}
	if !strings.Contains(encode(report), "truncation_marker") {
		t.Fatal("missing truncation accounting")
	}
}

func TestTraceOutputExplicitZeroTruncation(t *testing.T) {
	x, d := newInsightTask("explore")
	item := commandItem("cmd-0", "echo ok")
	item["aggregatedOutput"] = "no marker"
	item["truncated"] = false
	x.recordEvidenceWithFileChanges(item, x.Created+1, []byte("salt"), 0, false)
	report := buildTestReport(t, x, d)
	op := report.Output.LargestOperations[0]
	if op.TruncationMarker != "not_detected" || op.Truncated == nil || *op.Truncated {
		t.Fatalf("explicit non-truncation = %+v", op)
	}
	if report.Output.ObservedOutputCommands == nil || *report.Output.ObservedOutputCommands != 1 {
		t.Fatalf("observed commands = %+v", report.Output)
	}
}

func TestTraceOutputCompleteMetadataAggregates(t *testing.T) {
	x, d := newInsightTask("explore")
	for i, sizes := range [][5]int{{10, 16, 18, 6, 2}, {20, 25, 28, 8, 3}} {
		item := commandItem("meta-"+string(rune('a'+i)), "echo ok")
		item["aggregatedOutput"] = strings.Repeat("x", sizes[0])
		item["originalOutputBytes"] = float64(sizes[0])
		if i == 0 {
			item["toolResultBytes"] = float64(sizes[1])
		} else {
			item["wrappedOutputBytes"] = float64(sizes[1])
		}
		item["modelReceivedBytes"] = float64(sizes[2])
		item["modelOutputBytes"] = float64(99999)
		item["wrapperOverheadBytes"] = float64(sizes[3])
		item["outputTokens"] = float64(sizes[4])
		x.recordEvidenceWithFileChanges(item, x.Created+int64(i+1), []byte("salt"), 0, false)
	}
	report := buildTestReport(t, x, d)
	if report.Output.RawToolBytes == nil || *report.Output.RawToolBytes != 30 ||
		report.Output.ObservableToolResultBytes == nil || *report.Output.ObservableToolResultBytes != 41 ||
		report.Output.ModelReceivedBytes == nil || *report.Output.ModelReceivedBytes != 46 ||
		report.Output.WrapperOverheadBytes == nil || *report.Output.WrapperOverheadBytes != 14 ||
		report.Output.OutputTokens == nil || *report.Output.OutputTokens != 5 {
		t.Fatalf("complete metadata aggregates = %+v", report.Output)
	}
}

func TestTraceFileReadsAndFingerprints(t *testing.T) {
	x, d := newInsightTask("explore")
	salt := []byte("task-salt-one")
	cases := []struct {
		id, command, path string
	}{
		{"r1", "Get-Content src/private-file.go -TotalCount 50", "src/private-file.go"},
		{"r2", "Get-Content src/private-file.go | Select-Object -Skip 50 -First 50", "src/private-file.go"},
		{"r3", "sed -n '25,75p' src/private-file.go", "src/private-file.go"},
		{"r4", "Get-Content src/private-file.go -TotalCount 50", "src/private-file.go"},
		{"r5", "Get-Content src/private-file.go", "src/private-file.go"},
		{"r6", "sed -n '1,10p' docs/other.md", "docs/other.md"},
	}
	for i, tc := range cases {
		item := commandItem(tc.id, tc.command)
		item["commandActions"] = []any{obj{"type": "read", "path": tc.path}}
		x.recordEvidenceWithFileChanges(item, x.Created+int64(i+1), salt, 0, false)
	}
	unparsed := commandItem("r7", "Get-Content")
	x.recordEvidenceWithFileChanges(unparsed, x.Created+7, salt, 0, false)

	report := buildTestReport(t, x, d)
	fr := report.FileReads
	if fr.Status != "collected" || fr.CommandFingerprintRepeated != 1 ||
		fr.ReadCommands == nil || *fr.ReadCommands != 7 ||
		fr.DistinctFiles == nil || *fr.DistinctFiles != 2 ||
		fr.RepeatedFileReads == nil || *fr.RepeatedFileReads != 4 ||
		fr.OverlappingRereads == nil || *fr.OverlappingRereads != 2 ||
		fr.SegmentedReads == nil || *fr.SegmentedReads != 1 ||
		fr.UnknownRangeRereads == nil || *fr.UnknownRangeRereads != 1 ||
		fr.UnparsedReadEvents == nil || *fr.UnparsedReadEvents != 1 {
		t.Fatalf("file reads = %+v", fr)
	}
	if len(fr.Files) != 2 || fr.Files[0].RepeatedReads != 4 ||
		fr.Files[0].OverlappingRereads != 2 || fr.Files[0].SegmentedReads != 1 ||
		fr.Files[0].UnknownRangeReads != 1 || len(fr.Files[0].EventSeqs) != 5 {
		t.Fatalf("files = %+v", fr.Files)
	}
	if len(fr.Unparsed) != 1 || fr.Unparsed[0].Reason != "read_target_unparsed" {
		t.Fatalf("unparsed = %+v", fr.Unparsed)
	}
	firstID := fr.Files[0].FileID
	if len(firstID) != 24 || strings.Contains(firstID, "private") || strings.Contains(encode(report), "src/private-file.go") {
		t.Fatalf("unsafe file id: %q", firstID)
	}

	other := &task{ID: "trace-other", Permission: "explore", State: "completed", Created: time.Now().Unix() - 5}
	otherTrace := newDebugTrace("full", other.Created)
	other.trace = otherTrace
	item := commandItem("other-1", "Get-Content src/private-file.go -TotalCount 50")
	item["commandActions"] = []any{obj{"type": "read", "path": "src/private-file.go"}}
	other.recordEvidenceWithFileChanges(item, other.Created+1, []byte("task-salt-two"), 0, false)
	otherReport := buildTestReport(t, other, otherTrace)
	if otherReport.FileReads.Files[0].FileID == firstID {
		t.Fatal("file identifier correlated across tasks")
	}

	for cmd, want := range map[string][2]int64{
		"Get-Content x -TotalCount 50":                     {1, 50},
		"Get-Content x | Select-Object -Skip 10 -First 20": {11, 30},
		"sed -n '5,9p' x":                                  {5, 9},
		"head -n 12 x":                                     {1, 12},
	} {
		rng, ok := parseCommandReadRange(cmd)
		if !ok || rng.Start != want[0] || rng.End != want[1] {
			t.Fatalf("%q -> %+v (%v), want %v", cmd, rng, ok, want)
		}
	}
	for _, cmd := range []string{"Get-Content x", "tail -n 5 x"} {
		if _, ok := parseCommandReadRange(cmd); ok {
			t.Fatalf("%q should have an unknown range", cmd)
		}
	}
}

func TestTraceReadCommandFallback(t *testing.T) {
	x, d := newInsightTask("explore")
	salt := []byte("fallback-salt")
	first := commandItem("s1", "Get-Content src/file.go -TotalCount 10")
	second := commandItem("s2", "sed -n '5,15p' ./src/file.go")
	x.recordEvidenceWithFileChanges(first, x.Created+1, salt, 0, false)
	x.recordEvidenceWithFileChanges(second, x.Created+2, salt, 0, false)
	report := buildTestReport(t, x, d)
	fr := report.FileReads
	if fr.RepeatedFileReads == nil || *fr.RepeatedFileReads != 1 ||
		fr.OverlappingRereads == nil || *fr.OverlappingRereads != 1 ||
		len(fr.Files) != 1 || fr.Files[0].Reads != 2 || fr.CommandFingerprintRepeated != 0 {
		t.Fatalf("fallback file reads = %+v", fr)
	}
}

func TestTraceFilePathNormalization(t *testing.T) {
	oldWorkspace := workspace
	workspace = "/repo"
	t.Cleanup(func() { workspace = oldWorkspace })
	x, d := newInsightTask("explore")
	salt := []byte("path-salt")
	cases := []struct {
		id, cwd, path string
	}{
		{"p1", "/repo/a", "file.txt"},
		{"p2", "/repo/a", "/repo/a/file.txt"},
		{"p3", "/repo/b", "file.txt"},
		{"p4", "", "/repo/b/sub/../file.txt"},
		{"p5", "/other/a", "file.txt"},
		{"p6", "/other/b", "file.txt"},
	}
	for i, tc := range cases {
		item := commandItem(tc.id, "cat "+tc.path)
		item["cwd"] = tc.cwd
		item["commandActions"] = []any{obj{"type": "read", "path": tc.path}}
		x.recordEvidenceWithFileChanges(item, x.Created+int64(i+1), salt, 0, false)
	}
	report := buildTestReport(t, x, d)
	fr := report.FileReads
	if fr.DistinctFiles == nil || *fr.DistinctFiles != 4 ||
		fr.RepeatedFileReads == nil || *fr.RepeatedFileReads != 2 || len(fr.Files) != 4 {
		t.Fatalf("path normalization counts = %+v", fr)
	}
	if fr.Files[0].Reads != 2 || fr.Files[0].RepeatedReads != 1 ||
		fr.Files[1].Reads != 2 || fr.Files[1].RepeatedReads != 1 ||
		fr.Files[0].FileID == fr.Files[1].FileID ||
		fr.Files[2].Reads != 1 || fr.Files[3].Reads != 1 {
		t.Fatalf("path normalization files = %+v", fr.Files)
	}
}

func TestTraceWrappedReadCommandFallback(t *testing.T) {
	oldWorkspace := workspace
	workspace = "/repo"
	t.Cleanup(func() { workspace = oldWorkspace })
	x, d := newInsightTask("explore")
	salt := []byte("wrapper-salt")
	for i, command := range []string{
		`pwsh.exe -NoProfile -Command "Get-Content src/wrapped.go -TotalCount 10"`,
		`bash -lc "sed -n '5,15p' ./src/wrapped.go"`,
	} {
		item := commandItem("w"+string(rune('1'+i)), command)
		item["cwd"] = "/repo"
		x.recordEvidenceWithFileChanges(item, x.Created+int64(i+1), salt, 0, false)
	}
	report := buildTestReport(t, x, d)
	fr := report.FileReads
	if fr.ReadCommands == nil || *fr.ReadCommands != 2 || fr.DistinctFiles == nil || *fr.DistinctFiles != 1 ||
		fr.RepeatedFileReads == nil || *fr.RepeatedFileReads != 1 ||
		fr.OverlappingRereads == nil || *fr.OverlappingRereads != 1 ||
		fr.UnparsedReadEvents == nil || *fr.UnparsedReadEvents != 0 || len(fr.Files) != 1 ||
		fr.Files[0].Reads != 2 || len(fr.Files[0].Ranges) != 2 {
		t.Fatalf("wrapped reads = %+v", fr)
	}

	complex := commandItem("w3", `bash -lc "cd src && cat wrapped.go"`)
	complex["cwd"] = "/repo"
	x.recordEvidenceWithFileChanges(complex, x.Created+3, salt, 0, false)
	encoded := commandItem("w4", `pwsh.exe -EncodedCommand R2V0LUNvbnRlbnQ=`)
	encoded["cwd"] = "/repo"
	x.recordEvidenceWithFileChanges(encoded, x.Created+4, salt, 0, false)

	report = buildTestReport(t, x, d)
	fr = report.FileReads
	if fr.ReadCommands == nil || *fr.ReadCommands != 3 ||
		fr.UnparsedReadEvents == nil || *fr.UnparsedReadEvents != 1 ||
		len(fr.Files) != 1 || fr.Files[0].Reads != 2 ||
		fr.Files[0].RepeatedReads != 1 {
		t.Fatalf("complex wrapper accounting = %+v", fr)
	}
}

func TestTraceUsageRequestsCompactionAndCache(t *testing.T) {
	x, d := newInsightTask("develop")
	x.Usage = obj{
		"inputTokens": float64(250), "cachedInputTokens": float64(50),
		"outputTokens": float64(30), "totalTokens": float64(280),
	}
	d.observe(obj{"method": "turn/started"}, obj{"turn": obj{"id": "turn-1"}})
	update := func(last, total obj, window float64) {
		payload := obj{"threadId": "thread", "tokenUsage": obj{}}
		usage := payload["tokenUsage"].(obj)
		if last != nil {
			usage["last"] = last
		}
		if total != nil {
			usage["total"] = total
		}
		if window > 0 {
			usage["modelContextWindow"] = window
		}
		usage["secret"] = "private-usage-secret"
		d.observe(obj{"method": "thread/tokenUsage/updated"}, payload)
	}
	update(obj{"inputTokens": 100.0, "cachedInputTokens": 20.0, "outputTokens": 10.0, "totalTokens": 110.0},
		obj{"inputTokens": 100.0, "cachedInputTokens": 20.0, "outputTokens": 10.0, "totalTokens": 110.0}, 996147)
	update(obj{"inputTokens": 100.0, "cachedInputTokens": 20.0, "outputTokens": 10.0, "totalTokens": 110.0},
		obj{"inputTokens": 200.0, "cachedInputTokens": 20.0, "outputTokens": 10.0, "totalTokens": 210.0}, 0)
	update(obj{"inputTokens": 400.0, "cachedInputTokens": 100.0, "outputTokens": 50.0, "totalTokens": 450.0},
		obj{"inputTokens": 500.0, "cachedInputTokens": 120.0, "outputTokens": 60.0, "totalTokens": 560.0}, 0)
	d.observe(obj{"method": "item/completed"}, obj{"item": obj{"type": "contextCompaction", "id": "compact-1"}})
	d.observe(obj{"method": "item/completed"}, obj{"item": obj{"type": "contextCompaction", "id": "compact-1"}})
	update(obj{"inputTokens": 150.0, "cachedInputTokens": 75.0, "outputTokens": 20.0, "totalTokens": 170.0},
		obj{"inputTokens": 500.0, "cachedInputTokens": 120.0, "outputTokens": 60.0, "totalTokens": 560.0}, 0)
	update(obj{"inputTokens": 0.0, "cachedInputTokens": 0.0, "outputTokens": 5.0, "totalTokens": 5.0},
		obj{"inputTokens": 500.0, "cachedInputTokens": 120.0, "outputTokens": 60.0, "totalTokens": 560.0}, 0)
	update(nil, obj{"inputTokens": 700.0, "cachedInputTokens": 150.0, "outputTokens": 80.0, "totalTokens": 780.0}, 0)

	report := buildTestReport(t, x, d)
	u := report.Usage
	if u.Status != "collected" || u.UsageUpdates != 6 || u.DuplicateUsageUpdates == nil ||
		*u.DuplicateUsageUpdates != 1 || u.MissingLastUsageUpdates == nil || *u.MissingLastUsageUpdates != 1 ||
		!u.RequestSamplesInferred || u.VerifiedModelRequests != nil ||
		len(u.RequestSamples) != 4 || u.Compactions != 1 || len(u.CompactionChanges) != 1 {
		t.Fatalf("usage report = %+v", u)
	}
	wantInput := []int64{100, 400, 150, 0}
	wantDelta := []*int64{nil, int64Pointer(300), int64Pointer(-250), int64Pointer(-150)}
	for i, sample := range u.RequestSamples {
		if sample.InputTokens == nil || *sample.InputTokens != wantInput[i] {
			t.Fatalf("sample %d input = %+v", i, sample)
		}
		if wantDelta[i] == nil {
			if sample.InputDeltaFromPrevious != nil {
				t.Fatalf("sample %d unexpected delta = %v", i, *sample.InputDeltaFromPrevious)
			}
		} else if sample.InputDeltaFromPrevious == nil || *sample.InputDeltaFromPrevious != *wantDelta[i] {
			t.Fatalf("sample %d delta = %v, want %d", i, sample.InputDeltaFromPrevious, *wantDelta[i])
		}
	}
	first := u.RequestSamples[0]
	if first.CachedInputTokens == nil || *first.CachedInputTokens != 20 ||
		first.UncachedInputTokens == nil || *first.UncachedInputTokens != 80 ||
		first.CacheHitRate == nil || *first.CacheHitRate != 0.2 ||
		first.TotalTokens == nil || *first.TotalTokens != 110 {
		t.Fatalf("first sample = %+v", first)
	}
	zero := u.RequestSamples[3]
	if zero.CacheHitRate != nil || zero.UncachedInputTokens == nil || *zero.UncachedInputTokens != 0 {
		t.Fatalf("zero-denominator cache sample = %+v", zero)
	}
	change := u.CompactionChanges[0]
	if change.Before == nil || change.Before.InputTokens == nil || *change.Before.InputTokens != 400 ||
		change.After == nil || change.After.InputTokens == nil || *change.After.InputTokens != 150 ||
		change.InputDelta == nil || *change.InputDelta != -250 {
		t.Fatalf("compaction change = %+v", change)
	}
	if u.PeakInputTokens == nil || *u.PeakInputTokens != 400 || u.PeakInputEventSeq == nil ||
		u.LatestThreadTotalSnapshot == nil ||
		u.LatestThreadTotalSnapshot.InputTokens == nil || *u.LatestThreadTotalSnapshot.InputTokens != 700 ||
		*u.LatestThreadTotalSnapshot.TotalTokens != 780 {
		t.Fatalf("peak/latest snapshot = %+v / %+v", u.PeakInputTokens, u.LatestThreadTotalSnapshot)
	}
	if u.TaskDelta == nil || u.TaskDelta.UncachedInputTokens == nil || *u.TaskDelta.UncachedInputTokens != 200 ||
		u.TaskDelta.CacheHitRate == nil || *u.TaskDelta.CacheHitRate != 0.2 ||
		u.CostUSD != nil || u.CostStatus != "not_calculated" {
		t.Fatalf("task delta/cost = %+v", u.TaskDelta)
	}
	if report.Capabilities.RuntimeReported.ModelContextWindow == nil ||
		*report.Capabilities.RuntimeReported.ModelContextWindow != 996147 ||
		strings.Contains(encode(report), "private-usage-secret") {
		t.Fatalf("window or privacy mismatch: %+v", report.Capabilities.RuntimeReported)
	}
}

func TestTraceFirstWriteFailuresAndDuplicates(t *testing.T) {
	x, d := newInsightTask("develop")
	read := commandItem("c-read", "Get-Content README.md")
	read["commandActions"] = []any{obj{"type": "read", "path": "README.md"}}
	x.recordEvidenceWithFileChanges(read, x.Created+1, []byte("salt"), 0, false)

	write := obj{
		"type": "commandExecution", "id": "c-write", "command": "Set-Content private-file.txt private-value",
		"status": "failed", "exitCode": float64(1),
		"aggregatedOutput": "permission denied: private-output",
	}
	x.recordEvidenceWithFileChanges(write, x.Created+2, []byte("salt"), 0, true)

	file := obj{"type": "fileChange", "id": "f-1", "status": "completed", "changes": "private-diff"}
	d.observe(obj{"method": "item/started"}, obj{"item": file})
	x.recordEvidence(file, x.Created+5, []byte("salt"))
	// Duplicate start and completion events must not double count.
	d.observe(obj{"method": "item/started"}, obj{"item": file})
	x.recordEvidence(file, x.Created+6, []byte("salt"))

	d.observe(obj{"id": 7, "method": "item/commandExecution/requestApproval"}, obj{"secret": "private-interaction"})
	d.event("disconnect", nil)
	d.message(`{"journal":[{"phase":"finish","reason":"tool","next":"stop"}]}`)
	x.Reason = "rate_limit"
	x.State = "failed"

	report := buildTestReport(t, x, d)
	if !report.FirstWrite.Attempt.Observed || report.FirstWrite.Attempt.Source != "shell_write" ||
		report.FirstWrite.Attempt.Certainty != "inferred" || report.FirstWrite.Attempt.Verified ||
		report.FirstWrite.Attempt.EventSeq == nil ||
		report.FirstWrite.Attempt.SecondsFromCreated == nil || *report.FirstWrite.Attempt.SecondsFromCreated != 2 {
		t.Fatalf("write attempt = %+v", report.FirstWrite.Attempt)
	}
	if !report.FirstWrite.ObservedChange.Observed || report.FirstWrite.ObservedChange.Source != "native_file_change" ||
		report.FirstWrite.ObservedChange.EventSeq == nil ||
		report.FirstWrite.ObservedChange.SecondsFromCreated == nil || *report.FirstWrite.ObservedChange.SecondsFromCreated != 5 {
		t.Fatalf("observed change = %+v", report.FirstWrite.ObservedChange)
	}
	if report.FirstWrite.VerifiedModification.Status != "unknown" ||
		report.FirstWrite.VerifiedModification.Reason != "no_independent_verification" ||
		report.FirstWrite.VerifiedModification.Verified {
		t.Fatalf("verified modification must remain unknown: %+v", report.FirstWrite.VerifiedModification)
	}
	if report.Commands.BeforeFirstWrite != 2 ||
		report.Commands.BeforeFirstWriteByKind["read"] != 1 ||
		report.Commands.BeforeFirstWriteByKind["write"] != 1 {
		t.Fatalf("before-first-write commands = %+v", report.Commands)
	}
	f := report.Failures
	if f.ToolFailures != 1 || f.ToolPermissionDenied == nil || *f.ToolPermissionDenied != 1 ||
		f.PermissionDenied == nil || *f.PermissionDenied != 2 || f.InteractionDenials != 1 ||
		f.RuntimeDisconnects != 1 || f.ByClass["permission_denied"] != 1 ||
		f.ServiceError.Status != "observed" || f.ServiceError.Category != "service" ||
		f.ServiceError.Reason != "rate_limit" || len(f.Hotspots) != 1 ||
		f.Hotspots[0].Tool != "shell" || f.Hotspots[0].Class != "permission_denied" {
		t.Fatalf("failures = %+v", f)
	}
	if f.WorkerReported.Count != 1 || f.WorkerReported.Verified ||
		report.Collection.DuplicateEvents == nil || *report.Collection.DuplicateEvents != 2 {
		t.Fatalf("worker/duplicates = %+v / %+v", f.WorkerReported, report.Collection)
	}
	if report.Capabilities.Invoked["shell"] != 2 || report.Capabilities.Invoked["native_patch"] != 1 ||
		report.Capabilities.Succeeded["native_patch"] != 1 || report.Capabilities.Succeeded["shell"] != 1 {
		t.Fatalf("capability counts = %+v", report.Capabilities)
	}
	timeline := map[int64]obj{}
	for _, event := range d.Timeline {
		if seq, ok := signedInt(event["seq"]); ok {
			timeline[seq] = event
		}
	}
	if ev := timeline[*report.FirstWrite.Attempt.EventSeq]; ev == nil || ev["event"] != "command" {
		t.Fatalf("attempt event_seq does not resolve in timeline: %v", timeline[0])
	}
	if ev := timeline[*report.FirstWrite.ObservedChange.EventSeq]; ev == nil || ev["event"] != "file_change" {
		t.Fatalf("observed change event_seq does not resolve in timeline: %+v", timeline)
	}
	encoded := encode(report)
	for _, secret := range []string{"private-file", "private-value", "private-output", "private-diff", "private-interaction"} {
		if strings.Contains(encoded, secret) {
			t.Fatalf("report leaked %q", secret)
		}
	}
}

func TestTraceUsageMissingFields(t *testing.T) {
	x, d := newInsightTask("explore")
	d.observe(obj{"method": "thread/tokenUsage/updated"}, obj{
		"tokenUsage": obj{"last": obj{"inputTokens": 10.0}},
	})
	report := buildTestReport(t, x, d)
	if len(report.Usage.RequestSamples) != 1 {
		t.Fatalf("samples = %+v", report.Usage.RequestSamples)
	}
	sample := report.Usage.RequestSamples[0]
	if sample.InputTokens == nil || *sample.InputTokens != 10 ||
		sample.CachedInputTokens != nil || sample.UncachedInputTokens != nil ||
		sample.CacheHitRate != nil || sample.OutputTokens != nil || sample.TotalTokens != nil {
		t.Fatalf("missing fields must stay null: %+v", sample)
	}
	if report.Usage.LatestThreadTotalSnapshot != nil || report.Usage.CostUSD != nil ||
		report.Usage.TaskDelta != nil {
		t.Fatalf("invented usage data: %+v", report.Usage)
	}
}

func TestTraceCapabilitiesAndWindow(t *testing.T) {
	for _, tc := range []struct {
		name, permission string
		nativePatch      bool
	}{
		{"explore", "read-only", false},
		{"develop", "workspace-write", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x, d := newInsightTask(tc.permission)
			d.runtime(obj{
				"sandbox":        obj{"type": "workspaceWrite"},
				"approvalPolicy": "never",
				"tools":          []any{"exec_command", "apply_patch", "secret-tool-token", "sensitive tool name"},
			})
			ok := commandItem("shell-1", "echo ok")
			x.recordEvidenceWithFileChanges(ok, x.Created+1, []byte("salt"), 0, false)
			unknownExit := commandItem("shell-2", "echo maybe")
			delete(unknownExit, "exitCode")
			x.recordEvidence(unknownExit, x.Created+2, []byte("salt"))
			if tc.nativePatch {
				change := obj{"type": "fileChange", "id": "patch-1", "status": "completed"}
				d.observe(obj{"method": "item/started"}, obj{"item": change})
				x.recordEvidence(change, x.Created+3, []byte("salt"))
			}
			d.observe(obj{"method": "thread/tokenUsage/updated"}, obj{
				"tokenUsage": obj{"modelContextWindow": 996147.0, "last": obj{"inputTokens": 10.0}},
			})
			report := buildTestReport(t, x, d)
			declared := report.Capabilities.Declared
			if declared == nil || declared.NativePatch != tc.nativePatch ||
				declared.Shell != "shell_command" || declared.ContextWindow != 1048576 ||
				declared.EffectiveContextPercent != 95 || declared.EffectiveContextTokens != 996147 ||
				declared.TruncationLimitTokens != 10000 {
				t.Fatalf("declared = %+v", declared)
			}
			if tc.nativePatch {
				if declared.NativePatchType == nil || *declared.NativePatchType != "freeform" {
					t.Fatalf("native patch type = %v", declared.NativePatchType)
				}
			} else if declared.NativePatchType != nil {
				t.Fatalf("read-only declared native patch type = %v", *declared.NativePatchType)
			}
			rt := report.Capabilities.RuntimeReported
			if rt.Sandbox == nil || *rt.Sandbox != "workspace-write" || rt.ApprovalPolicy == nil ||
				*rt.ApprovalPolicy != "never" || rt.ProvidedToolsStatus != "reported" ||
				len(rt.ProvidedTools) != 3 || rt.ProvidedTools[0] != "apply_patch" ||
				rt.ProvidedTools[1] != "exec_command" || rt.ProvidedTools[2] != "other" ||
				rt.ModelContextWindow == nil || *rt.ModelContextWindow != 996147 ||
				!strings.Contains(rt.ModelContextWindowSource, "not a server-measured") {
				t.Fatalf("runtime capabilities = %+v", rt)
			}
			if strings.Contains(encode(report), "sensitive tool name") || strings.Contains(encode(report), "secret-tool-token") {
				t.Fatal("unsafe runtime tool name persisted")
			}
			if report.Capabilities.Invoked["shell"] != 2 || report.Capabilities.Completed["shell"] != 2 ||
				report.Capabilities.Succeeded["shell"] != 1 || report.Capabilities.CompletedWithUnknownExit["shell"] != 1 {
				t.Fatalf("shell capability counts = %+v", report.Capabilities)
			}
			if tc.nativePatch {
				if report.Capabilities.Invoked["native_patch"] != 1 ||
					report.Capabilities.Succeeded["native_patch"] != 1 {
					t.Fatalf("native patch counts = %+v", report.Capabilities)
				}
			} else if report.Capabilities.Invoked["native_patch"] != 0 {
				t.Fatalf("read-only native patch invoked = %+v", report.Capabilities)
			}
		})
	}
	// Missing runtime tool metadata must remain unknown, not inferred.
	x, d := newInsightTask("explore")
	d.runtime(obj{"sandbox": "read-only", "approvalPolicy": "never", "modelContextWindow": 1234.0})
	report := buildTestReport(t, x, d)
	if report.Capabilities.RuntimeReported.ProvidedToolsStatus != "unknown" ||
		report.Capabilities.RuntimeReported.ProvidedTools != nil ||
		report.Capabilities.RuntimeReported.ModelContextWindow == nil ||
		*report.Capabilities.RuntimeReported.ModelContextWindow != 1234 {
		t.Fatalf("missing provided tools = %+v", report.Capabilities.RuntimeReported)
	}
}

func TestTraceDeclaredSnapshotNotBackfilled(t *testing.T) {
	x, d := newInsightTask("read-only")
	x.Permission = "workspace-write"
	report := buildTestReport(t, x, d)
	if report.Capabilities.Declared == nil || report.Capabilities.Declared.NativePatch {
		t.Fatalf("declared snapshot = %+v", report.Capabilities.Declared)
	}
	var round debugTrace
	if err := json.Unmarshal([]byte(encode(d)), &round); err != nil {
		t.Fatal(err)
	}
	roundInsights := round.Insights
	round.Insights = nil
	roundReport := buildTraceReport(x, &round, roundInsights, false)
	if roundReport.Capabilities.Declared == nil || roundReport.Capabilities.Declared.NativePatch {
		t.Fatalf("round-tripped declared snapshot = %+v", roundReport.Capabilities.Declared)
	}

	x, d = newInsightTask("workspace-write")
	d.Insights.Declared = nil
	report = buildTestReport(t, x, d)
	if report.Capabilities.Declared != nil {
		t.Fatalf("missing snapshot was backfilled: %+v", report.Capabilities.Declared)
	}
	found := false
	for _, unknown := range report.Unknowns {
		if unknown.Field == "capabilities.declared" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing declared unknown: %+v", report.Unknowns)
	}
}

func TestTraceLegacyAndTraceReport(t *testing.T) {
	x := &task{ID: "legacy-task", Permission: "explore", State: "completed"}
	legacy := &debugTrace{
		Mode: "full", Commands: 2, Before: 1, Failures: 1, RepeatedReads: 1,
		Bytes: 60, Missing: 1, Samples: 1, Peak: int64Pointer(400), Compactions: 1, Disconnects: 1,
		FailureClasses: map[string]int{"permission_denied": 1},
		Timeline: []obj{
			{"event": "usage", "at_ms": float64(10), "inputTokens": int64(400)},
			{"event": "compaction", "at_ms": float64(20)},
			{"event": "command", "at_ms": float64(30), "command_kind": "read", "status": "failed",
				"error_class": "permission_denied", "output_bytes": int64(60), "exit": int64(1)},
			{"event": "file_change", "at_ms": float64(40), "status": "completed"},
		},
	}
	ensureTimelineSeq(legacy.Timeline)
	report := buildTraceReport(x, legacy, nil, false)
	if report.Collection.ReportSource != "legacy_trace" || report.Collection.EventsIncluded ||
		report.FileReads.Status != "unavailable_legacy" || report.FileReads.CommandFingerprintRepeated != 1 ||
		report.Usage.Status != "partial_legacy" || len(report.Usage.RequestSamples) != 1 ||
		report.Usage.RequestSamples[0].InputTokens == nil || *report.Usage.RequestSamples[0].InputTokens != 400 {
		t.Fatalf("legacy report = %+v", report)
	}
	if report.Output.ToolOutputBytes != 60 || report.Output.ObservedOutputCommands == nil ||
		*report.Output.ObservedOutputCommands != 1 || len(report.Output.LargestOperations) != 1 ||
		report.Output.LargestOperations[0].EventSeq != 3 {
		t.Fatalf("legacy output = %+v", report.Output)
	}
	if len(report.Usage.CompactionChanges) != 1 || report.Usage.CompactionChanges[0].Before == nil ||
		report.Usage.CompactionChanges[0].Before.InputTokens == nil ||
		*report.Usage.CompactionChanges[0].Before.InputTokens != 400 ||
		report.Usage.CompactionChanges[0].After != nil {
		t.Fatalf("legacy compaction = %+v", report.Usage.CompactionChanges)
	}
	if report.Capabilities.Invoked["shell"] != 1 || report.Capabilities.Invoked["native_patch"] != 1 ||
		report.Failures.ToolPermissionDenied == nil || *report.Failures.ToolPermissionDenied != 1 ||
		len(report.Failures.Hotspots) != 1 {
		t.Fatalf("legacy capabilities/failures = %+v / %+v", report.Capabilities, report.Failures)
	}
	if report.Capabilities.Declared != nil {
		t.Fatalf("legacy report backfilled declared capabilities: %+v", report.Capabilities.Declared)
	}
	if report.Usage.PeakInputEventSeq == nil || *report.Usage.PeakInputEventSeq != 1 {
		t.Fatalf("legacy peak seq = %v", report.Usage.PeakInputEventSeq)
	}
	for _, u := range report.Unknowns {
		if u.Field == "first_write.verified_modification" && u.Reason == "no_independent_verification" {
			goto foundUnknown
		}
	}
	t.Fatal("legacy report missing verified-modification unknown")
foundUnknown:

	basic := &debugTrace{Mode: "basic", Commands: 1, Before: 1, Bytes: 10, Samples: 1, Peak: int64Pointer(20)}
	basicReport := buildTraceReport(x, basic, nil, false)
	if basicReport.FileReads.Status != "unavailable_legacy" || basicReport.Usage.Status != "unavailable_legacy" ||
		basicReport.Output.LargestOperations != nil || basicReport.Capabilities.Invoked != nil ||
		basicReport.Usage.PeakInputEventSeq != nil {
		t.Fatalf("legacy basic invented data: %+v", basicReport)
	}
	truncatedLegacy := &debugTrace{
		Mode: "full", Samples: 1, Peak: int64Pointer(100), Dropped: 1,
		Timeline: []obj{{"event": "usage", "at_ms": float64(10), "inputTokens": int64(100)}},
	}
	ensureTimelineSeq(truncatedLegacy.Timeline)
	truncatedReport := buildTraceReport(x, truncatedLegacy, nil, false)
	if truncatedReport.Usage.PeakInputTokens == nil || *truncatedReport.Usage.PeakInputTokens != 100 ||
		truncatedReport.Usage.PeakInputEventSeq != nil {
		t.Fatalf("truncated legacy peak seq = %v", truncatedReport.Usage.PeakInputEventSeq)
	}

	timeoutDB(t)
	task, _ := reserveDebug("legacy", "", "", "explore", "fixture", "", false, "", nil, "full", true)
	must(db.Exec("CREATE TABLE IF NOT EXISTS debug_traces(task TEXT PRIMARY KEY, data TEXT NOT NULL)"))
	raw := `{"mode":"full","commands":2,"commands_before_first_write":1,"tool_failures":1,"failure_classes":{"permission_denied":1},"repeated_reads":1,"usage_updates":1,"peak_input_tokens":400,"observed_output_bytes":60,"unknown_output_sizes":1,"compactions":1,"disconnects":1,"timeline":[{"event":"usage","at_ms":10,"inputTokens":400},{"event":"compaction","at_ms":20},{"event":"command","at_ms":30,"command_kind":"read","status":"failed","error_class":"permission_denied","output_bytes":60,"exit":1}]}`
	must(db.Exec("INSERT OR REPLACE INTO debug_traces(task,data) VALUES(?,?)", task.ID, raw))
	summary := unpack(encode(traceReport(db, task.ID, false)))
	if strings.Contains(encode(summary), "timeline") {
		t.Fatal("summary included legacy timeline")
	}
	if sub(summary, "report") == nil {
		t.Fatal("missing report")
	}
	exported := unpack(encode(traceReport(db, task.ID, true)))
	timeline, _ := sub(exported, "observations")["timeline"].([]any)
	if len(timeline) != 3 {
		t.Fatalf("legacy export timeline = %#v", sub(sub(exported, "observations"), "timeline"))
	}
	if timeline[0].(obj)["seq"] == nil {
		t.Fatal("legacy export missing derived event seq")
	}
}

func TestTraceBasicAggregateOnly(t *testing.T) {
	timeoutDB(t)
	x, _ := reserveDebug("basic", "", "", "explore", "fixture", "", false, "", nil, "basic", false)
	d := newDebugTrace("basic", x.Created)
	x.trace = d
	d.observe(obj{"method": "thread/tokenUsage/updated"}, obj{"tokenUsage": obj{"last": obj{"inputTokens": float64(123)}}})
	d.observe(obj{"method": "item/completed"}, obj{"item": obj{"type": "contextCompaction"}})
	d.event("disconnect", nil)
	it := commandItem("read", "Get-Content fixture.go -TotalCount 10")
	it["status"] = "failed"
	x.recordEvidenceWithFileChanges(it, x.Created+2, []byte("test"), 1, true)
	i := d.Insights
	if len(i.FileReads.Files)+len(i.Usage.RequestSamples)+len(i.Usage.CompactionChanges)+len(i.Output.LargestOperations)+len(i.Failures.Groups) != 0 {
		t.Fatal("basic collected event details")
	}
	x.flushTrace()
	x.save(false)
	var stored string
	check(db.QueryRow("SELECT data FROM debug_traces WHERE task=?", x.ID).Scan(&stored))
	for _, key := range []string{"timeline", "event_seq", "file_id", "request_samples", "compaction_changes", "largest_operations", "command_fingerprint"} {
		if strings.Contains(stored, key) {
			t.Fatalf("basic stored %s", key)
		}
	}
	for _, export := range []bool{false, true} {
		result := traceReport(db, x.ID, export)
		r := result["report"].(debugReport)
		if r.Usage.PeakInputTokens == nil || *r.Usage.PeakInputTokens != 123 || r.Commands.Total != 1 || r.Usage.Status != "aggregate_only_basic" || r.FileReads.Status != "not_collected_basic" || !r.FirstWrite.ObservedChange.Observed {
			t.Fatal("missing basic summary")
		}
		if r.Collection.EventsIncluded || r.Collection.EventsRecorded != 0 || r.FirstWrite.ObservedChange.EventSeq != nil || r.Usage.PeakInputEventSeq != nil || len(r.Usage.RequestSamples)+len(r.Usage.CompactionChanges)+len(r.FileReads.Files)+len(r.Output.LargestOperations)+len(r.Failures.Hotspots)+len(r.Failures.RuntimeDisconnectEventSeqs) != 0 {
			t.Fatal("basic disclosed details")
		}
	}
}

func TestTraceBoundsAndPrivacy(t *testing.T) {
	x, d := newInsightTask("explore")
	for i := 0; i < 300; i++ {
		d.observe(obj{"method": "thread/tokenUsage/updated"}, obj{
			"tokenUsage": obj{"last": obj{"inputTokens": float64(i + 1), "outputTokens": 1.0}},
		})
	}
	report := buildTestReport(t, x, d)
	if len(report.Usage.RequestSamples) != maxUsageSamples ||
		report.Usage.DroppedRequestSamples == nil || *report.Usage.DroppedRequestSamples != 300-maxUsageSamples ||
		report.Usage.PeakInputTokens == nil || *report.Usage.PeakInputTokens != 300 ||
		report.Usage.PeakInputEventSeq == nil || *report.Usage.PeakInputEventSeq != 300 {
		t.Fatalf("usage bounds = %+v", report.Usage)
	}
	for _, event := range d.Timeline {
		if seq, ok := signedInt(event["seq"]); ok && seq == *report.Usage.PeakInputEventSeq &&
			(event["inputTokens"] != int64(300)) {
			t.Fatalf("peak seq does not point to the true peak: %+v", event)
		}
	}

	for i := 0; i < 12; i++ {
		item := commandItem("bounded-"+string(rune('a'+i)), "echo ok")
		item["aggregatedOutput"] = strings.Repeat("x", i+1)
		x.recordEvidenceWithFileChanges(item, x.Created+int64(i+1), []byte("salt"), 0, false)
	}
	report = buildTestReport(t, x, d)
	if len(report.Output.LargestOperations) != maxOutputOperations ||
		report.Output.LargestOperations[0].ObservableBytes == nil ||
		*report.Output.LargestOperations[0].ObservableBytes != 12 {
		t.Fatalf("output bounds = %+v", report.Output.LargestOperations)
	}
	for i := 0; i < maxTrackedFiles+5; i++ {
		item := commandItem("file-"+string(rune('A'+i%26))+string(rune('0'+i/26)), "Get-Content bounded")
		item["commandActions"] = []any{obj{"type": "read", "path": "bounded/private-" + string(rune('A'+i%26)) + "-" + string(rune('0'+i/26)) + ".txt"}}
		x.recordEvidenceWithFileChanges(item, x.Created+int64(i+1), []byte("salt"), 0, false)
	}
	report = buildTestReport(t, x, d)
	if len(report.FileReads.Files) != maxTrackedFiles || report.FileReads.DroppedFiles == nil ||
		*report.FileReads.DroppedFiles != 5 {
		t.Fatalf("file bounds = %d dropped=%v", len(report.FileReads.Files), report.FileReads.DroppedFiles)
	}
	if strings.Contains(encode(report), "bounded/private") {
		t.Fatal("bounded read leaked path")
	}
}

package main

import (
	"fmt"
	"slices"
)

const (
	maxHighlights = 10
	maxUnknowns   = 12
)

type debugReport struct {
	Version      int                   `json:"version"`
	Collection   debugCollectionReport `json:"collection"`
	Highlights   []debugHighlight      `json:"highlights"`
	FirstWrite   debugFirstWriteReport `json:"first_write"`
	Commands     debugCommandReport    `json:"commands"`
	Output       debugOutputReport     `json:"output"`
	FileReads    debugFileReadReport   `json:"file_reads"`
	Failures     debugFailureReport    `json:"failures"`
	Usage        debugUsageReport      `json:"usage"`
	Capabilities debugCapabilityReport `json:"capabilities"`
	Unknowns     []debugUnknown        `json:"unknowns"`
}

type debugCollectionReport struct {
	Mode                string `json:"mode"`
	ReportSource        string `json:"report_source"`
	EventsIncluded      bool   `json:"events_included"`
	EventsRecorded      int    `json:"events_recorded"`
	DroppedEvents       int    `json:"dropped_events"`
	DuplicateEvents     *int   `json:"duplicate_events"`
	IDTrackingSaturated *bool  `json:"id_tracking_saturated,omitempty"`
}

type debugFirstWriteReport struct {
	Attempt              debugWriteEvent `json:"attempt"`
	ObservedChange       debugWriteEvent `json:"observed_change"`
	VerifiedModification debugWriteEvent `json:"verified_modification"`
}

type debugWriteEvent struct {
	Observed           bool   `json:"observed"`
	Status             string `json:"status"`
	Reason             string `json:"reason,omitempty"`
	EventSeq           *int64 `json:"event_seq"`
	AtMS               *int64 `json:"at_ms"`
	SecondsFromCreated *int64 `json:"seconds_from_created"`
	Source             string `json:"source,omitempty"`
	Certainty          string `json:"certainty"`
	Verified           bool   `json:"verified"`
}

type debugCommandReport struct {
	Total                          int            `json:"total"`
	BeforeFirstWrite               int            `json:"before_first_write"`
	TotalByKind                    map[string]int `json:"total_by_kind"`
	BeforeFirstWriteByKind         map[string]int `json:"before_first_write_by_kind"`
	ElapsedBeforeFirstWriteSeconds *int64         `json:"elapsed_before_first_write_seconds"`
	ElapsedBasis                   string         `json:"elapsed_basis,omitempty"`
}

type debugOutputSources struct {
	ToolOutputBytes           string `json:"tool_output_bytes"`
	ObservableToolResultBytes string `json:"observable_tool_result_bytes"`
	RawToolBytes              string `json:"raw_tool_bytes"`
	TruncationMarker          string `json:"truncation_marker"`
	ModelReceivedBytes        string `json:"model_received_bytes"`
	WrapperOverheadBytes      string `json:"wrapper_overhead_bytes"`
	OutputTokens              string `json:"output_tokens"`
}

type debugOutputReport struct {
	ToolOutputBytes                     int64              `json:"tool_output_bytes"`
	ObservableToolResultBytes           *int64             `json:"observable_tool_result_bytes"`
	ObservableBytesOfTruncatedCommands  int64              `json:"observable_bytes_of_truncated_commands"`
	ObservedOutputCommands              *int               `json:"observed_output_commands"`
	UnknownOutputCommands               int                `json:"unknown_output_commands"`
	TruncationMarkerDetectedCommands    *int               `json:"truncation_marker_detected_commands"`
	TruncationMarkerNotDetectedCommands *int               `json:"truncation_marker_not_detected_commands"`
	TruncationUnknownCommands           *int               `json:"truncation_unknown_commands"`
	TruncatedCommands                   *int               `json:"truncated_commands"`
	RawToolBytes                        *int64             `json:"raw_tool_bytes"`
	ModelReceivedBytes                  *int64             `json:"model_received_bytes"`
	WrapperOverheadBytes                *int64             `json:"wrapper_overhead_bytes"`
	OutputTokens                        *int64             `json:"output_tokens"`
	LargestOperations                   []outputOperation  `json:"largest_operations"`
	Sources                             debugOutputSources `json:"sources"`
}

type debugFileReadSources struct {
	CommandFingerprintRepeated string `json:"command_fingerprint_repeated_reads"`
	FileID                     string `json:"file_id"`
	RangeClassification        string `json:"range_classification"`
}

type debugFileReadReport struct {
	Status                     string               `json:"status"`
	CommandFingerprintRepeated int                  `json:"command_fingerprint_repeated_reads"`
	ReadCommands               *int                 `json:"read_commands"`
	DistinctFiles              *int                 `json:"distinct_files"`
	RepeatedFileReads          *int                 `json:"repeated_file_reads"`
	OverlappingRereads         *int                 `json:"overlapping_rereads"`
	SegmentedReads             *int                 `json:"segmented_reads"`
	UnknownRangeRereads        *int                 `json:"unknown_range_rereads"`
	UnparsedReadEvents         *int                 `json:"unparsed_read_count"`
	DroppedFiles               *int                 `json:"dropped_files"`
	Files                      []fileReadStat       `json:"files"`
	Unparsed                   []unparsedRead       `json:"unparsed_reads,omitempty"`
	Sources                    debugFileReadSources `json:"sources"`
}

type debugUsageSources struct {
	PerRequest   string `json:"per_request"`
	Cumulative   string `json:"cumulative"`
	TaskDelta    string `json:"task_delta"`
	CacheHitRate string `json:"cache_hit_rate"`
	Cost         string `json:"cost"`
}

type debugUsageReport struct {
	Status                    string               `json:"status"`
	UsageUpdates              int                  `json:"usage_updates"`
	VerifiedModelRequests     *int                 `json:"verified_model_requests"`
	RequestSamplesInferred    bool                 `json:"request_samples_inferred"`
	DuplicateUsageUpdates     *int                 `json:"duplicate_usage_updates"`
	MissingLastUsageUpdates   *int                 `json:"missing_last_usage_updates"`
	RequestSamples            []requestUsageSample `json:"request_samples"`
	DroppedRequestSamples     *int                 `json:"dropped_request_samples"`
	PeakInputTokens           *int64               `json:"peak_input_tokens"`
	PeakInputEventSeq         *int64               `json:"peak_input_event_seq"`
	LatestThreadTotalSnapshot *usageTokens         `json:"latest_thread_total_snapshot"`
	Compactions               int                  `json:"compactions"`
	CompactionChanges         []compactionChange   `json:"compaction_changes"`
	DroppedCompactions        *int                 `json:"dropped_compaction_changes"`
	TaskDelta                 *usageTokens         `json:"task_delta"`
	CostUSD                   *float64             `json:"cost_usd"`
	CostStatus                string               `json:"cost_status"`
	Sources                   debugUsageSources    `json:"sources"`
}

type debugFailureService struct {
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
	Category string `json:"category,omitempty"`
	Verified bool   `json:"verified"`
}

type debugFailureHotspot struct {
	Tool          string  `json:"tool"`
	Class         string  `json:"class"`
	Count         int     `json:"count"`
	FirstEventSeq *int64  `json:"first_event_seq"`
	EventSeqs     []int64 `json:"event_seqs,omitempty"`
}

type debugWorkerFailure struct {
	Count    int    `json:"count"`
	Verified bool   `json:"verified"`
	Source   string `json:"source"`
	Notes    []obj  `json:"notes,omitempty"`
}

type debugFailureReport struct {
	ToolFailures               int                   `json:"tool_failures"`
	ToolPermissionDenied       *int                  `json:"tool_permission_denied"`
	PermissionDenied           *int                  `json:"permission_denied"`
	InteractionDenials         int                   `json:"interaction_denials"`
	RuntimeDisconnects         int                   `json:"runtime_disconnects"`
	RuntimeDisconnectEventSeqs []int64               `json:"runtime_disconnect_event_seqs,omitempty"`
	ServiceError               debugFailureService   `json:"service_error"`
	ByClass                    map[string]int        `json:"by_class"`
	ByTool                     map[string]int        `json:"by_tool"`
	Hotspots                   []debugFailureHotspot `json:"hotspots"`
	DroppedFailureGroups       *int                  `json:"dropped_failure_groups"`
	WorkerReported             debugWorkerFailure    `json:"worker_reported"`
}

type debugDeclaredCapabilities struct {
	Source                  string  `json:"source"`
	Shell                   string  `json:"shell"`
	NativePatch             bool    `json:"native_patch"`
	NativePatchType         *string `json:"native_patch_type"`
	ContextWindow           int64   `json:"context_window"`
	MaxContextWindow        int64   `json:"max_context_window"`
	EffectiveContextPercent int     `json:"effective_context_percent"`
	EffectiveContextTokens  int64   `json:"effective_context_tokens"`
	TruncationMode          string  `json:"truncation_mode"`
	TruncationLimitTokens   int64   `json:"truncation_limit_tokens"`
}

type debugRuntimeCapabilities struct {
	Source                   string   `json:"source"`
	Sandbox                  *string  `json:"sandbox"`
	ApprovalPolicy           *string  `json:"approval_policy"`
	ProvidedTools            []string `json:"provided_tools"`
	ProvidedToolsStatus      string   `json:"provided_tools_status"`
	ModelContextWindow       *int64   `json:"model_context_window"`
	ModelContextWindowSource string   `json:"model_context_window_source"`
}

type debugCapabilityReport struct {
	Declared                 *debugDeclaredCapabilities `json:"declared"`
	RuntimeReported          debugRuntimeCapabilities   `json:"runtime_reported"`
	Invoked                  map[string]int             `json:"invoked"`
	Completed                map[string]int             `json:"completed"`
	Succeeded                map[string]int             `json:"succeeded"`
	CompletedWithUnknownExit map[string]int             `json:"completed_with_unknown_exit,omitempty"`
}

type debugHighlight struct {
	Area      string  `json:"area"`
	Certainty string  `json:"certainty"`
	EventSeq  *int64  `json:"event_seq"`
	EventSeqs []int64 `json:"event_seqs,omitempty"`
	Detail    string  `json:"detail"`
}

type debugUnknown struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

func ensureTimelineSeq(timeline []obj) {
	for i, event := range timeline {
		if event == nil {
			continue
		}
		if _, ok := event["seq"]; !ok {
			event["seq"] = int64(i + 1)
		}
	}
}

func safeSupervisorReason(raw string) string {
	switch raw {
	case "":
		return "none"
	case "token_budget", "interrupt_requested", "forced", "server_lost", "proxy_lost",
		"turn_rejected", "timeout_model", "timeout_tool", "timeout_reasoning",
		"supervisor_error", "rate_limit", "quota", "network", "auth", "eligibility", "tool_or_model":
		return raw
	}
	return "unknown"
}

func copyInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func copyStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func copyIntMap(src map[string]int) map[string]int {
	out := map[string]int{}
	for k, v := range src {
		out[k] = v
	}
	return out
}

func copyCapabilityMap(src map[string]int) map[string]int {
	out := map[string]int{"shell": 0, "native_patch": 0}
	for k, v := range src {
		out[k] = v
	}
	return out
}

func copyInt64s(src []int64) []int64 {
	if src == nil {
		return nil
	}
	return append([]int64(nil), src...)
}

func buildTraceReport(t *task, d *debugTrace, ins *traceInsights, export bool) debugReport {
	if d == nil {
		d = &debugTrace{}
	}
	r := debugReport{Version: 1}
	r.Collection = buildCollectionReport(d, ins, export)
	r.FirstWrite = buildFirstWriteReport(t, ins)
	r.Commands = buildCommandReport(t, d, ins, r.FirstWrite)
	r.Output = buildOutputReport(d, ins)
	r.FileReads = buildFileReadReport(d, ins)
	r.Failures = buildFailureReport(t, d, ins)
	r.Usage = buildUsageReport(t, d, ins)
	r.Capabilities = buildCapabilityReport(d, ins)
	if d.Mode != "full" && ins != nil {
		for _, w := range []*debugWriteEvent{&r.FirstWrite.Attempt, &r.FirstWrite.ObservedChange} {
			w.EventSeq, w.AtMS = nil, nil
		}
		r.FileReads = debugFileReadReport{Status: "not_collected_basic", CommandFingerprintRepeated: d.RepeatedReads}
		r.Usage.Status = "aggregate_only_basic"
		r.Usage.Sources.PerRequest = "not_collected_basic"
		r.Usage.RequestSamplesInferred = false
		r.Usage.RequestSamples, r.Usage.DroppedRequestSamples, r.Usage.DroppedCompactions = nil, nil, nil
		r.Failures.DroppedFailureGroups = nil
	}
	r.Highlights = buildHighlights(r)
	r.Unknowns = buildUnknowns(d, ins, r)
	return r
}

func buildCollectionReport(d *debugTrace, ins *traceInsights, export bool) debugCollectionReport {
	out := debugCollectionReport{
		Mode: d.Mode, ReportSource: "legacy_trace",
		EventsIncluded: export && d.Mode == "full", EventsRecorded: len(d.Timeline),
		DroppedEvents: d.Dropped,
	}
	if ins != nil {
		out.ReportSource = "trace_insights"
		out.DuplicateEvents = intPointer(ins.Duplicate)
		out.IDTrackingSaturated = boolPointer(ins.IDSaturated)
	}
	return out
}

func buildFirstWriteReport(t *task, ins *traceInsights) debugFirstWriteReport {
	var out debugFirstWriteReport
	if ins != nil && ins.FirstWrite.Attempt != nil {
		m := ins.FirstWrite.Attempt
		out.Attempt = debugWriteEvent{
			Observed: true, Status: "observed", EventSeq: int64Pointer(m.EventSeq),
			AtMS: int64Pointer(m.AtMS), SecondsFromCreated: copyInt64Ptr(m.SecondsFromCreated),
			Source: m.Source, Certainty: "observed_event", Verified: m.Source == "native_file_change",
		}
		if m.Source == "shell_write" {
			out.Attempt.Certainty = "inferred"
		}
	} else if ins == nil {
		out.Attempt = debugWriteEvent{Status: "unknown", Reason: "not_collected", Certainty: "unknown"}
	} else {
		out.Attempt = debugWriteEvent{Status: "unknown", Reason: "no_write_attempt_observed", Certainty: "unknown"}
	}

	if ins != nil && ins.FirstWrite.ObservedChange != nil {
		m := ins.FirstWrite.ObservedChange
		out.ObservedChange = debugWriteEvent{
			Observed: true, Status: "observed", EventSeq: int64Pointer(m.EventSeq),
			AtMS: int64Pointer(m.AtMS), SecondsFromCreated: copyInt64Ptr(m.SecondsFromCreated),
			Source: m.Source, Certainty: "observed_event", Verified: true,
		}
	} else if ins == nil && t != nil && t.FirstWriteSeconds != nil {
		out.ObservedChange = debugWriteEvent{
			Observed: true, Status: "observed", Reason: "legacy_summary_only",
			SecondsFromCreated: copyInt64Ptr(t.FirstWriteSeconds), Source: "task.first_write_seconds",
			Certainty: "observed_summary", Verified: false,
		}
	} else if ins == nil {
		out.ObservedChange = debugWriteEvent{Status: "unknown", Reason: "not_collected", Certainty: "unknown"}
	} else {
		out.ObservedChange = debugWriteEvent{Status: "unknown", Reason: "no_change_observed", Certainty: "unknown"}
	}

	out.VerifiedModification = debugWriteEvent{
		Status: "unknown", Reason: "no_independent_verification", Certainty: "unknown", Verified: false,
	}
	return out
}

func buildCommandReport(t *task, d *debugTrace, ins *traceInsights, first debugFirstWriteReport) debugCommandReport {
	out := debugCommandReport{
		Total: d.Commands, BeforeFirstWrite: d.Before,
		TotalByKind: copyIntMap(d.CommandsByKind),
	}
	if ins != nil {
		out.BeforeFirstWriteByKind = copyIntMap(ins.BeforeByKind)
	}
	if first.ObservedChange.Observed && first.ObservedChange.SecondsFromCreated != nil {
		out.ElapsedBeforeFirstWriteSeconds = copyInt64Ptr(first.ObservedChange.SecondsFromCreated)
		out.ElapsedBasis = "first_observed_change"
	} else if first.Attempt.Observed && first.Attempt.SecondsFromCreated != nil {
		out.ElapsedBeforeFirstWriteSeconds = copyInt64Ptr(first.Attempt.SecondsFromCreated)
		out.ElapsedBasis = "first_write_attempt"
	} else {
		out.ElapsedBasis = "unknown"
	}
	return out
}

func outputSources(legacy bool) debugOutputSources {
	if legacy {
		return debugOutputSources{
			ToolOutputBytes:           "legacy observations.observed_output_bytes and optional recorded event output_bytes",
			ObservableToolResultBytes: "unavailable in legacy trace",
			RawToolBytes:              "unavailable in legacy trace",
			TruncationMarker:          "unavailable in legacy trace",
			ModelReceivedBytes:        "unavailable in legacy trace; supervisor never observes model request received bytes",
			WrapperOverheadBytes:      "unavailable in legacy trace",
			OutputTokens:              "unavailable in legacy trace; not estimated from bytes",
		}
	}
	return debugOutputSources{
		ToolOutputBytes:           "app-server item/completed commandExecution.aggregatedOutput length in bytes (observable text, including any runtime-applied truncation)",
		ObservableToolResultBytes: "explicit runtime metadata (toolResultBytes/wrappedOutputBytes) when present; observable serialized tool-result length, not model-received bytes",
		RawToolBytes:              "runtime metadata (originalOutputBytes/rawOutputBytes) when present; current app-server item does not report pre-truncation bytes",
		TruncationMarker:          "bounded head/tail scan of aggregatedOutput for fixed marker phrases; not_detected does not prove output was untruncated",
		ModelReceivedBytes:        "only explicit runtime metadata (modelReceivedBytes/model_received_bytes); wrappedOutputBytes, toolResultBytes and modelOutputBytes are not treated as model-received bytes and supervisor does not observe model request framing",
		WrapperOverheadBytes:      "only explicit runtime metadata (wrapperOverheadBytes/wrapper_overhead_bytes); never derived by subtracting raw output or truncated tool-result bytes",
		OutputTokens:              "runtime metadata (outputTokens/toolOutputTokens) when present; never estimated from byte counts",
	}
}

func buildOutputReport(d *debugTrace, ins *traceInsights) debugOutputReport {
	if ins == nil {
		out := debugOutputReport{
			ToolOutputBytes: d.Bytes, UnknownOutputCommands: d.Missing,
			LargestOperations: legacyOutputOperations(d), Sources: outputSources(true),
		}
		if n := d.Commands - d.Missing; n >= 0 {
			out.ObservedOutputCommands = intPointer(n)
		}
		return out
	}
	o := ins.Output
	out := debugOutputReport{
		ToolOutputBytes:                     o.ObservedBytes,
		ObservableBytesOfTruncatedCommands:  o.TruncatedObservableBytes,
		ObservedOutputCommands:              intPointer(o.ObservedOutputCommands),
		UnknownOutputCommands:               o.UnknownOutputCommands,
		TruncationMarkerDetectedCommands:    intPointer(o.TruncationMarkerDetected),
		TruncationMarkerNotDetectedCommands: intPointer(o.TruncationMarkerNotDetected),
		TruncationUnknownCommands:           intPointer(o.TruncationUnknown),
		TruncatedCommands:                   intPointer(o.TruncatedCommands),
		LargestOperations:                   append([]outputOperation{}, o.LargestOperations...),
		Sources:                             outputSources(false),
	}
	allObserved := o.ObservedOutputCommands > 0 && o.UnknownOutputCommands == 0
	if allObserved && o.ObservableToolResultKnownCommands == o.ObservedOutputCommands {
		out.ObservableToolResultBytes = int64Pointer(o.ObservableToolResultKnownSum)
	}
	if allObserved && o.RawToolBytesKnownCommands == o.ObservedOutputCommands {
		out.RawToolBytes = int64Pointer(o.RawToolBytesKnownSum)
	}
	if allObserved && o.ModelReceivedKnownCommands == o.ObservedOutputCommands {
		out.ModelReceivedBytes = int64Pointer(o.ModelReceivedKnownSum)
	}
	if allObserved && o.WrapperKnownCommands == o.ObservedOutputCommands {
		out.WrapperOverheadBytes = int64Pointer(o.WrapperKnownSum)
	}
	if allObserved && o.OutputTokensKnownCommands == o.ObservedOutputCommands {
		out.OutputTokens = int64Pointer(o.OutputTokensKnownSum)
	}
	return out
}

func readSources(legacy bool) debugFileReadSources {
	if legacy {
		return debugFileReadSources{
			CommandFingerprintRepeated: "legacy observations.repeated_reads",
			FileID:                     "unavailable in legacy trace",
			RangeClassification:        "unavailable in legacy trace",
		}
	}
	return debugFileReadSources{
		CommandFingerprintRepeated: "per-connection HMAC-SHA256 command fingerprint, read commands only",
		FileID:                     "per-connection HMAC-SHA256 of the cwd-resolved or workspace-relative literal file path; uncorrelatable across tasks or reconnects",
		RangeClassification:        "line ranges parsed from command arguments/actions; cwd-aware path normalization, conservative literal parsing of simple read commands and pwsh/bash -Command/-lc wrappers; complex or unresolved commands stay unknown",
	}
}

func buildFileReadReport(d *debugTrace, ins *traceInsights) debugFileReadReport {
	out := debugFileReadReport{Status: "unavailable_legacy", CommandFingerprintRepeated: d.RepeatedReads, Sources: readSources(true)}
	if ins == nil {
		return out
	}
	fr := ins.FileReads
	files := append([]fileReadStat{}, fr.Files...)
	slices.SortFunc(files, func(a, b fileReadStat) int {
		if a.RepeatedReads != b.RepeatedReads {
			if a.RepeatedReads > b.RepeatedReads {
				return -1
			}
			return 1
		}
		if a.Reads != b.Reads {
			if a.Reads > b.Reads {
				return -1
			}
			return 1
		}
		switch {
		case a.FileID < b.FileID:
			return -1
		case a.FileID > b.FileID:
			return 1
		}
		return 0
	})
	out = debugFileReadReport{
		Status: "collected", CommandFingerprintRepeated: d.RepeatedReads,
		ReadCommands: intPointer(fr.ReadCommands), DistinctFiles: intPointer(fr.DistinctFiles),
		RepeatedFileReads:   intPointer(fr.RepeatedFileReads),
		OverlappingRereads:  intPointer(fr.OverlappingRereads),
		SegmentedReads:      intPointer(fr.SegmentedReads),
		UnknownRangeRereads: intPointer(fr.UnknownRangeRereads),
		UnparsedReadEvents:  intPointer(fr.UnparsedReadEvents),
		DroppedFiles:        intPointer(fr.DroppedFiles),
		Files:               files, Unparsed: append([]unparsedRead(nil), fr.Unparsed...),
		Sources: readSources(false),
	}
	return out
}

func usageSources(legacy bool) debugUsageSources {
	if legacy {
		return debugUsageSources{
			PerRequest:   "legacy observations.usage_updates and optional recorded event last-usage samples",
			Cumulative:   "unavailable in legacy trace",
			TaskDelta:    "task usage baseline-adjusted delta",
			CacheHitRate: "cached_input_tokens / input_tokens when input > 0 and both are known; otherwise null",
			Cost:         "not calculated; model pricing is not configured or guessed",
		}
	}
	return debugUsageSources{
		PerRequest:   "thread/tokenUsage/updated.tokenUsage.last; distinct consecutive snapshots within a turn are inferred request samples, not verified model calls",
		Cumulative:   "thread/tokenUsage/updated.tokenUsage.total latest snapshot only; never summed with per-request samples",
		TaskDelta:    "task baseline-adjusted usage delta",
		CacheHitRate: "cached_input_tokens / input_tokens when input > 0 and both are known; otherwise null",
		Cost:         "not calculated; model pricing is not configured or guessed",
	}
}

func taskUsageTokens(t *task) *usageTokens {
	if t == nil || t.Usage == nil {
		return nil
	}
	u, ok := parseUsageTokens(t.Usage)
	if !ok {
		return nil
	}
	return &u
}

func legacyPeakInputEventSeq(samples []requestUsageSample, peak *int64, dropped int) *int64 {
	if peak == nil || dropped > 0 {
		return nil
	}
	for _, sample := range samples {
		if sample.InputTokens != nil && *sample.InputTokens == *peak {
			return int64Pointer(sample.EventSeq)
		}
	}
	return nil
}

func buildUsageReport(t *task, d *debugTrace, ins *traceInsights) debugUsageReport {
	out := debugUsageReport{
		Status: "unavailable_legacy", UsageUpdates: d.Samples,
		PeakInputTokens: copyInt64Ptr(d.Peak), Compactions: d.Compactions,
		TaskDelta: taskUsageTokens(t), CostStatus: "not_calculated", Sources: usageSources(true),
	}
	if ins == nil {
		if d.Timeline != nil {
			samples, changes := legacyUsage(d)
			out.Status = "partial_legacy"
			out.RequestSamplesInferred = true
			out.RequestSamples = samples
			out.CompactionChanges = changes
			out.PeakInputEventSeq = legacyPeakInputEventSeq(samples, d.Peak, d.Dropped)
			out.Sources = usageSources(true)
		}
		return out
	}
	u := ins.Usage
	compactions := d.Compactions
	if u.Compactions > compactions {
		compactions = u.Compactions
	}
	out = debugUsageReport{
		Status: "collected", UsageUpdates: u.Updates, RequestSamplesInferred: true,
		DuplicateUsageUpdates:     intPointer(u.DuplicateUpdates),
		MissingLastUsageUpdates:   intPointer(u.MissingLastUpdates),
		RequestSamples:            append([]requestUsageSample{}, u.RequestSamples...),
		DroppedRequestSamples:     intPointer(u.DroppedSamples),
		PeakInputTokens:           copyInt64Ptr(d.Peak),
		PeakInputEventSeq:         copyInt64Ptr(u.PeakInputEventSeq),
		LatestThreadTotalSnapshot: cloneUsageTokens(u.LatestThreadTotal),
		Compactions:               compactions,
		CompactionChanges:         append([]compactionChange{}, u.CompactionChanges...),
		DroppedCompactions:        intPointer(u.DroppedCompactions),
		TaskDelta:                 taskUsageTokens(t), CostStatus: "not_calculated", Sources: usageSources(false),
	}
	return out
}

func classifyServiceFailure(t *task) debugFailureService {
	if t == nil {
		return debugFailureService{Status: "unknown", Reason: "no_task"}
	}
	reason := safeSupervisorReason(t.Reason)
	switch reason {
	case "none":
		if t.State == "failed" {
			return debugFailureService{Status: "unknown", Reason: "unclassified", Category: "unknown"}
		}
		return debugFailureService{Status: "none"}
	case "rate_limit", "quota", "network", "auth", "eligibility", "tool_or_model",
		"turn_rejected", "timeout_model", "timeout_tool", "timeout_reasoning":
		return debugFailureService{Status: "observed", Reason: reason, Category: "service", Verified: true}
	case "server_lost", "proxy_lost":
		return debugFailureService{Status: "observed", Reason: reason, Category: "runtime_disconnect", Verified: true}
	case "token_budget":
		return debugFailureService{Status: "none", Reason: reason, Category: "budget", Verified: true}
	case "interrupt_requested", "forced":
		return debugFailureService{Status: "none", Reason: reason, Category: "user", Verified: true}
	case "supervisor_error":
		return debugFailureService{Status: "observed", Reason: reason, Category: "supervisor", Verified: true}
	}
	return debugFailureService{Status: "unknown", Reason: "unclassified", Category: "unknown"}
}

func hotspotSlice(groups map[string]*failureGroup) []debugFailureHotspot {
	out := make([]debugFailureHotspot, 0, len(groups))
	for key, group := range groups {
		if group == nil {
			continue
		}
		tool, class := key, "unknown"
		for i := 0; i < len(key); i++ {
			if key[i] == '|' {
				tool, class = key[:i], key[i+1:]
				break
			}
		}
		var first *int64
		if len(group.EventSeqs) > 0 {
			first = int64Pointer(group.EventSeqs[0])
		}
		out = append(out, debugFailureHotspot{
			Tool: tool, Class: class, Count: group.Count, FirstEventSeq: first,
			EventSeqs: copyInt64s(group.EventSeqs),
		})
	}
	slices.SortFunc(out, func(a, b debugFailureHotspot) int {
		if a.Count != b.Count {
			if a.Count > b.Count {
				return -1
			}
			return 1
		}
		aseq, bseq := int64(1<<62), int64(1<<62)
		if a.FirstEventSeq != nil {
			aseq = *a.FirstEventSeq
		}
		if b.FirstEventSeq != nil {
			bseq = *b.FirstEventSeq
		}
		if aseq != bseq {
			if aseq < bseq {
				return -1
			}
			return 1
		}
		if a.Tool != b.Tool {
			if a.Tool < b.Tool {
				return -1
			}
			return 1
		}
		if a.Class < b.Class {
			return -1
		}
		if a.Class > b.Class {
			return 1
		}
		return 0
	})
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

func workerReported(d *debugTrace) debugWorkerFailure {
	return debugWorkerFailure{
		Count: len(d.Journal), Verified: false,
		Source: "worker final JSON journal (untrusted self-report; not execution proof)",
		Notes:  append([]obj(nil), d.Journal...),
	}
}

func buildFailureReport(t *task, d *debugTrace, ins *traceInsights) debugFailureReport {
	out := debugFailureReport{
		ToolFailures: d.Failures, InteractionDenials: d.Denied,
		RuntimeDisconnects: d.Disconnects, ByClass: copyIntMap(d.FailureClasses),
		ServiceError: classifyServiceFailure(t), WorkerReported: workerReported(d),
	}
	if ins == nil {
		if d.Timeline != nil {
			denied, byTool, hotspots := legacyFailures(d)
			out.ToolPermissionDenied = denied
			out.ByTool = byTool
			out.Hotspots = hotspots
			out.RuntimeDisconnectEventSeqs = legacyEventSeqs(d, "disconnect")
			if denied != nil {
				out.PermissionDenied = intPointer(*denied + d.Denied)
			}
		}
		return out
	}
	f := ins.Failures
	out.ToolFailures = f.ToolFailures
	out.ToolPermissionDenied = intPointer(f.ToolPermissionDenied)
	if f.InteractionDenials > out.InteractionDenials {
		out.InteractionDenials = f.InteractionDenials
	}
	if f.RuntimeDisconnects > out.RuntimeDisconnects {
		out.RuntimeDisconnects = f.RuntimeDisconnects
	}
	out.PermissionDenied = intPointer(f.ToolPermissionDenied + out.InteractionDenials)
	out.ByClass = copyIntMap(f.ByClass)
	out.ByTool = copyIntMap(f.ByTool)
	out.Hotspots = hotspotSlice(f.Groups)
	out.DroppedFailureGroups = intPointer(f.DroppedGroups)
	out.RuntimeDisconnectEventSeqs = copyInt64s(f.RuntimeDisconnectSeqs)
	return out
}

func legacyCapabilityMaps(d *debugTrace) (map[string]int, map[string]int, map[string]int, map[string]int) {
	invoked := map[string]int{"shell": 0, "native_patch": 0}
	completed := map[string]int{"shell": 0, "native_patch": 0}
	succeeded := map[string]int{"shell": 0, "native_patch": 0}
	unknownExit := map[string]int{}
	for _, event := range d.Timeline {
		if event == nil {
			continue
		}
		switch str(event, "event") {
		case "command":
			invoked["shell"]++
			if str(event, "status") == "completed" {
				completed["shell"]++
				if exit, ok := signedInt(event["exit"]); ok {
					if exit == 0 {
						succeeded["shell"]++
					}
				} else {
					unknownExit["shell"]++
				}
			}
		case "file_change":
			invoked["native_patch"]++
			if str(event, "status") == "completed" {
				completed["native_patch"]++
				succeeded["native_patch"]++
			}
		}
	}
	if len(unknownExit) == 0 {
		unknownExit = nil
	}
	return invoked, completed, succeeded, unknownExit
}

func buildCapabilityReport(d *debugTrace, ins *traceInsights) debugCapabilityReport {
	var declared *debugDeclaredCapabilities
	if ins != nil && ins.Declared != nil {
		snapshot := ins.Declared
		declared = &debugDeclaredCapabilities{
			Source: snapshot.Source, Shell: snapshot.Shell, NativePatch: snapshot.NativePatch,
			NativePatchType: copyStringPtr(snapshot.NativePatchType),
			ContextWindow:   snapshot.ContextWindow, MaxContextWindow: snapshot.MaxContextWindow,
			EffectiveContextPercent: snapshot.EffectiveContextPercent, EffectiveContextTokens: snapshot.EffectiveContextTokens,
			TruncationMode: snapshot.TruncationMode, TruncationLimitTokens: snapshot.TruncationLimitTokens,
		}
	}
	out := debugCapabilityReport{
		Declared: declared,
		RuntimeReported: debugRuntimeCapabilities{
			Source:                   "thread/start response and thread/tokenUsage/updated",
			ProvidedToolsStatus:      "unavailable_legacy",
			ModelContextWindow:       copyInt64Ptr(d.ModelWindow),
			ModelContextWindowSource: "thread/tokenUsage/updated.tokenUsage.modelContextWindow or thread/start (client-reported; not a server-measured limit)",
		},
	}
	if ins != nil {
		out.RuntimeReported.ProvidedToolsStatus = "unknown"
		out.RuntimeReported.Sandbox = copyStringPtr(ins.Capabilities.Runtime.Sandbox)
		out.RuntimeReported.ApprovalPolicy = copyStringPtr(ins.Capabilities.Runtime.ApprovalPolicy)
		if out.RuntimeReported.ModelContextWindow == nil {
			out.RuntimeReported.ModelContextWindow = copyInt64Ptr(ins.Capabilities.Runtime.ModelContextWindow)
		}
		if ins.Capabilities.Runtime.ProvidedToolsReported {
			out.RuntimeReported.ProvidedTools = append([]string{}, ins.Capabilities.Runtime.ProvidedTools...)
			out.RuntimeReported.ProvidedToolsStatus = "reported"
		}
		out.Invoked = copyCapabilityMap(ins.Capabilities.Invoked)
		out.Completed = copyCapabilityMap(ins.Capabilities.Completed)
		out.Succeeded = copyCapabilityMap(ins.Capabilities.Succeeded)
		if len(ins.Capabilities.CompletedUnknownExit) > 0 {
			out.CompletedWithUnknownExit = copyIntMap(ins.Capabilities.CompletedUnknownExit)
		}
		return out
	}
	if d.Timeline != nil {
		invoked, completed, succeeded, unknownExit := legacyCapabilityMaps(d)
		out.Invoked, out.Completed, out.Succeeded = invoked, completed, succeeded
		if len(unknownExit) > 0 {
			out.CompletedWithUnknownExit = unknownExit
		}
	}
	return out
}

func legacyEventSeqs(d *debugTrace, event string) []int64 {
	var out []int64
	for _, item := range d.Timeline {
		if item == nil || str(item, "event") != event {
			continue
		}
		if seq, ok := signedInt(item["seq"]); ok {
			out = append(out, seq)
		}
	}
	return out
}

func legacyOutputOperations(d *debugTrace) []outputOperation {
	if d.Timeline == nil {
		return nil
	}
	out := []outputOperation{}
	for _, event := range d.Timeline {
		if event == nil || str(event, "event") != "command" {
			continue
		}
		n, ok := nonnegInt(event["output_bytes"])
		if !ok {
			continue
		}
		seq, _ := signedInt(event["seq"])
		at, _ := signedInt(event["at_ms"])
		var elapsed *float64
		if ms, ok := event["elapsed_ms"].(float64); ok && ms >= 0 {
			v := ms
			elapsed = &v
		}
		out = append(out, outputOperation{
			EventSeq: seq, AtMS: at, CommandKind: safeCommandKind(str(event, "command_kind")),
			Status: safeStatus(str(event, "status")), ObservableBytes: int64Pointer(n),
			TruncationMarker: "unknown", ElapsedMS: elapsed,
		})
	}
	slices.SortFunc(out, func(a, b outputOperation) int {
		if *a.ObservableBytes != *b.ObservableBytes {
			if *a.ObservableBytes > *b.ObservableBytes {
				return -1
			}
			return 1
		}
		if a.EventSeq < b.EventSeq {
			return -1
		}
		if a.EventSeq > b.EventSeq {
			return 1
		}
		return 0
	})
	if len(out) > maxOutputOperations {
		out = out[:maxOutputOperations]
	}
	return out
}

func legacyUsage(d *debugTrace) ([]requestUsageSample, []compactionChange) {
	samples := []requestUsageSample{}
	changes := []compactionChange{}
	var pending []int
	var last *usageTokens
	var lastKey string
	for _, event := range d.Timeline {
		if event == nil {
			continue
		}
		seq, _ := signedInt(event["seq"])
		at, _ := signedInt(event["at_ms"])
		switch str(event, "event") {
		case "usage":
			raw := obj{}
			for _, key := range []string{"inputTokens", "cachedInputTokens", "outputTokens", "reasoningOutputTokens", "totalTokens"} {
				if event[key] != nil {
					raw[key] = event[key]
				}
			}
			u, ok := parseUsageTokens(raw)
			if !ok {
				continue
			}
			key := encode(u)
			if key == lastKey {
				continue
			}
			var delta *int64
			if last != nil && last.InputTokens != nil && u.InputTokens != nil {
				v := *u.InputTokens - *last.InputTokens
				delta = &v
			}
			if len(samples) < maxUsageSamples {
				samples = append(samples, requestUsageSample{
					EventSeq: seq, AtMS: at, InputTokens: u.InputTokens,
					CachedInputTokens: u.CachedInputTokens, UncachedInputTokens: u.UncachedInputTokens,
					CacheHitRate: u.CacheHitRate, OutputTokens: u.OutputTokens,
					ReasoningOutputTokens: u.ReasoningOutputTokens, TotalTokens: u.TotalTokens,
					InputDeltaFromPrevious: delta,
				})
			}
			lastKey = key
			last = cloneUsageTokens(&u)
			for _, idx := range pending {
				if idx >= 0 && idx < len(changes) {
					changes[idx].After = cloneUsageTokens(&u)
					if changes[idx].Before != nil && changes[idx].Before.InputTokens != nil && u.InputTokens != nil {
						v := *u.InputTokens - *changes[idx].Before.InputTokens
						changes[idx].InputDelta = &v
					}
				}
			}
			pending = nil
		case "compaction":
			if len(changes) < maxCompactionChanges {
				changes = append(changes, compactionChange{
					EventSeq: seq, AtMS: at, Before: cloneUsageTokens(last),
				})
				pending = append(pending, len(changes)-1)
			}
		}
	}
	return samples, changes
}

func legacyFailures(d *debugTrace) (*int, map[string]int, []debugFailureHotspot) {
	if d.Timeline == nil {
		return nil, nil, nil
	}
	byTool := map[string]int{"shell": 0, "native_patch": 0}
	groups := map[string]*failureGroup{}
	toolDenied := 0
	for _, event := range d.Timeline {
		if event == nil {
			continue
		}
		kind := str(event, "event")
		if kind != "command" && kind != "file_change" {
			continue
		}
		status := safeStatus(str(event, "status"))
		classRaw := str(event, "error_class")
		exit, hasExit := signedInt(event["exit"])
		failed := status == "failed" || status == "declined" || status == "denied" || classRaw != "" ||
			kind == "command" && hasExit && exit != 0
		if !failed {
			continue
		}
		tool := "native_patch"
		if kind == "command" {
			tool = "shell"
		}
		class := safeFailureClass(classRaw, status)
		byTool[tool]++
		if class == "permission_denied" || status == "declined" || status == "denied" {
			toolDenied++
		}
		key := tool + "|" + class
		group := groups[key]
		if group == nil {
			group = &failureGroup{}
			groups[key] = group
		}
		group.Count++
		if len(group.EventSeqs) < maxFailureSeqs {
			if seq, ok := signedInt(event["seq"]); ok {
				group.EventSeqs = append(group.EventSeqs, seq)
			}
		}
	}
	return &toolDenied, byTool, hotspotSlice(groups)
}

func buildHighlights(r debugReport) []debugHighlight {
	out := []debugHighlight{}
	add := func(area, certainty string, seq *int64, seqs []int64, detail string) {
		if len(out) >= maxHighlights {
			return
		}
		out = append(out, debugHighlight{Area: area, Certainty: certainty, EventSeq: seq, EventSeqs: seqs, Detail: detail})
	}
	if w := r.FirstWrite.ObservedChange; w.Observed {
		detail := "first file change observed"
		if w.SecondsFromCreated != nil {
			detail = fmt.Sprintf("first file change observed at %ds from task creation", *w.SecondsFromCreated)
		}
		add("first_write", w.Certainty, w.EventSeq, nil, detail)
	} else if w := r.FirstWrite.Attempt; w.Observed {
		detail := "first write attempt observed"
		if w.SecondsFromCreated != nil {
			detail = fmt.Sprintf("first write attempt at %ds from task creation", *w.SecondsFromCreated)
		}
		add("first_write", w.Certainty, w.EventSeq, nil, detail)
	}
	if r.FirstWrite.VerifiedModification.Status == "unknown" {
		add("first_write", "unknown", nil, nil, "effective modification is unknown without independent verification")
	}
	if r.Commands.BeforeFirstWrite > 0 {
		add("commands", "verified", nil, nil, fmt.Sprintf("%d command(s) completed before first observed write", r.Commands.BeforeFirstWrite))
	}
	if len(r.Output.LargestOperations) > 0 {
		op := r.Output.LargestOperations[0]
		if op.ObservableBytes != nil && *op.ObservableBytes > 0 {
			detail := fmt.Sprintf("largest observable command output: %d bytes (kind=%s, marker=%s)", *op.ObservableBytes, op.CommandKind, op.TruncationMarker)
			if op.Truncated != nil && *op.Truncated {
				detail += ", truncation detected"
			}
			add("output", "verified", int64Pointer(op.EventSeq), nil, detail)
		}
	}
	if len(r.FileReads.Files) > 0 && r.FileReads.Files[0].RepeatedReads > 0 {
		f := r.FileReads.Files[0]
		add("file_reads", "inferred", nil, copyInt64s(f.EventSeqs),
			fmt.Sprintf("file %s read %d time(s), %d repeated (%d overlapping, %d segmented, %d unknown range)",
				f.FileID, f.Reads, f.RepeatedReads, f.OverlappingRereads, f.SegmentedReads, f.UnknownRangeReads))
	}
	if len(r.Failures.Hotspots) > 0 {
		h := r.Failures.Hotspots[0]
		add("failures", "verified", h.FirstEventSeq, copyInt64s(h.EventSeqs),
			fmt.Sprintf("failure hotspot %s/%s count=%d", h.Tool, h.Class, h.Count))
	}
	for _, change := range r.Usage.CompactionChanges {
		if change.InputDelta != nil {
			add("usage", "inferred", int64Pointer(change.EventSeq), nil,
				fmt.Sprintf("compaction changed the next request input by %d tokens", *change.InputDelta))
			break
		}
	}
	if r.Usage.PeakInputTokens != nil && *r.Usage.PeakInputTokens > 0 {
		add("usage", "inferred", r.Usage.PeakInputEventSeq, nil,
			fmt.Sprintf("peak input %d tokens across %d usage update(s)", *r.Usage.PeakInputTokens, r.Usage.UsageUpdates))
	}
	if d := r.Capabilities.Declared; d != nil {
		invoked := r.Capabilities.Invoked
		if invoked == nil {
			invoked = map[string]int{}
		}
		if invoked["shell"] > 0 || invoked["native_patch"] > 0 || !d.NativePatch {
			add("capabilities", "verified", nil, nil,
				fmt.Sprintf("declared native_patch=%t; invoked shell=%d native_patch=%d",
					d.NativePatch, invoked["shell"], invoked["native_patch"]))
		}
	}
	return out
}

func buildUnknowns(d *debugTrace, ins *traceInsights, r debugReport) []debugUnknown {
	out := []debugUnknown{}
	add := func(field, reason string) {
		if len(out) < maxUnknowns {
			out = append(out, debugUnknown{Field: field, Reason: reason})
		}
	}
	if d.Mode != "full" && ins != nil {
		add("event_details", "not_collected_basic")
	}
	add("first_write.verified_modification", "no_independent_verification")
	for _, item := range []struct {
		field string
		value *int64
	}{
		{"output.observable_tool_result_bytes", r.Output.ObservableToolResultBytes},
		{"output.raw_tool_bytes", r.Output.RawToolBytes},
		{"output.model_received_bytes", r.Output.ModelReceivedBytes},
		{"output.wrapper_overhead_bytes", r.Output.WrapperOverheadBytes},
		{"output.output_tokens", r.Output.OutputTokens},
	} {
		if item.value == nil {
			reason := "not_reported_by_runtime"
			if ins == nil {
				reason = "legacy_not_collected"
			}
			add(item.field, reason)
		}
	}
	if r.Output.UnknownOutputCommands > 0 {
		add("output.unknown_output_commands", "aggregatedOutput_missing")
	}
	add("usage.verified_model_requests", "inferred_from_distinct_last_usage_snapshots")
	if r.Capabilities.Declared == nil {
		reason := "declared_snapshot_missing"
		if ins == nil {
			reason = "legacy_not_collected"
		}
		add("capabilities.declared", reason)
	}
	if r.Capabilities.RuntimeReported.ProvidedToolsStatus != "reported" {
		add("capabilities.provided_tools", r.Capabilities.RuntimeReported.ProvidedToolsStatus)
	}
	if r.FileReads.Status == "unavailable_legacy" {
		add("file_reads", "legacy_record_lacks_file_identifiers")
	}
	if r.Usage.Status == "unavailable_legacy" {
		add("usage.request_samples", "legacy_basic_lacks_per_request_samples")
	}
	if len(out) > maxUnknowns {
		out = out[:maxUnknowns]
	}
	return out
}

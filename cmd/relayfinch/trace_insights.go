package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

const (
	traceInsightsVersion = 2
	maxOutputOperations  = 8
	maxUsageSamples      = 256
	maxCompactionChanges = 64
	maxTrackedFiles      = 128
	maxFileRanges        = 16
	maxFileEventSeqs     = 8
	maxUnparsedReads     = 16
	maxFailureGroups     = 32
	maxFailureSeqs       = 8
	maxTrackedItemIDs    = 1024
	maxOutputScanBytes   = 4096
	maxRangeCommandBytes = 16384
)

// traceInsights contains only bounded, sanitized numeric observations and
// opaque per-connection identifiers. Raw commands, paths, output and file
// contents never cross this boundary.
type traceInsights struct {
	Version      int                         `json:"version"`
	Declared     *declaredCapabilitySnapshot `json:"declared_capabilities,omitempty"`
	BeforeByKind map[string]int              `json:"before_first_write_by_kind,omitempty"`
	Output       outputInsights              `json:"output"`
	FirstWrite   firstWriteInsights          `json:"first_write"`
	Usage        usageInsights               `json:"usage"`
	FileReads    fileReadInsights            `json:"file_reads,omitzero"`
	Failures     failureInsights             `json:"failures"`
	Capabilities capabilityInsights          `json:"capabilities"`
	Duplicate    int                         `json:"duplicate_events,omitempty"`
	IDSaturated  bool                        `json:"id_tracking_saturated,omitempty"`

	// Working state. It is intentionally never serialized; restoring a report
	// never re-observes events or extends the original time windows.
	lastUsageKey       string
	lastUsage          *usageTokens
	usageSeen          bool
	turn               int
	seenStarts         map[string]bool
	seenCompletions    map[string]bool
	seenInvocations    map[string]bool
	seenCompactions    map[string]bool
	fileStates         map[string]*fileReadState
	pendingCompactions []int
}

type outputInsights struct {
	ObservedBytes                     int64             `json:"observed_bytes"`
	ObservedOutputCommands            int               `json:"observed_output_commands"`
	UnknownOutputCommands             int               `json:"unknown_output_commands"`
	TruncationMarkerDetected          int               `json:"truncation_marker_detected_commands"`
	TruncationMarkerNotDetected       int               `json:"truncation_marker_not_detected_commands"`
	TruncationUnknown                 int               `json:"truncation_unknown_commands"`
	TruncatedCommands                 int               `json:"truncated_commands"`
	TruncatedObservableBytes          int64             `json:"observable_bytes_of_truncated_commands"`
	ObservableToolResultKnownSum      int64             `json:"observable_tool_result_bytes_known_sum,omitempty"`
	ObservableToolResultKnownCommands int               `json:"observable_tool_result_bytes_known_commands,omitempty"`
	RawToolBytesKnownSum              int64             `json:"raw_tool_bytes_known_sum,omitempty"`
	RawToolBytesKnownCommands         int               `json:"raw_tool_bytes_known_commands,omitempty"`
	ModelReceivedKnownSum             int64             `json:"model_received_bytes_known_sum,omitempty"`
	ModelReceivedKnownCommands        int               `json:"model_received_bytes_known_commands,omitempty"`
	WrapperKnownSum                   int64             `json:"wrapper_overhead_bytes_known_sum,omitempty"`
	WrapperKnownCommands              int               `json:"wrapper_overhead_bytes_known_commands,omitempty"`
	OutputTokensKnownSum              int64             `json:"output_tokens_known_sum,omitempty"`
	OutputTokensKnownCommands         int               `json:"output_tokens_known_commands,omitempty"`
	LargestOperations                 []outputOperation `json:"largest_operations,omitempty"`
}

type outputOperation struct {
	EventSeq                  int64    `json:"event_seq"`
	AtMS                      int64    `json:"at_ms"`
	CommandKind               string   `json:"command_kind"`
	Status                    string   `json:"status,omitempty"`
	ObservableBytes           *int64   `json:"observable_bytes"`
	ObservableToolResultBytes *int64   `json:"observable_tool_result_bytes"`
	RawToolBytes              *int64   `json:"raw_tool_bytes"`
	TruncationMarker          string   `json:"truncation_marker"`
	Truncated                 *bool    `json:"truncated"`
	ModelReceivedBytes        *int64   `json:"model_received_bytes"`
	WrapperOverheadBytes      *int64   `json:"wrapper_overhead_bytes"`
	OutputTokens              *int64   `json:"output_tokens"`
	ElapsedMS                 *float64 `json:"elapsed_ms,omitempty"`
}

type firstWriteInsights struct {
	Attempt        *writeMarker `json:"attempt,omitempty"`
	ObservedChange *writeMarker `json:"observed_change,omitempty"`
}

type writeMarker struct {
	EventSeq           int64  `json:"event_seq,omitempty"`
	AtMS               int64  `json:"at_ms,omitempty"`
	SecondsFromCreated *int64 `json:"seconds_from_created,omitempty"`
	Source             string `json:"source"`
}

type usageTokens struct {
	InputTokens           *int64   `json:"input_tokens"`
	CachedInputTokens     *int64   `json:"cached_input_tokens"`
	UncachedInputTokens   *int64   `json:"uncached_input_tokens"`
	CacheHitRate          *float64 `json:"cache_hit_rate"`
	OutputTokens          *int64   `json:"output_tokens"`
	ReasoningOutputTokens *int64   `json:"reasoning_output_tokens,omitempty"`
	TotalTokens           *int64   `json:"total_tokens"`
}

type requestUsageSample struct {
	EventSeq               int64    `json:"event_seq"`
	AtMS                   int64    `json:"at_ms"`
	Turn                   int      `json:"turn_ordinal,omitempty"`
	InputTokens            *int64   `json:"input_tokens"`
	CachedInputTokens      *int64   `json:"cached_input_tokens"`
	UncachedInputTokens    *int64   `json:"uncached_input_tokens"`
	CacheHitRate           *float64 `json:"cache_hit_rate"`
	OutputTokens           *int64   `json:"output_tokens"`
	ReasoningOutputTokens  *int64   `json:"reasoning_output_tokens,omitempty"`
	TotalTokens            *int64   `json:"total_tokens"`
	InputDeltaFromPrevious *int64   `json:"input_delta_from_previous"`
}

type compactionChange struct {
	EventSeq   int64        `json:"event_seq"`
	AtMS       int64        `json:"at_ms"`
	Before     *usageTokens `json:"before"`
	After      *usageTokens `json:"after"`
	InputDelta *int64       `json:"input_delta"`
}

type usageInsights struct {
	Updates            int                  `json:"usage_updates"`
	DuplicateUpdates   int                  `json:"duplicate_usage_updates"`
	MissingLastUpdates int                  `json:"missing_last_usage_updates"`
	RequestSamples     []requestUsageSample `json:"request_samples,omitempty"`
	DroppedSamples     int                  `json:"dropped_request_samples,omitempty"`
	PeakInputEventSeq  *int64               `json:"peak_input_event_seq,omitempty"`
	LatestThreadTotal  *usageTokens         `json:"latest_thread_total_snapshot"`
	Compactions        int                  `json:"compaction_events"`
	CompactionChanges  []compactionChange   `json:"compaction_changes,omitempty"`
	DroppedCompactions int                  `json:"dropped_compaction_changes,omitempty"`
}

type lineRange struct {
	Start int64 `json:"start_line"`
	End   int64 `json:"end_line"`
}

type fileReadStat struct {
	FileID                 string      `json:"file_id"`
	Reads                  int         `json:"reads"`
	RepeatedReads          int         `json:"repeated_reads"`
	OverlappingRereads     int         `json:"overlapping_rereads"`
	SegmentedReads         int         `json:"segmented_reads"`
	UnknownRangeReads      int         `json:"unknown_range_reads"`
	RangeTrackingSaturated bool        `json:"range_tracking_saturated,omitempty"`
	EventSeqs              []int64     `json:"event_seqs"`
	Ranges                 []lineRange `json:"ranges,omitempty"`
}

type unparsedRead struct {
	EventSeq int64  `json:"event_seq"`
	Reason   string `json:"reason"`
}

type fileReadInsights struct {
	ReadCommands        int            `json:"read_commands"`
	DistinctFiles       int            `json:"distinct_files"`
	RepeatedFileReads   int            `json:"repeated_file_reads"`
	OverlappingRereads  int            `json:"overlapping_rereads"`
	SegmentedReads      int            `json:"segmented_reads"`
	UnknownRangeRereads int            `json:"unknown_range_rereads"`
	UnparsedReadEvents  int            `json:"unparsed_read_events"`
	Unparsed            []unparsedRead `json:"unparsed,omitempty"`
	DroppedFiles        int            `json:"dropped_files"`
	Files               []fileReadStat `json:"files"`
}

type fileReadState struct {
	index            int
	unknownRangeSeen bool
	rangeSaturated   bool
}

type readAction struct {
	path     string
	rng      lineRange
	hasRange bool
}

type failureGroup struct {
	Count     int     `json:"count"`
	EventSeqs []int64 `json:"event_seqs,omitempty"`
}

type failureInsights struct {
	ToolFailures          int                      `json:"tool_failures"`
	ToolPermissionDenied  int                      `json:"tool_permission_denied"`
	InteractionDenials    int                      `json:"interaction_denials"`
	RuntimeDisconnects    int                      `json:"runtime_disconnects"`
	RuntimeDisconnectSeqs []int64                  `json:"runtime_disconnect_event_seqs,omitempty"`
	ByClass               map[string]int           `json:"by_class,omitempty"`
	ByTool                map[string]int           `json:"by_tool,omitempty"`
	Groups                map[string]*failureGroup `json:"groups,omitempty"`
	DroppedGroups         int                      `json:"dropped_failure_groups,omitempty"`
}

type runtimeCapabilityInsights struct {
	Sandbox               *string  `json:"sandbox,omitempty"`
	ApprovalPolicy        *string  `json:"approval_policy,omitempty"`
	ModelContextWindow    *int64   `json:"model_context_window,omitempty"`
	ProvidedTools         []string `json:"provided_tools"`
	ProvidedToolsReported bool     `json:"provided_tools_reported"`
}

type capabilityInsights struct {
	Runtime              runtimeCapabilityInsights `json:"runtime_reported"`
	Invoked              map[string]int            `json:"invoked,omitempty"`
	Completed            map[string]int            `json:"completed,omitempty"`
	Succeeded            map[string]int            `json:"succeeded,omitempty"`
	CompletedUnknownExit map[string]int            `json:"completed_with_unknown_exit,omitempty"`
}

type declaredCapabilitySnapshot struct {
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

func snapshotDeclaredCapabilities(permission string) *declaredCapabilitySnapshot {
	if permission != "read-only" && permission != "workspace-write" {
		return nil
	}
	var catalog struct {
		Models []struct {
			ShellType        string `json:"shell_type"`
			TruncationPolicy struct {
				Mode  string `json:"mode"`
				Limit int64  `json:"limit"`
			} `json:"truncation_policy"`
			ContextWindow             int64   `json:"context_window"`
			MaxContextWindow          int64   `json:"max_context_window"`
			EffectiveContextWindowPct int     `json:"effective_context_window_percent"`
			ApplyPatchToolType        *string `json:"apply_patch_tool_type"`
		} `json:"models"`
	}
	if json.Unmarshal(workerModelCatalog(permission), &catalog) != nil || len(catalog.Models) == 0 {
		return nil
	}
	m := catalog.Models[0]
	out := &declaredCapabilitySnapshot{
		Source: "workerModelCatalog(permission) snapshot captured at task start",
		Shell:  m.ShellType, NativePatch: m.ApplyPatchToolType != nil,
		ContextWindow: m.ContextWindow, MaxContextWindow: m.MaxContextWindow,
		EffectiveContextPercent: m.EffectiveContextWindowPct,
		EffectiveContextTokens:  m.ContextWindow * int64(m.EffectiveContextWindowPct) / 100,
		TruncationMode:          m.TruncationPolicy.Mode, TruncationLimitTokens: m.TruncationPolicy.Limit,
	}
	if m.ApplyPatchToolType != nil {
		v := *m.ApplyPatchToolType
		out.NativePatchType = &v
	}
	return out
}

func (d *debugTrace) captureDeclared(permission string) {
	if d == nil {
		return
	}
	ins := d.ensureInsights()
	if ins.Declared != nil {
		return
	}
	ins.Declared = snapshotDeclaredCapabilities(permission)
}

var (
	sedRangeRE = regexp.MustCompile(`sed\s+-n\s+['"]?(\d{1,9})\s*,\s*(\d{1,9})\s*p`)
	sedLineRE  = regexp.MustCompile(`sed\s+-n\s+['"]?(\d{1,9})\s*p`)
	headRE     = regexp.MustCompile(`\bhead\s+(?:-n\s*)?(\d{1,9})\b`)
	firstRE    = regexp.MustCompile(`(?:^|[\s"'])(?:-totalcount|-head|-first)\s+(\d{1,9})\b`)
	skipRE     = regexp.MustCompile(`(?:^|[\s"'])(?:-skip)\s+(\d{1,9})\b`)
	awkRE      = regexp.MustCompile(`nr\s*>=\s*(\d{1,9})[^0-9]{1,40}nr\s*<=\s*(\d{1,9})`)
	truncateRE = regexp.MustCompile(`(?i)(?:\b(?:output\s+truncated|truncated\s+(?:output|after|at|from)|tokens?\s+truncated|chars?\s+truncated|bytes?\s+truncated|lines?\s+omitted)\b|\[[^\]\n]{0,80}truncat[^\]\n]{0,80}\]|<[^>\n]{0,80}truncat[^>\n]{0,80}>|\.\.\.[^\n]{0,80}truncat[^\n]{0,80}\.\.\.|…[^\n]{0,80}truncat[^\n]{0,80}…|(?:^|\n)\s*(?:\.\.\.|…)?\s*truncated\s*(?:\n|$))`)
)

func (d *debugTrace) ensureInsights() *traceInsights {
	if d == nil {
		return nil
	}
	if d.Insights == nil {
		d.Insights = &traceInsights{Version: traceInsightsVersion}
	}
	ins := d.Insights
	if ins.Version == 0 {
		ins.Version = traceInsightsVersion
	}
	if d.Mode == "full" {
		if ins.Output.LargestOperations == nil {
			ins.Output.LargestOperations = []outputOperation{}
		}
		if ins.Usage.RequestSamples == nil {
			ins.Usage.RequestSamples = []requestUsageSample{}
		}
		if ins.Usage.CompactionChanges == nil {
			ins.Usage.CompactionChanges = []compactionChange{}
		}
		if ins.FileReads.Files == nil {
			ins.FileReads.Files = []fileReadStat{}
		}
	}
	return ins
}

func (ins *traceInsights) basicSnapshot() *traceInsights {
	if ins == nil {
		return nil
	}
	out := &traceInsights{
		Version: ins.Version, Declared: ins.Declared, BeforeByKind: ins.BeforeByKind,
		Output: ins.Output, Usage: ins.Usage, Failures: ins.Failures,
		Capabilities: ins.Capabilities, Duplicate: ins.Duplicate, IDSaturated: ins.IDSaturated,
	}
	out.Output.LargestOperations = nil
	out.Usage.RequestSamples = nil
	out.Usage.DroppedSamples = 0
	out.Usage.PeakInputEventSeq = nil
	out.Usage.CompactionChanges = nil
	out.Usage.DroppedCompactions = 0
	out.FileReads = fileReadInsights{}
	out.Failures.Groups = nil
	out.Failures.RuntimeDisconnectSeqs = nil
	out.Failures.DroppedGroups = 0
	if m := ins.FirstWrite.Attempt; m != nil {
		c := *m
		c.EventSeq, c.AtMS = 0, 0
		out.FirstWrite.Attempt = &c
	}
	if m := ins.FirstWrite.ObservedChange; m != nil {
		c := *m
		c.EventSeq, c.AtMS = 0, 0
		out.FirstWrite.ObservedChange = &c
	}
	return out
}

func (ins *traceInsights) initWorking() {
	if ins.seenStarts == nil {
		ins.seenStarts = map[string]bool{}
	}
	if ins.seenCompletions == nil {
		ins.seenCompletions = map[string]bool{}
	}
	if ins.seenInvocations == nil {
		ins.seenInvocations = map[string]bool{}
	}
	if ins.seenCompactions == nil {
		ins.seenCompactions = map[string]bool{}
	}
	if ins.fileStates == nil {
		ins.fileStates = map[string]*fileReadState{}
	}
}

func nonnegInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), n >= 0
	case int64:
		return n, n >= 0
	case float64:
		if n < 0 || n >= 1<<53 || n != float64(int64(n)) {
			return 0, false
		}
		return int64(n), true
	}
	return 0, false
}

func signedInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		if n < -(1<<53) || n >= 1<<53 || n != float64(int64(n)) {
			return 0, false
		}
		return int64(n), true
	}
	return 0, false
}

func optionalNonnegInt(o obj, keys ...string) *int64 {
	if o == nil {
		return nil
	}
	for _, key := range keys {
		if v, ok := nonnegInt(o[key]); ok {
			return int64Pointer(v)
		}
	}
	return nil
}

func int64Pointer(v int64) *int64 { return &v }

func intPointer(v int) *int { return &v }

func boolPointer(v bool) *bool { return &v }

func safeCommandKind(kind string) string {
	switch kind {
	case "read", "search", "listFiles", "test", "build", "check", "format", "write", "other":
		return kind
	}
	return "other"
}

func safeFailureClass(class, status string) string {
	switch class {
	case "permission_denied", "tool_missing", "path_missing", "build_failed", "test_failed",
		"timeout", "shell_disabled", "invalid_patch_argument", "unknown", "other":
		return class
	case "":
		if status == "declined" || status == "denied" {
			return "permission_denied"
		}
		return "unknown"
	}
	return "other"
}

func safeStatus(status string) string {
	switch status {
	case "completed", "failed", "declined", "denied", "interrupted":
		return status
	}
	return ""
}

func toolCapabilityName(typ string) string {
	switch typ {
	case "commandExecution":
		return "shell"
	case "fileChange":
		return "native_patch"
	case "mcpToolCall":
		return "mcp_tool"
	}
	return ""
}

func normalizeFingerprint(fp string) string {
	if len(fp) == 24 {
		valid := true
		for _, c := range fp {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				valid = false
				break
			}
		}
		if valid {
			return fp
		}
	}
	sum := sha256.Sum256([]byte(fp))
	return hex.EncodeToString(sum[:12])
}

func isWriteAttempt(it obj) bool {
	if it == nil {
		return false
	}
	if str(it, "type") == "fileChange" {
		return true
	}
	if actionWrite(it) {
		return true
	}
	if safeCommandKind(commandKind(it)) == "write" {
		return true
	}
	command := str(it, "command")
	texts := []string{command}
	if inner, ok := unwrappedCommand(command); ok && inner != "" && inner != command {
		texts = append(texts, inner)
	}
	for _, text := range texts {
		cmd := " " + strings.ToLower(text) + " "
		for _, marker := range []string{
			" set-content ", " add-content ", " out-file ", " apply_patch ",
			" sed -i", " perl -i", " tee ", " move-item ", " copy-item ",
			" remove-item ", " new-item ", " rm ", " mv ", " cp ", " touch ",
			" mkdir ", " git apply",
		} {
			if strings.Contains(cmd, marker) {
				return true
			}
		}
		if hasWriteRedirect(text) {
			return true
		}
	}
	return false
}

func hasWriteRedirect(cmd string) bool {
	var quote byte
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == '>' && (i+1 >= len(cmd) || cmd[i+1] != '&') {
			return true
		}
	}
	return false
}

func actionWrite(it obj) bool {
	actions, _ := it["commandActions"].([]any)
	for _, raw := range actions {
		a, _ := raw.(obj)
		switch str(a, "type") {
		case "write", "edit", "delete":
			return true
		}
	}
	return false
}

func parseUsageTokens(v obj) (usageTokens, bool) {
	var u usageTokens
	known := false
	for _, field := range []struct {
		key string
		dst **int64
	}{
		{"inputTokens", &u.InputTokens},
		{"cachedInputTokens", &u.CachedInputTokens},
		{"outputTokens", &u.OutputTokens},
		{"reasoningOutputTokens", &u.ReasoningOutputTokens},
		{"totalTokens", &u.TotalTokens},
	} {
		if n, ok := nonnegInt(v[field.key]); ok {
			*field.dst = int64Pointer(n)
			known = true
		}
	}
	if !known {
		return usageTokens{}, false
	}
	return finishUsageTokens(u), true
}

func finishUsageTokens(u usageTokens) usageTokens {
	if u.InputTokens != nil && u.CachedInputTokens != nil && *u.CachedInputTokens <= *u.InputTokens {
		uncached := *u.InputTokens - *u.CachedInputTokens
		u.UncachedInputTokens = int64Pointer(uncached)
		if *u.InputTokens > 0 {
			rate := float64(*u.CachedInputTokens) / float64(*u.InputTokens)
			u.CacheHitRate = &rate
		}
	}
	return u
}

func cloneUsageTokens(u *usageTokens) *usageTokens {
	if u == nil {
		return nil
	}
	c := *u
	for _, p := range []**int64{&c.InputTokens, &c.CachedInputTokens, &c.UncachedInputTokens, &c.OutputTokens, &c.ReasoningOutputTokens, &c.TotalTokens} {
		if *p != nil {
			v := **p
			*p = int64Pointer(v)
		}
	}
	if c.CacheHitRate != nil {
		v := *c.CacheHitRate
		c.CacheHitRate = &v
	}
	return &c
}

func (d *debugTrace) elapsedSeconds(explicit *int64, atMS int64) *int64 {
	if explicit != nil {
		return int64Pointer(*explicit)
	}
	if d != nil && d.created > 0 {
		v := d.start.Unix() - d.created + atMS/1000
		if v < 0 {
			v = 0
		}
		return int64Pointer(v)
	}
	return nil
}

func (d *debugTrace) recordWriteAttempt(source string, seq, atMS int64, seconds *int64) {
	if d == nil {
		return
	}
	ins := d.ensureInsights()
	if ins.FirstWrite.Attempt != nil {
		return
	}
	elapsed := d.elapsedSeconds(seconds, atMS)
	if d.Mode != "full" {
		seq, atMS = 0, 0
	}
	ins.FirstWrite.Attempt = &writeMarker{
		EventSeq: seq, AtMS: atMS, SecondsFromCreated: elapsed, Source: source,
	}
}

func (d *debugTrace) recordObservedChange(source string, seq, atMS int64, seconds *int64) {
	if d == nil {
		return
	}
	ins := d.ensureInsights()
	if ins.FirstWrite.ObservedChange != nil {
		return
	}
	elapsed := d.elapsedSeconds(seconds, atMS)
	if d.Mode != "full" {
		seq, atMS = 0, 0
	}
	ins.FirstWrite.ObservedChange = &writeMarker{
		EventSeq: seq, AtMS: atMS, SecondsFromCreated: elapsed, Source: source,
	}
}

func (d *debugTrace) firstSeen(kind, id string) bool {
	if id == "" {
		return true
	}
	ins := d.ensureInsights()
	ins.initWorking()
	var seen *map[string]bool
	switch kind {
	case "start":
		seen = &ins.seenStarts
	case "completion":
		seen = &ins.seenCompletions
	case "compaction":
		seen = &ins.seenCompactions
	default:
		return true
	}
	if (*seen)[id] {
		return false
	}
	if len(*seen) >= maxTrackedItemIDs {
		ins.IDSaturated = true
		return true
	}
	(*seen)[id] = true
	return true
}

func (d *debugTrace) noteDuplicate() {
	if d == nil {
		return
	}
	d.ensureInsights().Duplicate++
}

func (d *debugTrace) noteInvocation(tool, id string) {
	if d == nil || tool == "" {
		return
	}
	ins := d.ensureInsights()
	ins.initWorking()
	if id != "" {
		if ins.seenInvocations[id] {
			return
		}
		if len(ins.seenInvocations) >= maxTrackedItemIDs {
			ins.IDSaturated = true
		} else {
			ins.seenInvocations[id] = true
		}
	}
	if ins.Capabilities.Invoked == nil {
		ins.Capabilities.Invoked = map[string]int{}
	}
	ins.Capabilities.Invoked[tool]++
}

func (d *debugTrace) recordToolResult(tool, id, status string, exit *int64, command bool) {
	if d == nil || tool == "" {
		return
	}
	d.noteInvocation(tool, id)
	if status != "completed" {
		return
	}
	ins := d.ensureInsights()
	if ins.Capabilities.Completed == nil {
		ins.Capabilities.Completed = map[string]int{}
	}
	ins.Capabilities.Completed[tool]++
	if command {
		if exit == nil {
			if ins.Capabilities.CompletedUnknownExit == nil {
				ins.Capabilities.CompletedUnknownExit = map[string]int{}
			}
			ins.Capabilities.CompletedUnknownExit[tool]++
			return
		}
		if *exit != 0 {
			return
		}
	}
	if ins.Capabilities.Succeeded == nil {
		ins.Capabilities.Succeeded = map[string]int{}
	}
	ins.Capabilities.Succeeded[tool]++
}

func safeSandbox(v any) string {
	raw := ""
	switch x := v.(type) {
	case obj:
		raw = str(x, "type")
	case string:
		raw = x
	}
	switch strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(raw), "-", ""), "_", "") {
	case "readonly":
		return "read-only"
	case "workspacewrite":
		return "workspace-write"
	case "dangerfullaccess":
		return "danger-full-access"
	case "":
		return ""
	}
	return "other"
}

func safeApproval(v any) string {
	raw, _ := v.(string)
	raw = strings.ToLower(raw)
	switch raw {
	case "untrusted", "on-request", "on-failure", "never":
		return raw
	case "":
		return ""
	}
	return "other"
}

func runtimeToolNames(res obj) ([]string, bool) {
	for _, key := range []string{"tools", "supportedTools", "experimentalSupportedTools", "experimental_supported_tools"} {
		raw, ok := res[key]
		if !ok {
			continue
		}
		var names []string
		other := false
		switch list := raw.(type) {
		case []any:
			for i, item := range list {
				if i >= 256 {
					break
				}
				name := ""
				switch v := item.(type) {
				case string:
					name = v
				case obj:
					name = str(v, "name")
					if name == "" {
						name = str(sub(v, "function"), "name")
					}
				}
				if known := knownToolName(name); known != "" {
					names = append(names, known)
				} else if safeIdentifier(name) {
					other = true
				}
			}
		case []string:
			for i, name := range list {
				if i >= 256 {
					break
				}
				if known := knownToolName(name); known != "" {
					names = append(names, known)
				} else if safeIdentifier(name) {
					other = true
				}
			}
		default:
			continue
		}
		if other {
			names = append(names, "other")
		}
		slices.Sort(names)
		names = slices.Compact(names)
		if len(names) > 64 {
			names = names[:64]
		}
		if names == nil {
			names = []string{}
		}
		return names, true
	}
	return nil, false
}

func knownToolName(name string) string {
	switch name {
	case "exec_command", "shell_command", "unified_exec", "shell", "write_stdin", "apply_patch",
		"read_file", "list_dir", "update_plan", "view_image", "request_user_input",
		"web_search", "image_generation", "js_repl", "grep", "glob", "write_file",
		"edit_file", "view_file", "terminal", "browser", "computer", "python", "notebook",
		"spawn_agent", "send_input", "wait", "close_agent",
		"list_mcp_resources", "read_mcp_resource", "list_mcp_resource_templates",
		"list_skills", "read_skill":
		return name
	}
	return ""
}

func safeIdentifier(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

func (d *debugTrace) runtime(res obj) {
	if d == nil || res == nil {
		return
	}
	ins := d.ensureInsights()
	if sandbox := safeSandbox(res["sandbox"]); sandbox != "" {
		v := sandbox
		ins.Capabilities.Runtime.Sandbox = &v
	}
	if approval := safeApproval(res["approvalPolicy"]); approval != "" {
		v := approval
		ins.Capabilities.Runtime.ApprovalPolicy = &v
	}
	for _, key := range []string{"modelContextWindow", "model_context_window"} {
		if n, ok := nonnegInt(res[key]); ok && n > 0 {
			v := n
			ins.Capabilities.Runtime.ModelContextWindow = &v
			break
		}
	}
	if tools, ok := runtimeToolNames(res); ok {
		ins.Capabilities.Runtime.ProvidedTools = tools
		ins.Capabilities.Runtime.ProvidedToolsReported = true
	}
}

func (d *debugTrace) recordUsage(last, total usageTokens, hasLast, hasTotal bool, seq, atMS int64) {
	if d == nil {
		return
	}
	ins := d.ensureInsights()
	ins.Usage.Updates++
	if hasTotal {
		v := cloneUsageTokens(&total)
		ins.Usage.LatestThreadTotal = v
	}
	if !hasLast {
		ins.Usage.MissingLastUpdates++
		return
	}
	key := encode([]any{ins.turn, last})
	if ins.usageSeen && key == ins.lastUsageKey {
		ins.Usage.DuplicateUpdates++
		return
	}
	if d.Mode != "full" {
		ins.lastUsageKey = key
		ins.lastUsage = nil
		ins.usageSeen = true
		ins.pendingCompactions = nil
		return
	}
	var delta *int64
	if ins.usageSeen && ins.lastUsage != nil && ins.lastUsage.InputTokens != nil && last.InputTokens != nil {
		v := *last.InputTokens - *ins.lastUsage.InputTokens
		delta = &v
	}
	sample := requestUsageSample{
		EventSeq: seq, AtMS: atMS, Turn: ins.turn,
		InputTokens: last.InputTokens, CachedInputTokens: last.CachedInputTokens,
		UncachedInputTokens: last.UncachedInputTokens, CacheHitRate: last.CacheHitRate,
		OutputTokens: last.OutputTokens, ReasoningOutputTokens: last.ReasoningOutputTokens,
		TotalTokens: last.TotalTokens, InputDeltaFromPrevious: delta,
	}
	if len(ins.Usage.RequestSamples) < maxUsageSamples {
		ins.Usage.RequestSamples = append(ins.Usage.RequestSamples, sample)
	} else {
		ins.Usage.DroppedSamples++
	}
	snapshot := cloneUsageTokens(&last)
	ins.lastUsageKey = key
	ins.lastUsage = snapshot
	ins.usageSeen = true
	for _, idx := range ins.pendingCompactions {
		if idx < 0 || idx >= len(ins.Usage.CompactionChanges) {
			continue
		}
		change := &ins.Usage.CompactionChanges[idx]
		change.After = cloneUsageTokens(snapshot)
		if change.Before != nil && change.Before.InputTokens != nil && snapshot.InputTokens != nil {
			v := *snapshot.InputTokens - *change.Before.InputTokens
			change.InputDelta = &v
		}
	}
	ins.pendingCompactions = nil
}

func (d *debugTrace) recordCompaction(seq, atMS int64) {
	if d == nil {
		return
	}
	ins := d.ensureInsights()
	ins.Usage.Compactions++
	if d.Mode != "full" {
		return
	}
	if len(ins.Usage.CompactionChanges) >= maxCompactionChanges {
		ins.Usage.DroppedCompactions++
		return
	}
	change := compactionChange{EventSeq: seq, AtMS: atMS, Before: cloneUsageTokens(ins.lastUsage)}
	idx := len(ins.Usage.CompactionChanges)
	ins.Usage.CompactionChanges = append(ins.Usage.CompactionChanges, change)
	ins.pendingCompactions = append(ins.pendingCompactions, idx)
}

func (d *debugTrace) recordToolFailure(tool, class, status string, seq int64) {
	if d == nil {
		return
	}
	ins := d.ensureInsights()
	class = safeFailureClass(class, status)
	ins.Failures.ToolFailures++
	if ins.Failures.ByClass == nil {
		ins.Failures.ByClass = map[string]int{}
	}
	ins.Failures.ByClass[class]++
	if ins.Failures.ByTool == nil {
		ins.Failures.ByTool = map[string]int{}
	}
	ins.Failures.ByTool[tool]++
	if class == "permission_denied" || status == "declined" || status == "denied" {
		ins.Failures.ToolPermissionDenied++
	}
	if d.Mode != "full" {
		return
	}
	if ins.Failures.Groups == nil {
		ins.Failures.Groups = map[string]*failureGroup{}
	}
	key := tool + "|" + class
	group := ins.Failures.Groups[key]
	if group == nil {
		if len(ins.Failures.Groups) >= maxFailureGroups {
			ins.Failures.DroppedGroups++
			return
		}
		group = &failureGroup{}
		ins.Failures.Groups[key] = group
	}
	group.Count++
	if len(group.EventSeqs) < maxFailureSeqs {
		group.EventSeqs = append(group.EventSeqs, seq)
	}
}

func (d *debugTrace) recordInteractionDenial(seq int64) {
	if d == nil {
		return
	}
	d.ensureInsights().Failures.InteractionDenials++
}

func (d *debugTrace) recordDisconnect(seq int64) {
	if d == nil {
		return
	}
	ins := d.ensureInsights()
	ins.Failures.RuntimeDisconnects++
	if seq > 0 && len(ins.Failures.RuntimeDisconnectSeqs) < maxFileEventSeqs {
		ins.Failures.RuntimeDisconnectSeqs = append(ins.Failures.RuntimeDisconnectSeqs, seq)
	}
}

func (d *debugTrace) recordBeforeKind(kind string) {
	if d == nil {
		return
	}
	ins := d.ensureInsights()
	if ins.BeforeByKind == nil {
		ins.BeforeByKind = map[string]int{}
	}
	ins.BeforeByKind[safeCommandKind(kind)]++
}

func explicitTruncated(it obj) *bool {
	if it == nil {
		return nil
	}
	for _, key := range []string{"truncated", "outputTruncated", "isTruncated"} {
		if v, ok := it[key].(bool); ok {
			return boolPointer(v)
		}
	}
	for _, key := range []string{"truncatedAfterLines", "truncated_after_lines"} {
		if n, ok := nonnegInt(it[key]); ok && n > 0 {
			return boolPointer(true)
		}
	}
	return nil
}

func detectTruncationMarker(output string) string {
	if output == "" {
		return "not_detected"
	}
	windows := []string{output}
	if len(output) > maxOutputScanBytes*2 {
		windows = []string{output[:maxOutputScanBytes], output[len(output)-maxOutputScanBytes:]}
	}
	for _, window := range windows {
		if truncateRE.MatchString(window) {
			return "detected"
		}
	}
	return "not_detected"
}

func (d *debugTrace) recordOutputAccounting(seq, atMS int64, kind, status string, output, toolResult *int64, marker string, truncated *bool,
	raw, model, wrapper, tokens *int64, elapsed *float64) {
	if d == nil {
		return
	}
	ins := d.ensureInsights()
	o := &ins.Output
	if output == nil {
		o.UnknownOutputCommands++
		o.TruncationUnknown++
	} else {
		o.ObservedBytes += *output
		o.ObservedOutputCommands++
		switch marker {
		case "detected":
			o.TruncationMarkerDetected++
		case "not_detected":
			o.TruncationMarkerNotDetected++
		default:
			o.TruncationUnknown++
		}
		if truncated != nil && *truncated {
			o.TruncatedCommands++
			o.TruncatedObservableBytes += *output
		}
	}
	if toolResult != nil {
		o.ObservableToolResultKnownSum += *toolResult
		o.ObservableToolResultKnownCommands++
	}
	if raw != nil {
		o.RawToolBytesKnownSum += *raw
		o.RawToolBytesKnownCommands++
	}
	if model != nil {
		o.ModelReceivedKnownSum += *model
		o.ModelReceivedKnownCommands++
	}
	if wrapper != nil {
		o.WrapperKnownSum += *wrapper
		o.WrapperKnownCommands++
	}
	if tokens != nil {
		o.OutputTokensKnownSum += *tokens
		o.OutputTokensKnownCommands++
	}
	if d.Mode != "full" || output == nil {
		return
	}
	op := outputOperation{
		EventSeq: seq, AtMS: atMS, CommandKind: safeCommandKind(kind), Status: safeStatus(status),
		ObservableBytes: output, ObservableToolResultBytes: toolResult, RawToolBytes: raw, TruncationMarker: marker, Truncated: truncated,
		ModelReceivedBytes: model, WrapperOverheadBytes: wrapper, OutputTokens: tokens, ElapsedMS: elapsed,
	}
	o.LargestOperations = append(o.LargestOperations, op)
	slices.SortFunc(o.LargestOperations, func(a, b outputOperation) int {
		if a.ObservableBytes == nil || b.ObservableBytes == nil {
			return 0
		}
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
	if len(o.LargestOperations) > maxOutputOperations {
		o.LargestOperations = o.LargestOperations[:maxOutputOperations]
	}
}

func fileReadID(salt []byte, rawPath, cwd string) string {
	return fileIDForNormalized(salt, normalizeReadPath(rawPath, cwd))
}

func fileIDForNormalized(salt []byte, norm string) string {
	if norm == "" {
		return ""
	}
	mac := hmac.New(sha256.New, salt)
	mac.Write([]byte("relayfinch/file-read/v1\x00"))
	mac.Write([]byte(norm))
	return hex.EncodeToString(mac.Sum(nil)[:12])
}

func normalizePathText(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, `"'`)
	s = strings.ReplaceAll(s, `\`, "/")
	if s == "" {
		return ""
	}
	return path.Clean(s)
}

func isAbsoluteSlashPath(p string) bool {
	return strings.HasPrefix(p, "/") || len(p) > 1 && p[1] == ':'
}

func relativeSlashPath(base, full string) (string, bool) {
	prefix := strings.TrimRight(base, "/") + "/"
	if base == "/" {
		prefix = "/"
	}
	matched := strings.HasPrefix(full, prefix)
	if runtime.GOOS == "windows" {
		matched = strings.HasPrefix(strings.ToLower(full), strings.ToLower(prefix))
	}
	if !matched || len(full) <= len(prefix) {
		return "", false
	}
	return full[len(prefix):], true
}

func normalizeReadPath(rawPath, cwd string) string {
	raw := normalizePathText(rawPath)
	if raw == "" {
		return ""
	}
	ws := normalizePathText(workspace)
	base := normalizePathText(cwd)
	if base == "" {
		base = ws
	}
	if base != "" && !isAbsoluteSlashPath(base) && ws != "" && isAbsoluteSlashPath(ws) {
		base = path.Join(ws, base)
	}
	full := raw
	if !isAbsoluteSlashPath(raw) && base != "" {
		full = path.Join(base, raw)
	} else {
		full = path.Clean(raw)
	}
	if ws != "" && isAbsoluteSlashPath(ws) {
		if rel, ok := relativeSlashPath(ws, full); ok {
			full = rel
		}
	}
	if runtime.GOOS == "windows" {
		full = strings.ToLower(full)
	}
	if full == "." || full == "" {
		return ""
	}
	return full
}

func actionLineRange(a obj) (lineRange, bool) {
	for _, pair := range [][2]string{{"startLine", "endLine"}, {"start_line", "end_line"}} {
		if s, ok := nonnegInt(a[pair[0]]); ok {
			if e, ok := nonnegInt(a[pair[1]]); ok && s >= 1 && e >= s && e <= 1_000_000_000 {
				return lineRange{Start: s, End: e}, true
			}
		}
	}
	if off, ok := nonnegInt(a["lineOffset"]); ok {
		if lim, ok := nonnegInt(a["lineLimit"]); ok && lim > 0 && off+lim <= 1_000_000_000 {
			return lineRange{Start: off + 1, End: off + lim}, true
		}
	}
	return lineRange{}, false
}

func parseCommandReadRange(command string) (lineRange, bool) {
	if command == "" {
		return lineRange{}, false
	}
	if len(command) > maxRangeCommandBytes {
		command = command[:maxRangeCommandBytes]
	}
	lower := strings.ToLower(command)
	valid := func(a, b int64) (lineRange, bool) {
		if a >= 1 && b >= a && b <= 1_000_000_000 {
			return lineRange{Start: a, End: b}, true
		}
		return lineRange{}, false
	}
	number := func(raw string) int64 {
		n, _ := strconv.ParseInt(raw, 10, 64)
		return n
	}
	if m := sedRangeRE.FindStringSubmatch(lower); m != nil {
		a, b := number(m[1]), number(m[2])
		return valid(a, b)
	}
	if m := sedLineRE.FindStringSubmatch(lower); m != nil {
		a := number(m[1])
		return valid(a, a)
	}
	if m := awkRE.FindStringSubmatch(lower); m != nil {
		a, b := number(m[1]), number(m[2])
		return valid(a, b)
	}
	if m := firstRE.FindStringSubmatch(lower); m != nil {
		limit := number(m[1])
		skip := int64(0)
		if sm := skipRE.FindStringSubmatch(lower); sm != nil {
			skip = number(sm[1])
		}
		return valid(skip+1, skip+limit)
	}
	if m := headRE.FindStringSubmatch(lower); m != nil {
		limit := number(m[1])
		return valid(1, limit)
	}
	return lineRange{}, false
}

func readActions(it obj) ([]readAction, bool) {
	actions, _ := it["commandActions"].([]any)
	var reads []readAction
	anyRead := false
	for _, raw := range actions {
		a, _ := raw.(obj)
		if str(a, "type") != "read" {
			continue
		}
		anyRead = true
		rng, hasRange := actionLineRange(a)
		reads = append(reads, readAction{path: str(a, "path"), rng: rng, hasRange: hasRange})
	}
	return reads, anyRead
}

func shellFields(command string) []string {
	if len(command) > maxRangeCommandBytes {
		command = command[:maxRangeCommandBytes]
	}
	var fields []string
	var current strings.Builder
	var quote byte
	flush := func() {
		if current.Len() > 0 {
			fields = append(fields, current.String())
			current.Reset()
		}
	}
	for i := 0; i < len(command); i++ {
		c := command[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			} else {
				current.WriteByte(c)
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case ' ', '\t', '\r', '\n':
			flush()
		case '|', ';', '>', '<', '&':
			flush()
			return fields
		default:
			current.WriteByte(c)
		}
	}
	flush()
	return fields
}

func shellExecutableName(token string) string {
	name := strings.ToLower(token)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimSuffix(name, ".exe")
}

func hasComplexShellSyntax(command string) bool {
	var quote byte
	for i := 0; i < len(command); i++ {
		c := command[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case ';', '\n', '\r', '`', '|', '&', '<', '>':
			return true
		case '$':
			if i+1 < len(command) && command[i+1] == '(' {
				return true
			}
		}
	}
	return false
}

func safeLiteralPath(p string) bool {
	if p == "" || len(p) > 2048 {
		return false
	}
	for _, c := range p {
		switch c {
		case 0, '\n', '\r', '$', '`', '*', '?', '|', ';', '&', '<', '>', '%', '~':
			return false
		}
	}
	return true
}

func singleLiteralPath(paths []string) (string, bool) {
	if len(paths) != 1 || !safeLiteralPath(paths[0]) {
		return "", false
	}
	return paths[0], true
}

func powerShellCommand(fields []string) (string, bool) {
	for i := 1; i < len(fields); i++ {
		low := strings.ToLower(fields[i])
		switch low {
		case "-encodedcommand", "-e", "-ec", "-file", "-f", "-workingdirectory", "-wd":
			return "", false
		case "-command", "-c":
			if i+1 >= len(fields) {
				return "", false
			}
			return strings.Join(fields[i+1:], " "), true
		}
		if strings.HasPrefix(low, "-command:") {
			inner := fields[i][len("-command:"):]
			if i+1 < len(fields) {
				inner += " " + strings.Join(fields[i+1:], " ")
			}
			inner = strings.TrimSpace(inner)
			if inner == "" {
				return "", false
			}
			return inner, true
		}
	}
	return "", false
}

func posixShellCommand(fields []string) (string, bool) {
	for i := 1; i < len(fields); i++ {
		token := fields[i]
		low := strings.ToLower(token)
		if token == "--" {
			return "", false
		}
		if low == "-o" || low == "-O" || low == "--rcfile" || low == "--init-file" {
			i++
			continue
		}
		if strings.HasPrefix(token, "-") {
			if !strings.HasPrefix(token, "--") && len(low) > 1 && strings.ContainsRune(low[1:], 'c') {
				if i+1 >= len(fields) {
					return "", false
				}
				return fields[i+1], true
			}
			continue
		}
		if strings.HasPrefix(token, "+") {
			continue
		}
		return "", false
	}
	return "", false
}

func unwrapPowerShellRead(fields []string, depth int) (string, bool) {
	inner, ok := powerShellCommand(fields)
	if !ok {
		return "", false
	}
	return simpleReadPathDepth(inner, depth+1)
}

func unwrapPosixShellRead(fields []string, depth int) (string, bool) {
	inner, ok := posixShellCommand(fields)
	if !ok {
		return "", false
	}
	return simpleReadPathDepth(inner, depth+1)
}

func unwrappedCommand(command string) (string, bool) {
	fields := shellFields(command)
	if len(fields) == 0 {
		return "", false
	}
	switch shellExecutableName(fields[0]) {
	case "pwsh", "powershell":
		return powerShellCommand(fields)
	case "bash", "sh", "zsh", "dash":
		return posixShellCommand(fields)
	}
	return command, true
}

func commandSegments(command string) []string {
	var segments []string
	var current strings.Builder
	var quote byte
	for i := 0; i < len(command); i++ {
		c := command[i]
		if quote != 0 {
			current.WriteByte(c)
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			current.WriteByte(c)
			continue
		}
		if c == ';' || c == '\n' || c == '\r' || c == '|' || c == '&' {
			if current.Len() > 0 {
				segments = append(segments, current.String())
				current.Reset()
			}
			continue
		}
		current.WriteByte(c)
	}
	if current.Len() > 0 {
		segments = append(segments, current.String())
	}
	return segments
}

func looksLikeReadCommand(command string) bool {
	inner, ok := unwrappedCommand(command)
	if !ok {
		return false
	}
	for _, segment := range commandSegments(inner) {
		fields := shellFields(segment)
		for len(fields) > 0 && strings.Contains(fields[0], "=") &&
			!strings.HasPrefix(fields[0], "=") && !strings.HasPrefix(fields[0], "-") {
			fields = fields[1:]
		}
		if len(fields) == 0 {
			continue
		}
		switch shellExecutableName(fields[0]) {
		case "get-content", "gc", "cat", "type", "sed", "head", "tail", "awk":
			return true
		}
	}
	return false
}

func simpleReadPath(command string) (string, bool) {
	return simpleReadPathDepth(command, 0)
}

func simpleReadPathDepth(command string, depth int) (string, bool) {
	if depth > 2 || command == "" || hasComplexShellSyntax(command) {
		return "", false
	}
	fields := shellFields(command)
	if len(fields) == 0 {
		return "", false
	}
	name := shellExecutableName(fields[0])
	switch name {
	case "pwsh", "powershell":
		return unwrapPowerShellRead(fields, depth)
	case "bash", "sh", "zsh", "dash":
		return unwrapPosixShellRead(fields, depth)
	}
	switch name {
	case "get-content", "gc", "cat", "type":
		var paths []string
		for i := 1; i < len(fields); i++ {
			token := fields[i]
			low := strings.ToLower(token)
			if strings.HasPrefix(low, "-path:") {
				paths = append(paths, token[len("-path:"):])
				continue
			}
			if low == "-path" || low == "-literalpath" || low == "-lp" || low == "-pspath" {
				if i+1 < len(fields) {
					i++
					paths = append(paths, fields[i])
				}
				continue
			}
			if strings.HasPrefix(low, "-") {
				switch low {
				case "-totalcount", "-head", "-first", "-skip", "-tail", "-encoding", "-delimiter", "-readcount",
					"-erroraction", "-ea", "-warningaction", "-wa", "-informationaction", "-infa",
					"-progressaction", "-outvariable", "-ov", "-pipelinevariable", "-pv", "-stream",
					"-filter", "-include", "-exclude", "-credential":
					i++
				}
				continue
			}
			if strings.Contains(token, ",") {
				return "", false
			}
			paths = append(paths, token)
		}
		return singleLiteralPath(paths)
	case "sed":
		var paths []string
		scriptSeen := false
		for i := 1; i < len(fields); i++ {
			low := strings.ToLower(fields[i])
			if strings.HasPrefix(low, "-") {
				if low == "-e" || low == "-f" {
					i++
					scriptSeen = true
				}
				continue
			}
			if !scriptSeen {
				scriptSeen = true
				continue
			}
			paths = append(paths, fields[i])
		}
		return singleLiteralPath(paths)
	case "head", "tail":
		var paths []string
		for i := 1; i < len(fields); i++ {
			token := fields[i]
			low := strings.ToLower(token)
			if strings.HasPrefix(low, "-") {
				if low == "-n" || low == "-c" {
					i++
				}
				continue
			}
			if _, err := strconv.Atoi(token); err == nil {
				continue
			}
			paths = append(paths, token)
		}
		return singleLiteralPath(paths)
	case "awk":
		var paths []string
		scriptSeen := false
		for i := 1; i < len(fields); i++ {
			token := fields[i]
			low := strings.ToLower(fields[i])
			if strings.HasPrefix(low, "-") {
				switch {
				case token == "-F" || token == "-v" || low == "--field-separator" || low == "--assign":
					i++
				case token == "-f" || low == "--file":
					i++
					scriptSeen = true
				}
				continue
			}
			if !scriptSeen {
				scriptSeen = true
				continue
			}
			paths = append(paths, fields[i])
		}
		return singleLiteralPath(paths)
	}
	return "", false
}

func rangesOverlap(a, b lineRange) bool {
	return a.Start <= b.End && b.Start <= a.End
}

func (ins *traceInsights) addRange(stat *fileReadStat, state *fileReadState, rng lineRange) {
	if state.rangeSaturated || len(stat.Ranges) >= maxFileRanges {
		state.rangeSaturated = true
		stat.RangeTrackingSaturated = true
		return
	}
	stat.Ranges = append(stat.Ranges, rng)
}

func (d *debugTrace) recordFileReads(it obj, kind string, salt []byte, seq, atMS int64) {
	if d == nil || d.Mode != "full" || it == nil {
		return
	}
	ins := d.ensureInsights()
	ins.initWorking()
	fr := &ins.FileReads
	reads, anyRead := readActions(it)
	if !anyRead {
		path, ok := simpleReadPath(str(it, "command"))
		if !ok {
			if kind != "read" && !looksLikeReadCommand(str(it, "command")) {
				return
			}
			fr.ReadCommands++
			fr.DistinctFiles = len(fr.Files)
			d.noteUnparsedRead(seq, "read_target_unparsed")
			return
		}
		reads = []readAction{{path: path}}
	}
	fr.ReadCommands++
	cmdRange, cmdHasRange := parseCommandReadRange(str(it, "command"))
	seen := map[string]bool{}
	unparsed := false
	for _, action := range reads {
		if action.path == "" {
			unparsed = true
			continue
		}
		norm := normalizeReadPath(action.path, str(it, "cwd"))
		if norm == "" || seen[norm] {
			if norm == "" {
				unparsed = true
			}
			continue
		}
		seen[norm] = true
		id := fileIDForNormalized(salt, norm)
		rng, hasRange := action.rng, action.hasRange
		if !hasRange && len(reads) == 1 && cmdHasRange {
			rng, hasRange = cmdRange, true
		}
		state := ins.fileStates[id]
		if state == nil {
			if len(fr.Files) >= maxTrackedFiles {
				fr.DroppedFiles++
				continue
			}
			state = &fileReadState{index: len(fr.Files)}
			ins.fileStates[id] = state
			fr.Files = append(fr.Files, fileReadStat{FileID: id, EventSeqs: []int64{}})
		}
		stat := &fr.Files[state.index]
		stat.Reads++
		if len(stat.EventSeqs) < maxFileEventSeqs {
			stat.EventSeqs = append(stat.EventSeqs, seq)
		}
		if stat.Reads == 1 {
			if hasRange {
				ins.addRange(stat, state, rng)
			} else {
				state.unknownRangeSeen = true
			}
			continue
		}
		fr.RepeatedFileReads++
		stat.RepeatedReads++
		switch {
		case !hasRange || state.unknownRangeSeen || state.rangeSaturated || stat.RangeTrackingSaturated:
			fr.UnknownRangeRereads++
			stat.UnknownRangeReads++
		default:
			overlap := false
			for _, old := range stat.Ranges {
				if rangesOverlap(old, rng) {
					overlap = true
					break
				}
			}
			if overlap {
				fr.OverlappingRereads++
				stat.OverlappingRereads++
			} else {
				fr.SegmentedReads++
				stat.SegmentedReads++
			}
		}
		if hasRange {
			ins.addRange(stat, state, rng)
		} else {
			state.unknownRangeSeen = true
		}
	}
	fr.DistinctFiles = len(fr.Files)
	if unparsed {
		d.noteUnparsedRead(seq, "file_path_unparsed")
	}
}

func (d *debugTrace) noteUnparsedRead(seq int64, reason string) {
	ins := d.ensureInsights()
	ins.FileReads.UnparsedReadEvents++
	if len(ins.FileReads.Unparsed) < maxUnparsedReads {
		ins.FileReads.Unparsed = append(ins.FileReads.Unparsed, unparsedRead{EventSeq: seq, Reason: reason})
	}
}

package collie

import (
	"context"
	"fmt"
	"log"
	"math"
	"regexp"
	"strings"
	"time"
)

// workerTurnBaseline records the transcript watermark before a worker's active
// turn so lastAssistant() and remote /api/panes/{id}/last never regurgitate a
// previous turn's final reply on resume or brief-drop.
type workerTurnBaseline struct {
	deliveredAt       time.Time
	lastTurnID        string
	lastAssistantAt   int64
	lastActivityAt    int64
	msgCount          int
	userCount         int
	rawAssistantCount int
	emptyAlerted      bool
	resumed           bool
}

func (b workerTurnBaseline) active() bool {
	return !b.deliveredAt.IsZero() || b.lastTurnID != "" || b.lastAssistantAt > 0 || b.lastActivityAt > 0 || b.msgCount > 0 || b.rawAssistantCount > 0 || b.resumed
}

// workerTurnActivity summarizes non-text transcript activity produced strictly
// after a worker's turn baseline (e.g. thinking or tool calls that ended with
// zero visible assistant text output).
type workerTurnActivity struct {
	hasActivity            bool
	hasUserTurn            bool
	hasBackground          bool
	hasForegroundAssistant bool
	bgNonExemptTools       int
	bgReplyOnly            bool
	thoughts               int
	tools                  int
	asks                   int
	rawAssistant           bool
	lastTool               string
	lastInterim            string
	latestTurnID           string
	latestAt               int64
	msgCount               int
	userCount              int
	rawAssistantCount      int
}

type workerTurnOutcome struct {
	summary              string
	foundNew             bool
	newTurnID            string
	newAssistantAt       int64
	hasTranscript        bool
	cleanLocalTranscript bool
	cleanLocalSummary    string
	txPostReportWorked   bool
	activity             workerTurnActivity
}

type pendingWorkerDelivery struct {
	deliveredAt     time.Time
	prompt          string
	paneID          string
	preUserCnt      int
	triggerIDs      []string
	attempts        int
	enterSent       bool
	emptyGraceUntil time.Time
}

const (
	defaultWorkerAckDelay             = 5 * time.Second
	defaultWorkerAckEmptyGrace        = 14 * time.Second
	defaultWorkerFlushGrace           = 350 * time.Millisecond
	defaultBypassBlockedGrace         = 28 * time.Second
	defaultPostReportCloseGrace       = 12 * time.Second
	defaultWorkerBridgeStaleThreshold = 30 * time.Second
	defaultWorkerBridgeEscCooldown    = 30 * time.Second

	postReportToolSkewMs      = 1500
	postReportParallelSkewMs  = 250
	postReportReportLookback  = 5000
	postReportLongToolMs      = 5000
	workerTurnSummaryMaxRunes = 16000
)

func (sp *Super) workerBridgeIdleThreshold() time.Duration {
	if sp != nil && sp.workerBridgeStaleThreshold > 0 {
		return sp.workerBridgeStaleThreshold
	}
	return defaultWorkerBridgeStaleThreshold
}

func (sp *Super) workerBridgeEscCooldownDuration() time.Duration {
	if sp != nil && sp.workerBridgeEscCooldown > 0 {
		return sp.workerBridgeEscCooldown
	}
	return defaultWorkerBridgeEscCooldown
}

// isBridgeOrACPWorkerKind strictly identifies workers managed by Collie's
// supervised bridge (`collie _bridge <kind>`, including Pi/ACP/Doubao/Cursor/OMP)
// or a local standalone ACP plugin. Native TUI engines (claude, codex, agy,
// shell, TUI plugins, unknown kinds) return false so idle-Esc self-heal never
// interrupts a live TUI shell command.
func isBridgeOrACPWorkerKind(s *Server, kind string) bool {
	k := normalizeRouterLiveKind(strings.ToLower(strings.TrimSpace(kind)))
	if k == "" {
		return false
	}
	if isBridgeKind(k) && k != windowsCodexKind {
		return true
	}
	if s != nil {
		if p := s.localStandalonePlugin(k); p != nil {
			return p.Protocol == "acp"
		}
	}
	return false
}

// screenBottomHasCleanBridgePrompt reports whether the pane shows an idle
// screen (no approval dialog, no active working cue, no background footer, no
// bare shell prompt) ending in a clean standalone `❯` bridge prompt line.
func screenBottomHasCleanBridgePrompt(screen string) bool {
	if !screenLooksIdle(screen) {
		return false
	}
	bottom := bottomNonEmptyLines(screen, 1)
	return len(bottom) == 1 && strings.TrimSpace(bottom[0]) == "❯"
}

// workerTranscriptMsgsSettled reports whether parsed local transcript messages
// prove the worker's latest turn has reached a terminal assistant/error reply
// with no running tool calls or unanswered asks remaining.
func workerTranscriptMsgsSettled(msgs []*Message, base workerTurnBaseline) bool {
	if len(msgs) == 0 {
		return false
	}
	lastUserIdx := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i] != nil && (msgs[i].Kind == "user" || msgs[i].Kind == "retry") {
			lastUserIdx = i
			break
		}
	}
	if lastUserIdx < 0 || len(msgs)-1 <= lastUserIdx {
		return false
	}
	for _, m := range msgs[lastUserIdx+1:] {
		if m == nil {
			continue
		}
		if m.Kind == "tool" && strings.EqualFold(strings.TrimSpace(m.Status), "running") {
			return false
		}
		if m.Kind == "ask" && strings.TrimSpace(m.Output) == "" {
			return false
		}
	}
	last := msgs[len(msgs)-1]
	if last == nil || last.Kind != "assistant" || last.Phase == "interim" {
		return false
	}
	if st := strings.ToLower(strings.TrimSpace(last.Status)); st == "running" {
		return false
	}
	if strings.TrimSpace(last.Text) == "" {
		return false
	}
	if base.active() {
		_, _, _, ok := selectAssistantAfterBaseline(msgs, base)
		return ok
	}
	return true
}

func (sp *Super) workerLocalTranscriptSettled(w *Worker, sess, paneID string, base workerTurnBaseline) bool {
	if sp == nil || sp.s == nil || w == nil || workerMachineID(w) != "" || !isHubLocalPane(paneID) {
		return false
	}
	txKind := sp.s.resolveTranscriptKind(w.Kind)
	localPane, _ := split(paneID)
	var txPath, txFormat string
	if sess != "" {
		txPath, txFormat = sp.s.findTranscript(txKind, "id", sess, localPane, w.Cwd)
	}
	if txPath == "" && localPane != "" {
		txPath, txFormat = sp.s.findTranscript(txKind, "", "", localPane, w.Cwd)
	}
	if txPath == "" {
		return false
	}
	tr := newTranscript(txPath, txFormat)
	tr.openTail()
	return workerTranscriptMsgsSettled(tr.view(), base)
}

// maybeSelfHealBridgeStaleWorking recovers bridge/ACP/Pi workers whose herdr
// pane stays stuck on "working" after the bridge already finished its turn:
// when herdr reports "working" past threshold while the pane sits statically
// at a clean bottom `❯` prompt AND the local transcript confirms the turn
// settled, send Esc so the idle bridge re-reports "idle" to herdr.
func (sp *Super) maybeSelfHealBridgeStaleWorking(ctx context.Context, obs workerObservation, w *Worker, a liveAgent, screen, screenHash string, now time.Time) bool {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || w == nil {
		return false
	}
	kind := firstNonEmpty(a.Kind, w.Kind)
	if a.Status != workerStatusWorking || a.Pane == "" || !isHubLocalPane(a.Pane) || workerMachineID(w) != "" {
		return false
	}
	if !isBridgeOrACPWorkerKind(sp.s, kind) {
		return false
	}
	if !screenBottomHasCleanBridgePrompt(screen) {
		sp.mu.Lock()
		delete(sp.workerBridgeIdleProbe, w.Name)
		sp.mu.Unlock()
		return false
	}

	threshold := sp.workerBridgeIdleThreshold()
	cooldown := sp.workerBridgeEscCooldownDuration()

	sp.mu.Lock()
	cur := sp.observedWorkerLocked(obs)
	if cur == nil || cur.Status != workerStatusWorking || sp.st.Settings.Paused {
		sp.mu.Unlock()
		return false
	}
	if _, pendingAck := sp.workerPendingAck[w.Name]; pendingAck {
		sp.mu.Unlock()
		return false
	}
	if sp.workerBridgeIdleProbe == nil {
		sp.workerBridgeIdleProbe = map[string]workerBridgeIdleState{}
	}
	probe := sp.workerBridgeIdleProbe[w.Name]
	if probe.paneID != a.Pane || probe.hash != screenHash {
		lastEsc := time.Time{}
		if probe.paneID == a.Pane {
			lastEsc = probe.lastEscAt
		}
		sp.workerBridgeIdleProbe[w.Name] = workerBridgeIdleState{
			paneID:    a.Pane,
			hash:      screenHash,
			since:     now,
			lastEscAt: lastEsc,
		}
		sp.mu.Unlock()
		return false
	}
	if now.Sub(probe.since) < threshold {
		sp.mu.Unlock()
		return false
	}
	if !probe.lastEscAt.IsZero() && now.Sub(probe.lastEscAt) < cooldown {
		sp.mu.Unlock()
		return false
	}
	base := sp.workerBaseline[w.Name]
	sess := firstNonEmpty(cur.Session, a.Session)
	snap := *cloneWorker(cur)
	sp.mu.Unlock()

	if !sp.workerLocalTranscriptSettled(&snap, sess, a.Pane, base) {
		return false
	}

	sp.mu.Lock()
	cur = sp.observedWorkerLocked(obs)
	if cur == nil || cur.Status != workerStatusWorking || sp.st.Settings.Paused {
		sp.mu.Unlock()
		return false
	}
	if _, pendingAck := sp.workerPendingAck[w.Name]; pendingAck {
		sp.mu.Unlock()
		return false
	}
	probe = sp.workerBridgeIdleProbe[w.Name]
	if probe.paneID != a.Pane || probe.hash != screenHash || now.Sub(probe.since) < threshold ||
		(!probe.lastEscAt.IsZero() && now.Sub(probe.lastEscAt) < cooldown) {
		sp.mu.Unlock()
		return false
	}
	probe.lastEscAt = now
	sp.workerBridgeIdleProbe[w.Name] = probe
	sp.mu.Unlock()

	if err := sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": a.Pane, "keys": []string{"esc"}}, nil); err != nil {
		log.Printf("worker %s: stale working self-heal Esc failed on %s: %v", w.Name, a.Pane, err)
		return false
	}
	log.Printf("worker %s: stale working self-heal on %s (%s): sent Esc to trigger idle re-report (static=%s)",
		w.Name, a.Pane, kind, now.Sub(probe.since).Round(time.Second))
	return true
}

// clipWorkerTurnSummary preserves up to workerTurnSummaryMaxRunes runes of a
// worker's final assistant reply verbatim so router deliveries (inline up to
// routerInlineDeliverSpillRunes, full via `collie show <trigger-id>`) never
// suffer pointerless hard truncation. Only genuinely huge outputs beyond the
// cap are trimmed on a UTF-8 rune boundary with an explicit recovery pointer.
func clipWorkerTurnSummary(raw, workerName, bin, transcriptPath string) string {
	text := strings.TrimSpace(strings.ToValidUTF8(raw, "\ufffd"))
	runes := []rune(text)
	if len(runes) <= workerTurnSummaryMaxRunes {
		return text
	}
	bin = orStr(strings.TrimSpace(bin), "collie")
	head := strings.TrimRight(string(runes[:workerTurnSummaryMaxRunes]), " \t\r\n")
	var ptrs []string
	if p := strings.TrimSpace(transcriptPath); p != "" {
		ptrs = append(ptrs, "transcript: "+p)
	}
	if name := strings.TrimSpace(workerName); name != "" {
		ptrs = append(ptrs, fmt.Sprintf("run `%s show --screen %s`", bin, name))
	}
	if len(ptrs) == 0 {
		return fmt.Sprintf("%s … [truncated at %d/%d runes]", head, workerTurnSummaryMaxRunes, len(runes))
	}
	return fmt.Sprintf("%s … [truncated at %d/%d runes; %s]", head, workerTurnSummaryMaxRunes, len(runes), strings.Join(ptrs, " or "))
}

func (sp *Super) bypassBlockedGrace() time.Duration {
	if sp != nil && sp.bypassBlockedGraceOverride > 0 {
		return sp.bypassBlockedGraceOverride
	}
	return defaultBypassBlockedGrace
}

func (sp *Super) postReportCloseGrace() time.Duration {
	if sp != nil && sp.workerReportCloseGrace > 0 {
		return sp.workerReportCloseGrace
	}
	return defaultPostReportCloseGrace
}

var (
	// collieReportCmdRe matches a shell invocation of `collie report` in
	// command position (start of command, after shell operators, optional env
	// assignments, `env [-i|-0|-u VAR|-C DIR|-- ...]`, `sh -c`, or WSL
	// PowerShell bridge) so commands like `git grep "collie report"` are not
	// mistaken for a report call.
	collieReportCmdRe = regexp.MustCompile(
		`(?i)(?:^|[;&|\n]\s*|\b(?:ba|z|da)?sh\s+-[a-z]*c\s+["']?|\bwsl\.exe\b[^\n]*?\s)(?:(?:["']?[A-Za-z_][A-Za-z0-9_]*=(?:'[^']*'|"[^"]*"|[^\s"']*)["']?\s+)*(?:(?:[^\s"'` + "`" + `;&|]*[/\\])?env\s+(?:(?:-(?:[i0v]*[uC](?:(?:'[^']*'|"[^"]*"|\S+)|\s+(?:'[^']*'|"[^"]*"|\S+))|[i0v]+)?|--(?:ignore-environment|null|(?:unset|chdir)(?:=(?:'[^']*'|"[^"]*"|\S+)|\s+(?:'[^']*'|"[^"]*"|\S+))))\s+)*(?:--\s+)?)?(?:["']?[A-Za-z_][A-Za-z0-9_]*=(?:'[^']*'|"[^"]*"|[^\s"']*)["']?\s+)*)["']?(?:[^\s"'` + "`" + `;&|]*[/\\])?collie(?:\.exe)?["']?(?:\s+--?[a-z0-9-]+(?:=\S+|\s+\S+)?)*\s+report(?:\s|$)`,
	)
	screenPlanToolRe    = regexp.MustCompile(`(?i)^[•●⏺✓✔✗✘✖]\s+(?:update_steps|todowrite|todo_write|update_plan|taskstop|task_stop)\s*[:(]`)
	screenToolDigitsRe  = regexp.MustCompile(`\d+`)
	trustTrailingBaseRe = regexp.MustCompile(`/([^/\n]+?)/?[ \t\f\r]*$`)
)

// isCollieReportHelpTail reports whether the argument tail immediately
// following `collie ... report` is a help probe (`-h` or `--help`) before any
// quoted/positional report body, heredoc, or shell operator.
func isCollieReportHelpTail(tail string) bool {
	if tail == "" {
		return false
	}
	// Stop at the end of this simple command (newline, shell operators, heredoc).
	end := len(tail)
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(tail); i++ {
		c := tail[i]
		if escaped {
			escaped = false
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '\\':
			escaped = true
		case '\n', ';', '|', '&':
			end = i
		case '<':
			if i+1 < len(tail) && tail[i+1] == '<' {
				end = i
			}
		}
		if end != len(tail) {
			break
		}
	}
	seg := strings.TrimSpace(tail[:end])
	if seg == "" {
		return false
	}
	fields := strings.Fields(seg)
	skipNext := false
	for _, tok := range fields {
		if skipNext {
			skipNext = false
			continue
		}
		if tok == "--" {
			return false
		}
		if strings.HasPrefix(tok, "'") || strings.HasPrefix(tok, `"`) {
			return false
		}
		// Strip trailing shell-wrapper quote or TUI header parenthesis
		// (e.g. `bash -lc "collie report --help"` or `⏺ Bash(collie report --help)`).
		cleanTok := strings.TrimRight(tok, `"'`)
		cleanTok = strings.TrimRight(cleanTok, `)`)
		cleanTok = strings.TrimRight(cleanTok, `"'`)
		if isCollieReportHelpToken(cleanTok) {
			return true
		}
		if cleanTok == "--worker" || cleanTok == "-worker" {
			skipNext = true
			continue
		}
		if strings.HasPrefix(cleanTok, "-") && cleanTok != "-" {
			continue
		}
		// First unquoted positional token (or "-" stdin marker) starts the report text.
		return false
	}
	return false
}

// isCollieReportHelpToken reports whether a CLI flag token is a help flag
// (`-h`, `--help`, `-help`) or an ellipsis-truncated flag prefix that could
// represent one (e.g. `-…`, `--…`, `--h…`, `--he…`, `--hel…`, `-h…`, `-he…`,
// `-hel…`, and their `...` variants). Bare `…`/`...` or non-help flags like
// `--done…` / `--worker=…` return false so narrow-screen truncated real reports
// remain recognized.
func isCollieReportHelpToken(tok string) bool {
	switch tok {
	case "-h", "--help", "-help":
		return true
	}
	var stem string
	switch {
	case strings.HasSuffix(tok, "…"):
		stem = strings.TrimSuffix(tok, "…")
	case strings.HasSuffix(tok, "..."):
		stem = strings.TrimSuffix(tok, "...")
	default:
		return false
	}
	if stem == "" {
		return false
	}
	return strings.HasPrefix("--help", stem) || strings.HasPrefix("-help", stem)
}

// isStandaloneCollieReportHelpOutput reports whether a tool's output consists
// only of `collie report` CLI usage/help text without a successful report reply.
func isStandaloneCollieReportHelpOutput(out string) bool {
	t := strings.TrimSpace(out)
	if t == "" {
		return false
	}
	low := strings.ToLower(t)
	if !strings.HasPrefix(low, "usage of report:") && !strings.HasPrefix(low, "usage: collie report") {
		return false
	}
	if strings.Contains(low, `"ok":true`) || strings.Contains(low, `"ok": true`) {
		return false
	}
	for _, line := range strings.Split(low, "\n") {
		if strings.TrimSpace(line) == "ok" {
			return false
		}
	}
	return true
}

// matchesCollieReportInvocation reports whether s contains at least one
// non-help `collie ... report` command invocation.
func matchesCollieReportInvocation(s string) bool {
	if s == "" {
		return false
	}
	locs := collieReportCmdRe.FindAllStringIndex(s, -1)
	for _, loc := range locs {
		if !isCollieReportHelpTail(s[loc[1]:]) {
			return true
		}
	}
	return false
}

func isCommandTool(m *Message) bool {
	if m == nil || m.Kind != "tool" {
		return false
	}
	cat := m.Category
	if cat == "" {
		cat = toolCategory(m.Name, m.Subagent)
	}
	return cat == "" || cat == "command"
}

func isCollieReportTool(m *Message) bool {
	if !isCommandTool(m) {
		return false
	}
	if isStandaloneCollieReportHelpOutput(m.Output) {
		return false
	}
	for _, s := range []string{m.Detail, m.Input, m.Summary} {
		if matchesCollieReportInvocation(s) {
			return true
		}
	}
	return false
}

func toolDistanceToReportMs(m *Message, reportMs int64) int64 {
	if m == nil || m.StartedAt <= 0 {
		return math.MaxInt64
	}
	endAt := m.StartedAt
	if m.DurationMs > 0 && !m.settledAtTurnEnd {
		endAt += m.DurationMs
	}
	if reportMs < m.StartedAt {
		return m.StartedAt - reportMs
	}
	if reportMs > endAt {
		return reportMs - endAt
	}
	return 0
}

func isDirectReportNearMs(m *Message, reportMs int64) bool {
	return m != nil && m.Kind == "tool" && m.StartedAt > 0 &&
		m.StartedAt <= reportMs+postReportToolSkewMs &&
		m.StartedAt >= reportMs-postReportReportLookback &&
		(m.settledAtTurnEnd || m.DurationMs == 0 || m.StartedAt+m.DurationMs >= reportMs-postReportToolSkewMs) &&
		isCollieReportTool(m)
}

// isSubstantiveParallelPostReportTool reports whether a sibling tool emitted
// alongside `collie report` performs a substantive mutation (edit/write) or
// ended in an error/failed/interrupted/canceled state so the parallel-cleanup
// skew never swallows real changes or failures.
func isSubstantiveParallelPostReportTool(m *Message) bool {
	if m == nil || m.Kind != "tool" {
		return false
	}
	if m.Error {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(m.Status)) {
	case "error", "failed", "interrupted", "canceled", "cancelled":
		return true
	}
	if m.Diff != "" || m.DiffStat != nil {
		return true
	}
	cat := strings.ToLower(strings.TrimSpace(m.Category))
	if cat == "" {
		cat = toolCategory(m.Name, m.Subagent)
	}
	switch cat {
	case "edit", "write", "delete", "move":
		return true
	}
	return false
}

// isToolStrictlyAfterDirectReport distinguishes a genuine sequential
// post-report tool call from a same-batch parallel tool call emitted in the
// same assistant step as `collie report`. Same-batch parallel calls start at
// reportTool's timestamp (within dispatch jitter) or while reportTool is still
// executing; long-running or still-running parallel tools are already caught
// separately by postReportLongToolMs and Status=="running", while same-batch
// substantive writes/edits or errored/failed tools still wake Router.
func isToolStrictlyAfterDirectReport(m, reportTool *Message) bool {
	if m == nil || reportTool == nil || m.StartedAt <= 0 || reportTool.StartedAt <= 0 {
		return false
	}
	if isSubstantiveParallelPostReportTool(m) {
		return true
	}
	if m.StartedAt <= reportTool.StartedAt+postReportParallelSkewMs {
		return false
	}
	if !reportTool.settledAtTurnEnd && reportTool.DurationMs > 0 && m.StartedAt < reportTool.StartedAt+reportTool.DurationMs {
		return false
	}
	return true
}

func hasTimestampedReportAnchorBefore(prefix []*Message, reportMs int64) bool {
	for _, m := range prefix {
		if m == nil || m.StartedAt <= 0 {
			continue
		}
		if m.StartedAt >= reportMs || (!m.settledAtTurnEnd && m.DurationMs > 0 && m.StartedAt+m.DurationMs >= reportMs) {
			return true
		}
		if isDirectReportNearMs(m, reportMs) {
			return true
		}
	}
	return false
}

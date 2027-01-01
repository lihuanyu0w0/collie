package collie

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Collie's memory is a directory, split by kind so that each session loads
// only what it needs: standing instructions, an index of notes, an index of
// open tasks, and what it recently said. Individual notes and task files are
// read on demand.

const memoryLayout = `instructions.md: rules and prefs, messages.md: recent
notes/index.md, notes/<topic>.md <=12 KB, archive to notes/archive/<topic>-history.md
tasks/index.md, tasks/<slug>.md <=4 KB, [x] [~] [ ], close to tasks/done/
okr.md on demand, archive to okr-done.md`

const (
	tasksIndexFile      = "index.md"
	tasksIndexRelPath   = "tasks/index.md"
	taskFileBudget      = 4 << 10  // 4 KB per open memory/tasks/<slug>.md
	noteFileBudget      = 16 << 10 // 16 KB per top-level memory/notes/<topic>.md
	taskIndexGoalRunes  = 120
	taskIndexPtrRunes   = 240
	taskIndexNextRunes  = 160
	dreamVolumePrefix   = "Memory volume:"
	dreamVolumePrefixZH = "记忆体积："
)

func (sp *Super) memDir() string { return filepath.Join(sp.routerDir(), "memory") }

// resolvedRouterDir returns the cleaned, symlink-resolved path of the router
// working directory when sp.dir is configured, or "" when sp.dir is empty.
func (sp *Super) resolvedRouterDir() string {
	if sp == nil || strings.TrimSpace(sp.dir) == "" {
		return ""
	}
	rdir := filepath.Clean(sp.routerDir())
	if res, err := filepath.EvalSymlinks(rdir); err == nil && strings.TrimSpace(res) != "" {
		return filepath.Clean(res)
	}
	if res, err := filepath.EvalSymlinks(filepath.Clean(sp.dir)); err == nil && strings.TrimSpace(res) != "" {
		return filepath.Join(filepath.Clean(res), "router")
	}
	return rdir
}

// resolvedMemDir returns the cleaned, symlink-resolved path of the router's
// memory directory (<routerDir>/memory), or "" when sp.dir is empty.
func (sp *Super) resolvedMemDir() string {
	rdir := sp.resolvedRouterDir()
	if rdir == "" {
		return ""
	}
	mdir := filepath.Join(rdir, "memory")
	if res, err := filepath.EvalSymlinks(mdir); err == nil && strings.TrimSpace(res) != "" {
		return filepath.Clean(res)
	}
	return mdir
}

// routerMemDisplayDir returns a compact, host-generic display path for
// ROUTER.md (e.g. "~/.collie/router/memory" or "router/memory").
func (sp *Super) routerMemDisplayDir() string {
	if sp == nil || strings.TrimSpace(sp.dir) == "" {
		return "router/memory"
	}
	m := filepath.ToSlash(filepath.Clean(sp.memDir()))
	if sp.s != nil && strings.TrimSpace(sp.s.home) != "" {
		m = sp.s.tilde(m)
	}
	return m
}

// ensureMemory creates the skeleton (keeping whatever is there) and refreshes messages.md.
func (sp *Super) ensureMemory() {
	dir := sp.memDir()
	os.MkdirAll(filepath.Join(dir, "notes"), 0o700)
	os.MkdirAll(filepath.Join(dir, "tasks", "done"), 0o700)
	seed := map[string]string{
		"instructions.md":  "# Instructions from the human\n",
		"notes/index.md":   "# Notes\n\nOne line per file in this folder.\n",
		"tasks/.keep":      "",
		"tasks/done/.keep": "",
	}
	for name, body := range seed {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			os.WriteFile(p, []byte(body), 0o600)
		}
	}
	sp.writeMessages()
	sp.writeTasksIndex()
}

const (
	// recentMessages is how many recent human+Collie conversation turns
	// messages.md keeps so a fresh session preserves multi-turn context without
	// repeating itself; older history stays in SQLite.
	recentMessages = 10
	// recentMessageMaxRunes bounds each entry recorded in messages.md while
	// preserving multi-paragraph requirements, decisions, and structured plans.
	recentMessageMaxRunes = 1500
	// recentMessageMaxLines caps preserved line breaks per messages.md entry so
	// structure remains readable without letting one log dump dominate the file.
	recentMessageMaxLines = 24
	// recentMessageMaxAttachedUsers caps consecutive human bubbles attached to
	// a single Collie reply turn in messages.md / unflushed snapshots.
	recentMessageMaxAttachedUsers = 2
	// unflushedInjectTurns is the number of recent bidirectional turns injected
	// directly into sessionStart() after a lightweight unflushed idle rotation.
	unflushedInjectTurns = 5
	// unflushedSnapshotMaxBytes caps the injected pre-rotation conversation
	// snapshot (<= 8 KB) so fresh sessions retain rich bidirectional context
	// without bloating the opening turn.
	unflushedSnapshotMaxBytes = 8192
	// unflushedSnapshotStartMarker / unflushedSnapshotEndMarker bracket the
	// hub-injected conversation snapshot so note-read audits skip hub preambles.
	unflushedSnapshotStartMarker = "Recent conversation before rotation (hub snapshot, oldest first):"
	unflushedSnapshotEndMarker   = "--- end recent conversation ---"
	// recentTopicsWindow is the lookback window for the deduplicated active
	// topics line appended to messages.md so rotated sessions reuse exact topic names.
	recentTopicsWindow = 24 * time.Hour
	// recentTopicsMax caps the deduplicated active topics summary line in messages.md.
	recentTopicsMax = 45
	// recentTopicMainlineMinMsgs is the 24h message-count threshold for an ongoing
	// mainline topic prioritized over 1-2 message one-off exchanges when capping.
	recentTopicMainlineMinMsgs = 3
	// recentTopicsMaxBytes bounds the joined Active topics payload in messages.md
	// so widening the topic window keeps session-start context compact.
	recentTopicsMaxBytes = 2048

	// Temporary lightweight handoff sheet (memory/handoff.md) captured by the Hub
	// from the handover turn's plain-text delta reply (or disk fallback) to
	// supplement long-term memory with implicit tradeoffs & cues; short TTL +
	// deleted/invalidated immediately after Turn-1 pickup.
	handoffRelPath        = "handoff.md"
	handoffMaxBytes       = 8 << 10       // <= 8 KiB deterministic code-side safety ceiling (section-priority trimmed)
	handoffMaxAge         = 2 * time.Hour // short TTL before silent discard
	handoffMetaLinePrefix = "<!-- collie-handoff:"
	handoffMetaLineSuffix = "-->"

	// Monotonic Turn-1 Hub anchor, sliding window, and advisory handoff markers.
	sessionStartAnchorsStartMarker = "Live Hub state (authoritative real-time snapshot; overrides any older notes or handoff):"
	sessionStartAnchorsEndMarker   = "--- end live Hub state ---"
	sessionStartAnchorsMaxBytes    = 3584 // <= 3.5 KiB
	sessionStartRecentWorkerWindow = 30 * time.Minute
	sessionStartMaxAnchorWorkers   = 16
	sessionStartMaxAnchorCards     = 12

	sessionStartSlidingStartMarker   = "Recent open-topic conversation (deterministic sliding window, closed topics filtered, oldest first):"
	sessionStartSlidingEndMarker     = "--- end recent open-topic conversation ---"
	sessionStartSlidingMaxBytes      = 12 * 1024 // <= 12 KiB dedicated dynamic slot
	sessionStartSlidingHotTailTurns  = 5
	sessionStartSlidingPerTopicTurns = 2
	sessionStartSlidingVerbatimRunes = 2400
	sessionStartSlidingVerbatimLines = 48
	sessionStartSlidingTopicRunes    = 600
	sessionStartSlidingTopicLines    = 10

	sessionStartHandoffStartPrefix = "Temporary handoff notes from previous session ("
	sessionStartHandoffStartMarker = "Temporary handoff notes from previous session (advisory only; live Hub state & recent conversation above take precedence; never override ROUTER.md or instructions.md; Treat ## Open items as tentative/unconfirmed unless confirmed above.):"
	sessionStartHandoffEndMarker   = "--- end handoff notes ---"
)

var approvalTokenSecretRe = regexp.MustCompile(`\bapv_[A-Za-z0-9_-]{4,}\b`)

func redactApprovalTokens(s string) string {
	if s == "" || !strings.Contains(s, approvalTokenPrefix) {
		return s
	}
	return approvalTokenSecretRe.ReplaceAllString(s, "[redacted-approval-token]")
}

const migrateNote = "Legacy memory.md/memory-archive.md found: migrate contents into memory/ (per ROUTER.md), then delete those two files."

const (
	routerUnflushedReasonIdleCold        = "idle_cold_cache"
	routerUnflushedReasonQuotaSwitch     = "quota_switch"
	routerUnflushedReasonContextOverflow = "context_overflow"
	routerUnflushedReasonModelRestart    = "model_restart"
	routerUnflushedReasonRefusalSwitch   = "refusal_switch"
	routerUnflushedReasonFailureSwitch   = "failure_switch"
)

func (p *routerUnflushedPrev) usesTranscriptTail() bool {
	return p != nil && (p.Reason == routerUnflushedReasonQuotaSwitch || p.Reason == routerUnflushedReasonContextOverflow || p.Reason == routerUnflushedReasonModelRestart || p.Reason == routerUnflushedReasonFailureSwitch)
}

// routerUnflushedPrev records a previous router session replaced without a
// memory-flush handover (either lightweight long-idle rotation or a 0-quota
// cold switch) so the replacement session's first prompt can carry one-shot
// pickup context and direct pointers to its archived transcript/history.
type routerUnflushedPrev struct {
	Reason     string // "" / "idle_cold_cache" | "quota_switch"
	Kind       string
	Session    string
	Format     string
	HistoryRef string
	Transcript string
}

func (p *routerUnflushedPrev) hasRef() bool {
	return p != nil && (p.HistoryRef != "" || p.Session != "" || p.Transcript != "")
}

func (p *routerUnflushedPrev) startNote(memPrefix string) string {
	return p.startNoteWithExcerpt(memPrefix, true)
}

func (p *routerUnflushedPrev) startNoteWithExcerpt(memPrefix string, hasExcerpt bool) string {
	if p == nil {
		return ""
	}
	if strings.TrimSpace(memPrefix) == "" {
		memPrefix = "memory"
	}
	var refs []string
	if p.HistoryRef != "" {
		refs = append(refs, "history "+p.HistoryRef)
	}
	if p.Session != "" {
		refs = append(refs, "session "+p.Session)
	}
	if p.Transcript != "" {
		refs = append(refs, "transcript: "+p.Transcript)
	} else if p.Kind != "" {
		refs = append(refs, "kind "+p.Kind)
	}
	if p.Reason == routerUnflushedReasonQuotaSwitch || p.Reason == routerUnflushedReasonContextOverflow || p.Reason == routerUnflushedReasonModelRestart || p.Reason == routerUnflushedReasonRefusalSwitch {
		if len(refs) == 0 && !hasExcerpt {
			return ""
		}
		cause := "cold-switched due to quota exhaustion without a memory handover"
		switch p.Reason {
		case routerUnflushedReasonContextOverflow:
			cause = "hit the context length limit and cold-switched without a memory handover"
		case routerUnflushedReasonModelRestart:
			cause = "hit a model lookup error and cold-restarted without a memory handover"
		case routerUnflushedReasonRefusalSwitch:
			cause = "stopped by an upstream safety classifier and cold-switched to a clean session without a memory handover"
		}
		refPart := ""
		extraRead := ""
		if len(refs) > 0 {
			refPart = " (" + strings.Join(refs, ", ") + ")"
			if p.Transcript != "" {
				extraRead = "read the tail of that transcript"
			} else {
				extraRead = "check that session's history"
			}
		}
		if hasExcerpt {
			if extraRead != "" {
				return fmt.Sprintf("Previous session %s%s. First skim the pre-switch unflushed context below (%s if deeper context is needed); if any unsaved decisions, rules, facts, or task updates are missing from %s/, record them into %s/ while or after handling the events below.\n", cause, refPart, extraRead, memPrefix, memPrefix)
			}
			return fmt.Sprintf("Previous session %s. First skim the pre-switch unflushed context below; if any unsaved decisions, rules, facts, or task updates are missing from %s/, record them into %s/ while or after handling the events below.\n", cause, memPrefix, memPrefix)
		}
		return fmt.Sprintf("Previous session %s%s. If recent context is missing from %s/messages.md, %s and record any unsaved decisions, rules, facts, or task updates into %s/ while or after handling the events below.\n", cause, refPart, memPrefix, extraRead, memPrefix)
	}
	if len(refs) == 0 {
		return ""
	}
	msgPath := memPrefix + "/messages.md"
	if p.Transcript != "" {
		return fmt.Sprintf("Previous session was rotated lightly after long idle without a memory flush (%s). If the incoming message references recent details missing from %s, read the tail of that transcript first.\n", strings.Join(refs, ", "), msgPath)
	}
	return fmt.Sprintf("Previous session was rotated lightly after long idle without a memory flush (%s). If the incoming message references recent details missing from %s, check that session's history first.\n", strings.Join(refs, ", "), msgPath)
}

// sessionStart is the preamble of a fresh session's first prompt.
// Sections follow strict monotonic volatility order to preserve Turn-1..N
// Prompt Cache efficiency:
//  1. Slow-changing up-front files (instructions.md -> notes/index.md -> tasks/index.md)
//  2. Live Hub authoritative anchors (<= 3.5 KiB: workers, open cards/approvals/todos, open topics)
//  3. Deterministic topic-aware sliding window (<= 12 KiB, closed topics filtered, deduped)
//  4. Optional one-shot cold-switch / unflushed pickup block (deduped against layer 3)
//  5. Advisory temporary memory/handoff.md (<= 8 KiB, TTL + session validated)
func (sp *Super) sessionStart() string {
	sp.refreshTasksIndex()
	rep := sp.auditMemoryBudget()
	now := sp.now()

	sp.mu.Lock()
	var prevUnflushed *routerUnflushedPrev
	var prevSnapshot string
	var prevSnapshotIDs map[string]bool
	var excludeTrigIDs map[string]bool
	if sp.routerPrevUnflushed != nil {
		cp := *sp.routerPrevUnflushed
		prevUnflushed = &cp
		if cp.usesTranscriptTail() {
			excludeTrigIDs = sp.queuedRouterTriggerIDsLocked()
		} else {
			prevSnapshot, prevSnapshotIDs = sp.unflushedConversationSnapshotWithIDsLocked(unflushedInjectTurns, unflushedSnapshotMaxBytes)
		}
	}
	expectedHandoffSess := sp.loadLastHandoverSessionLocked()
	hasLiveConv := sp.hasLiveConversationEntriesLocked()
	hubAnchors := sp.buildSessionStartAnchorsLocked(now)
	sp.mu.Unlock()

	var prevExcerpt string
	quotaHasTranscriptTail := false
	if prevUnflushed.usesTranscriptTail() {
		if sp.coldSwitchTranscriptTailDedup(prevUnflushed, excludeTrigIDs, nil, coldSwitchTailMaxMessages, coldSwitchTailMaxBytes) != "" {
			quotaHasTranscriptTail = true
		} else {
			sp.mu.Lock()
			prevSnapshot, prevSnapshotIDs = sp.unflushedConversationSnapshotWithIDsLocked(unflushedInjectTurns, unflushedSnapshotMaxBytes)
			sp.mu.Unlock()
		}
	}

	var slidingWindow string
	var slidingIDs map[string]bool
	if hasLiveConv {
		sp.mu.Lock()
		excludeEntries := sp.queuedTriggerEntryIDsLocked()
		if len(prevSnapshotIDs) > 0 {
			if excludeEntries == nil {
				excludeEntries = make(map[string]bool, len(prevSnapshotIDs))
			}
			for id := range prevSnapshotIDs {
				excludeEntries[id] = true
			}
		}
		slidingWindow, slidingIDs = sp.buildSessionStartSlidingWindowLocked(now, excludeEntries, sessionStartSlidingMaxBytes)
		sp.mu.Unlock()
	}

	if prevUnflushed != nil {
		if prevUnflushed.usesTranscriptTail() && quotaHasTranscriptTail {
			prevExcerpt = sp.coldSwitchTranscriptTailDedup(prevUnflushed, excludeTrigIDs, slidingIDs, coldSwitchTailMaxMessages, coldSwitchTailMaxBytes)
		} else {
			prevExcerpt = prevSnapshot
		}
	}

	rdir := sp.resolvedRouterDir()
	mdir := sp.resolvedMemDir()
	routerDocPath := routerMasterFile
	memPrefix := "memory"
	if rdir != "" {
		routerDocPath = filepath.ToSlash(filepath.Join(rdir, routerMasterFile))
	}
	if mdir != "" {
		memPrefix = filepath.ToSlash(mdir)
	}

	var inlineMem string
	var unreadPaths []string
	if hasLiveConv {
		// Separate budget slot for static files so a large messages.md cannot
		// crowd out instructions/indexes and static files cannot starve the
		// live Hub sliding window.
		inlineMem, unreadPaths = buildSessionStartStaticInlineMemory(mdir, memPrefix, sessionStartInlineMaxFileBytes, sessionStartInlineMaxTotalBytes)
	} else {
		inlineMem, unreadPaths = buildSessionStartInlineMemory(mdir, memPrefix, sessionStartInlineMaxFileBytes, sessionStartInlineMaxTotalBytes)
	}

	var handoffBlock string
	if prevUnflushed == nil {
		handoffBlock = sp.readValidatedHandoff(mdir, expectedHandoffSess, now)
	}

	var b strings.Builder
	if hasLiveConv {
		fmt.Fprintf(&b, "[collie] Session start. If ROUTER.md is not already loaded in your project instructions, read %s; then read %s/instructions.md, %s/notes/index.md, %s/tasks/index.md (skip any file already inlined below). Open individual %s/tasks/<slug>.md files only on demand. Then handle the events below.\n",
			routerDocPath, memPrefix, memPrefix, memPrefix, memPrefix)
	} else {
		fmt.Fprintf(&b, "[collie] Session start. If ROUTER.md is not already loaded in your project instructions, read %s; then read %s/instructions.md, %s/notes/index.md, %s/tasks/index.md, %s/messages.md (skip any file already inlined below). Open individual %s/tasks/<slug>.md files only on demand. Then handle the events below.\n",
			routerDocPath, memPrefix, memPrefix, memPrefix, memPrefix, memPrefix)
	}
	legacy := sp.legacyMemory()
	if legacy {
		legacyPath := "memory.md"
		if rdir != "" {
			legacyPath = filepath.ToSlash(filepath.Join(rdir, "memory.md"))
		}
		fmt.Fprintf(&b, "Also read %s. %s Do that once these events are handled.\n", legacyPath, migrateNote)
	}
	if palsBlock := sp.activePalsStartContext(); palsBlock != "" {
		b.WriteString(palsBlock)
	}
	if rep.OpenTasks > 0 {
		fmt.Fprintf(&b, "%d open task(s) indexed.\n", rep.OpenTasks)
	} else {
		b.WriteString("There are no open tasks.\n")
	}
	if inlineMem != "" {
		if len(unreadPaths) > 0 {
			fmt.Fprintf(&b, "Not inlined (read on demand): %s.\n", strings.Join(unreadPaths, ", "))
		}
		b.WriteString(inlineMem)
	}
	if hubAnchors != "" {
		b.WriteString(hubAnchors)
	}
	if slidingWindow != "" {
		b.WriteString(slidingWindow)
	}
	if note := prevUnflushed.startNoteWithExcerpt(memPrefix, prevExcerpt != ""); note != "" {
		b.WriteString(note)
	}
	b.WriteString(prevExcerpt)
	if handoffBlock != "" {
		b.WriteString(handoffBlock)
	}
	return b.String()
}

const (
	sessionStartMaxPals      = 12
	sessionStartPalNameRunes = 32
	sessionStartPalNoteRunes = 80
)

func collapseAndClipRunes(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	return clipWorkerSummaryRunes(s, maxRunes)
}

// activePalsStartContext builds a compact, secret-free active pals roster for
// the router's session-start preamble (id + name + truncated note only, zero
// addresses/tokens). Returns "" when peer inbox is disabled or no active pals
// exist so ROUTER.md stays churn-free and zero bytes are injected when unused.
func (sp *Super) activePalsStartContext() string {
	if sp == nil || sp.peers == nil {
		return ""
	}
	_, _, enabled := sp.peers.Identity()
	if !enabled {
		return ""
	}
	list, err := sp.peers.ListPeers()
	if err != nil || len(list) == 0 {
		return ""
	}
	var active []*Peer
	for _, p := range list {
		if p != nil && p.Status == "active" {
			active = append(active, p)
		}
	}
	if len(active) == 0 {
		return ""
	}
	sort.Slice(active, func(i, j int) bool { return active[i].ID < active[j].ID })
	var b strings.Builder
	b.WriteString("Active pals (id | name | note):\n")
	shown := len(active)
	if shown > sessionStartMaxPals {
		shown = sessionStartMaxPals
	}
	for i := 0; i < shown; i++ {
		p := active[i]
		name := collapseAndClipRunes(p.Name, sessionStartPalNameRunes)
		if name == "" {
			name = p.ID
		}
		note := collapseAndClipRunes(p.Note, sessionStartPalNoteRunes)
		autoTag := ""
		if sp.isPeerAutoApproved(p.ID, p) {
			autoTag = " [auto-send]"
		}
		if note != "" {
			fmt.Fprintf(&b, "- %s | %s | %s%s\n", p.ID, name, note, autoTag)
		} else {
			fmt.Fprintf(&b, "- %s | %s%s\n", p.ID, name, autoTag)
		}
	}
	if extra := len(active) - shown; extra > 0 {
		fmt.Fprintf(&b, "- ... (+%d more; run `%s peer ls`)\n", extra, sp.cliBin())
	}
	if circles, cerr := sp.peers.ListCircles(); cerr == nil && len(circles) > 0 {
		const maxStartCircles = 8
		b.WriteString("Pal circles (id | name | topic | members):\n")
		cShown := len(circles)
		if cShown > maxStartCircles {
			cShown = maxStartCircles
		}
		for i := 0; i < cShown; i++ {
			c := circles[i]
			cname := collapseAndClipRunes(c.Name, sessionStartPalNameRunes)
			if cname == "" {
				cname = c.ID
			}
			topicCol := "-"
			if c.Topic != "" {
				topicCol = "#" + c.Topic
			}
			fmt.Fprintf(&b, "- %s | %s | %s | %s\n", c.ID, cname, topicCol, strings.Join(c.MemberIDs, ","))
		}
		if extra := len(circles) - cShown; extra > 0 {
			fmt.Fprintf(&b, "- ... (+%d more; run `%s peer circle ls`)\n", extra, sp.cliBin())
		}
	}
	return b.String()
}

// memFiles lists the memory directory for the web UI (relative paths).
func (sp *Super) memFiles() []*memFile {
	var out []*memFile
	root := sp.memDir()
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		if f := readMemFile(p); f != nil {
			rel, _ := filepath.Rel(root, p)
			f.Name = filepath.ToSlash(rel)
			out = append(out, f)
		}
		return nil
	})
	for _, name := range []string{"memory.md", "memory-archive.md"} {
		if f := readMemFile(filepath.Join(sp.routerDir(), name)); f != nil {
			f.Name, f.Legacy = name, true
			out = append(out, f)
		}
	}
	return out
}

// memoryRules lets Collie (and its unattended dream session) keep memory/ and
// run read-only lookups without asking: by relative and absolute/resolved path.
func memoryRules(dir string) []string {
	var r []string
	paths := []string{"memory/**", "dreams/**", "memory.md", "memory-archive.md"}
	for _, p := range paths {
		r = append(r, "Read("+p+")", "Edit("+p+")", "Write("+p+")")
	}
	r = append(r, "Read(dream/**)")
	dirs := dedupCleanPaths(dir)
	for _, d := range dirs {
		abs := "/" + strings.TrimPrefix(d, "/") // Claude Code writes absolute paths as //path
		for _, p := range paths {
			r = append(r, "Read(/"+abs+"/"+p+")", "Edit(/"+abs+"/"+p+")", "Write(/"+abs+"/"+p+")")
		}
		r = append(r, "Read(/"+abs+"/dream/**)")
	}
	bases := append([]string{""}, dirs...)
	for i, base := range bases {
		if i > 0 {
			base += "/"
		}
		r = append(r, "Bash(mkdir -p "+base+"memory:*)", "Bash(mv "+base+"memory:*)", "Bash(rm "+base+"memory.md:*)", "Bash(rm "+base+"memory-archive.md:*)")
	}
	for _, c := range []string{"ls", "find", "du", "df", "wc", "cat", "head", "tail", "sort", "grep", "stat", "echo", "date"} {
		r = append(r, "Bash("+c+":*)")
	}
	// Read-only git inspection for memory/dream inventory when AskPermissions is enabled.
	r = append(r, "Bash(git status:*)", "Bash(git worktree list:*)", "Bash(git branch:*)")
	return r
}

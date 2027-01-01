package collie

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ---------------------------------------------------------------- prompt & input loops

func (b *acpBridge) promptLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case text, ok := <-b.promptQueue:
			if !ok || ctx.Err() != nil {
				return
			}
			b.executePrompt(ctx, text)
		}
	}
}

func (b *acpBridge) executePrompt(ctx context.Context, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	b.stateMu.Lock()
	sid := b.sessionID
	b.working = true
	b.streamedText = false
	b.turnHadOutput = false
	b.turnUsageSeen = false
	b.turnSeq++
	turnSeq := b.turnSeq
	b.unsettledSessionID = sid
	b.unsettledTurnSeq = turnSeq
	clear(b.toolTitles)
	clear(b.toolInputs)
	b.curMsgID = ""
	b.curThoughtID = ""
	b.curThoughtRawID = ""
	b.stateMu.Unlock()

	// Real-time session/prompt does not echo user_message_chunk, so bridge logs it.
	b.appendLog(acpLogEntry{Type: "user", Text: text})
	b.printf("\n\x1b[1m> %s\x1b[0m\n", clip(oneLine(text), bridgePromptPreviewBytes))
	b.reportAgent("working", "Thinking…")

	blocks := b.buildPromptBlocks(text)
	hasImages := len(blocks) > 1
	resRaw, err := b.callACP(ctx, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    blocks,
	})
	if err != nil && hasImages && ctx.Err() == nil && acpInternalError(err) {
		b.stateMu.Lock()
		hadOutput := b.turnHadOutput || b.streamedText || b.turnUsageSeen
		b.stateMu.Unlock()
		if !hadOutput {
			b.printf("\x1b[33m%s warning: multimodal prompt returned -32603 before output; retrying text-only once\x1b[0m\n", b.provider.LogPrefix())
			resRaw, err = b.callACP(ctx, "session/prompt", map[string]any{
				"sessionId": sid,
				"prompt":    []map[string]any{{"type": "text", "text": text}},
			})
		}
	}

	stopReason := ""
	if err == nil {
		stopReason = parseACPStopReason(resRaw)
	}
	normalStop := err == nil && stopReason != "error" && stopReason != "failed"

	b.cancelWD.disarm()
	b.stateMu.Lock()
	hadStream := b.streamedText
	sawUsage := b.turnUsageSeen
	turnModel := b.modelLabel
	b.streamedText = false
	b.turnHadOutput = false
	b.working = false
	if normalStop && b.unsettledTurnSeq == turnSeq {
		b.unsettledSessionID = ""
		b.unsettledTurnSeq = 0
	}
	b.curMsgID = ""
	b.curThoughtID = ""
	b.curThoughtRawID = ""
	b.stateMu.Unlock()

	if err == nil && len(resRaw) > 0 && !sawUsage {
		if used, win, inTok, outTok := parseACPUsagePayload(resRaw); used > 0 {
			b.appendLog(acpLogEntry{
				Type:         "usage",
				Model:        turnModel,
				Used:         used,
				Window:       win,
				InputTokens:  inTok,
				OutputTokens: outTok,
			})
		}
	}

	if hadStream {
		b.printRaw("\n")
	}
	if err != nil {
		if ctx.Err() == nil {
			if sid != "" && !b.childExited() {
				b.sendCancelBounded(sid, turnSeq, false)
			}
			msg := err.Error()
			b.appendLog(acpLogEntry{Type: "error", Text: msg})
			b.printf("\x1b[31m⚠ Error: %s\x1b[0m\n", msg)
			b.appendLog(acpLogEntry{Type: "turn_end", Status: "error", Error: true})
		} else {
			b.appendLog(acpLogEntry{Type: "turn_end", Status: "canceled", Error: true})
		}
	} else {
		switch stopReason {
		case "cancelled", "canceled":
			b.appendLog(acpLogEntry{Type: "turn_end", Status: "canceled", Error: true})
		case "refusal", "error", "failed":
			b.appendLog(acpLogEntry{Type: "turn_end", Status: stopReason, Error: true})
		default:
			b.appendLog(acpLogEntry{Type: "turn_end", Status: "done"})
		}
	}
	b.printRaw("\n❯ ")
	b.reportAgent("idle", "")
}

func parseACPStopReason(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var res struct {
		StopReason      string `json:"stopReason"`
		StopReasonSnake string `json:"stop_reason"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(firstNonEmpty(res.StopReason, res.StopReasonSnake)))
}

func (b *acpBridge) armCancelWatchdog(turnSeq int64, cancel context.CancelFunc) {
	b.cancelWD.arm(turnSeq, b.cancelTimeout, func(timeout time.Duration) {
		b.printf("\n\x1b[33m%s cancel timed out after %s; exiting bridge for clean restart\x1b[0m\n", b.provider.LogPrefix(), timeout.Round(time.Millisecond))
		cancel()
	})
}

func (b *acpBridge) sendCancelAsync(sid string, expectedTurnSeq int64) {
	if sid == "" {
		return
	}
	timeout := b.cancelNotifyTimeoutOrDefault()
	b.requestWG.Add(1)
	go func() {
		defer b.requestWG.Done()
		_, _ = b.sendJSONWithGuard(map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/cancel",
			"params":  map[string]any{"sessionId": sid},
		}, timeout, func() bool {
			if expectedTurnSeq <= 0 {
				return true
			}
			b.stateMu.Lock()
			ok := b.working && b.turnSeq == expectedTurnSeq
			b.stateMu.Unlock()
			return ok
		}, nil)
	}()
}

func (b *acpBridge) inputLoop(ctx context.Context, cancel context.CancelFunc, ready chan<- struct{}) {
	evCh := make(chan bridgeInputEvent, 32)
	startBridgeInput(b.stdin, func() bool {
		b.stateMu.Lock()
		defer b.stateMu.Unlock()
		return b.activePerm != nil
	}, evCh)
	if ready != nil {
		close(ready)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-evCh:
			if !ok {
				return
			}
			switch ev.kind {
			case "prompt":
				select {
				case b.promptQueue <- ev.text:
				case <-ctx.Done():
					return
				}
			case "perm":
				select {
				case b.permReply <- ev.text:
				default:
				}
			case "esc":
				b.stateMu.Lock()
				hasPerm := b.activePerm != nil
				working := b.working
				sid := b.sessionID
				unsettledSID := b.unsettledSessionID
				unsettledTurn := b.unsettledTurnSeq
				turnSeq := b.turnSeq
				b.stateMu.Unlock()
				if hasPerm {
					select {
					case b.permReply <- "esc":
					default:
					}
				} else if working && sid != "" {
					b.armCancelWatchdog(turnSeq, cancel)
					b.sendCancelAsync(sid, turnSeq)
				} else if !working {
					if unsettledSID != "" {
						b.sendCancelBounded(unsettledSID, unsettledTurn, false)
					}
					b.reportAgent("idle", "")
				}
			case "ctrl_c":
				b.stateMu.Lock()
				hasPerm := b.activePerm != nil
				working := b.working
				sid := b.sessionID
				turnSeq := b.turnSeq
				prev := b.lastCtrlC
				b.lastCtrlC = time.Now()
				b.stateMu.Unlock()
				if hasPerm {
					select {
					case b.permReply <- "esc":
					default:
					}
				} else if working && time.Since(prev) > 2*time.Second && sid != "" {
					b.printf("\n\x1b[33m[Interrupting… press Ctrl-C again to exit]\x1b[0m\n")
					b.armCancelWatchdog(turnSeq, cancel)
					b.sendCancelAsync(sid, turnSeq)
				} else {
					cancel()
					return
				}
			case "eof":
				// In non-TTY test mode, wait briefly for queued prompts to finish before exiting.
				if !b.tty {
					close(b.promptQueue)
					return
				}
				cancel()
				return
			}
		}
	}
}

// ---------------------------------------------------------------- transcript, terminal & Herdr helpers

func (b *acpBridge) appendLog(e acpLogEntry) {
	raw, err := marshalBridgeLogEntry(e)
	if err != nil {
		return
	}
	b.stateMu.Lock()
	defer b.stateMu.Unlock()
	if b.logFile == nil {
		return
	}
	_, _ = b.logFile.Write(raw)
}

func (b *acpBridge) printRaw(s string) {
	b.outMu.Lock()
	defer b.outMu.Unlock()
	_, _ = io.WriteString(b.stdout, s)
}

func (b *acpBridge) printf(format string, args ...any) {
	b.printRaw(fmt.Sprintf(format, args...))
}

func (b *acpBridge) resumeArgv() []string {
	b.stateMu.Lock()
	sid := b.sessionID
	b.stateMu.Unlock()
	return buildBridgeResumeArgv(b.provider.Kind(), b.provider.BypassFlag(), b.provider.SupportsEffort(), b.cfg, sid)
}

func (b *acpBridge) writePaneMeta() {
	if b.paneID == "" {
		return
	}
	b.stateMu.Lock()
	sid, title, lp, model, effort := b.sessionID, b.sessionTitle, b.logPath, b.modelLabel, b.effortLabel
	b.stateMu.Unlock()
	if sid == "" {
		return
	}
	_ = writeACPPaneMeta(b.transcriptDir, acpPaneMeta{
		PaneID:    b.paneID,
		SessionID: sid,
		Path:      lp,
		Cwd:       b.cfg.Cwd,
		Title:     title,
		Model:     model,
		Effort:    effort,
		PID:       os.Getpid(),
	})
}

func (b *acpBridge) reportAgent(state, msg string) {
	b.stateMu.Lock()
	sid, lp := b.sessionID, b.logPath
	b.stateMu.Unlock()
	var argv []string
	if sid != "" {
		argv = b.resumeArgv()
	}
	var allow func() bool
	switch state {
	case "working":
		allow = func() bool {
			b.stateMu.Lock()
			ok := b.working && b.activePerm == nil
			b.stateMu.Unlock()
			return ok
		}
	case "idle":
		allow = func() bool {
			b.stateMu.Lock()
			ok := !b.working && b.activePerm == nil
			b.stateMu.Unlock()
			return ok
		}
	}
	reportBridgeAgent(&b.reportMu, b.herdrSock, b.paneID, b.provider.Source(), b.provider.Kind(), state, msg, sid, lp, argv, &b.herdrSeq, allow)
}

func (b *acpBridge) reportSession() {
	b.stateMu.Lock()
	sid, lp := b.sessionID, b.logPath
	b.stateMu.Unlock()
	if sid == "" {
		return
	}
	// Persist local pane->session metadata so Collie resolves transcripts &
	// session IDs reliably even when herdr does not echo custom agent_session.
	b.writePaneMeta()
	reportBridgeSession(&b.reportMu, b.herdrSock, b.paneID, b.provider.Source(), b.provider.Kind(), sid, lp, b.resumeArgv(), &b.herdrSeq)
}

func (b *acpBridge) reportRelease() {
	reportBridgeRelease(&b.reportMu, b.herdrSock, b.paneID, b.provider.Source(), b.provider.Kind(), &b.herdrSeq)
}

var (
	acpPromptImgTokenRe    = regexp.MustCompile(`(?i)\[image:([^\[\]\r\n]+)\]`)
	acpPromptMdImgRe       = regexp.MustCompile(`!\[[^\]\r\n]*\]\(([^()\r\n]+)\)`)
	acpPromptQuoteAttRe    = regexp.MustCompile(`\[引用前文附件：([^\[\]\r\n]+)\]`)
	acpPromptBacktickImgRe = regexp.MustCompile("(?i)`((?:/|~/)[^`\\r\\n]+?\\.(?:png|jpe?g|gif|webp))`")
	acpPromptAttachLineRe  = regexp.MustCompile(`(?i)(?:^|[\s，,；;（(])(?:附件\s*[：:]|attached\s+files?\s*:)\s*(.*)$`)
	acpPromptImgExtRe      = regexp.MustCompile(`(?i)\.(?:png|jpe?g|gif|webp)$`)
	acpSupportedImageMIME  = map[string]bool{
		"image/png":  true,
		"image/jpeg": true,
		"image/gif":  true,
		"image/webp": true,
	}
)

func extractACPPromptImagePaths(text string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		p := strings.TrimSpace(raw)
		p = strings.Trim(p, "\"'<>`")
		if p == "" || seen[p] {
			return
		}
		low := strings.ToLower(p)
		if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "data:") {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, m := range acpPromptImgTokenRe.FindAllStringSubmatch(text, -1) {
		if len(m) > 1 {
			add(m[1])
		}
	}
	for _, m := range acpPromptMdImgRe.FindAllStringSubmatch(text, -1) {
		if len(m) > 1 {
			add(m[1])
		}
	}
	for _, m := range acpPromptQuoteAttRe.FindAllStringSubmatch(text, -1) {
		if len(m) > 1 {
			for _, part := range strings.Split(m[1], ",") {
				add(part)
			}
		}
	}
	for _, m := range acpPromptBacktickImgRe.FindAllStringSubmatch(text, -1) {
		if len(m) > 1 {
			add(m[1])
		}
	}
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	for i := 0; i < len(lines); i++ {
		m := acpPromptAttachLineRe.FindStringSubmatch(lines[i])
		if len(m) < 2 {
			continue
		}
		if inline := strings.TrimSpace(m[1]); inline != "" {
			for _, part := range strings.FieldsFunc(inline, func(r rune) bool {
				return r == ',' || r == '，' || r == '、'
			}) {
				cand := strings.TrimSpace(part)
				cand = strings.TrimRight(cand, "。；;）)")
				cand = strings.Trim(cand, "\"'<>`")
				if fields := strings.Fields(cand); len(fields) > 1 {
					first := strings.TrimRight(strings.Trim(fields[0], "\"'<>`"), "。；;）)")
					if (strings.HasPrefix(first, "/") || strings.HasPrefix(first, "~/")) && acpPromptImgExtRe.MatchString(first) {
						cand = first
					}
				}
				if strings.HasPrefix(cand, "/") || strings.HasPrefix(cand, "~/") {
					add(cand)
				}
			}
		}
		for j := i + 1; j < len(lines); j++ {
			trimmed := strings.TrimSpace(lines[j])
			if trimmed == "" {
				break
			}
			trimmed = strings.TrimPrefix(trimmed, "- ")
			trimmed = strings.TrimPrefix(trimmed, "• ")
			trimmed = strings.TrimSpace(trimmed)
			trimmed = strings.Trim(trimmed, "\"'<>`")
			if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "~/") {
				add(trimmed)
			} else {
				break
			}
		}
	}
	return out
}

func resolveACPLocalPath(raw, cwd, home, collieHome string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "~/.collie/") && strings.TrimSpace(collieHome) != "" {
		return filepath.Clean(filepath.Join(collieHome, filepath.FromSlash(strings.TrimPrefix(p, "~/.collie/"))))
	}
	if strings.HasPrefix(p, "~/") {
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home == "" {
			return ""
		}
		return filepath.Clean(filepath.Join(home, filepath.FromSlash(p[2:])))
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if cwd != "" {
		return filepath.Clean(filepath.Join(cwd, filepath.FromSlash(p)))
	}
	return ""
}

type skippedPromptImage struct {
	Path   string
	Reason string
}

const (
	promptImageSkipCount      = "exceeds max inline image count (8)"
	promptImageSkipSingleSize = "exceeds single-image size limit (4 MiB)"
	promptImageSkipTotalSize  = "exceeds total inline image size limit (10 MiB)"
)

func sniffPromptImageMIME(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, 512))
	if err != nil || len(head) == 0 {
		return "", false
	}
	mimeType := http.DetectContentType(head)
	return mimeType, acpSupportedImageMIME[mimeType]
}

func formatSkippedPromptImagesNotice(skipped []skippedPromptImage) string {
	if len(skipped) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("[Note: the following referenced images were not inlined due to prompt limits; inspect them on demand with file/image tools if needed:")
	for _, item := range skipped {
		fmt.Fprintf(&b, "\n- %s (%s)", item.Path, item.Reason)
	}
	b.WriteByte(']')
	return b.String()
}

func appendPromptTextNotice(text, notice string) string {
	if notice == "" {
		return text
	}
	if strings.TrimSpace(text) == "" {
		return notice
	}
	return strings.TrimRight(text, "\n") + "\n\n" + notice
}

func buildPromptImageBlocks(text, cwd, home, collieHome string) ([]map[string]any, []skippedPromptImage) {
	paths := extractACPPromptImagePaths(text)
	if len(paths) == 0 {
		return nil, nil
	}
	var images []map[string]any
	var skipped []skippedPromptImage
	seenResolved := map[string]bool{}
	totalBytes := 0
	added := 0
	for _, raw := range paths {
		resolved := resolveACPLocalPath(raw, cwd, home, collieHome)
		if resolved == "" || seenResolved[resolved] {
			continue
		}
		seenResolved[resolved] = true
		fi, err := os.Stat(resolved)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 {
			continue
		}
		if added >= acpMaxPromptImages {
			if _, ok := sniffPromptImageMIME(resolved); ok {
				skipped = append(skipped, skippedPromptImage{Path: resolved, Reason: promptImageSkipCount})
			}
			continue
		}
		if fi.Size() > acpMaxPromptImageBytes {
			if _, ok := sniffPromptImageMIME(resolved); ok {
				skipped = append(skipped, skippedPromptImage{Path: resolved, Reason: promptImageSkipSingleSize})
			}
			continue
		}
		if int64(totalBytes)+fi.Size() > acpMaxPromptImageTotalBytes {
			if _, ok := sniffPromptImageMIME(resolved); ok {
				skipped = append(skipped, skippedPromptImage{Path: resolved, Reason: promptImageSkipTotalSize})
			}
			continue
		}
		data, err := os.ReadFile(resolved)
		if err != nil || len(data) == 0 {
			continue
		}
		mimeType := http.DetectContentType(data)
		if !acpSupportedImageMIME[mimeType] {
			continue
		}
		if len(data) > acpMaxPromptImageBytes {
			skipped = append(skipped, skippedPromptImage{Path: resolved, Reason: promptImageSkipSingleSize})
			continue
		}
		if totalBytes+len(data) > acpMaxPromptImageTotalBytes {
			skipped = append(skipped, skippedPromptImage{Path: resolved, Reason: promptImageSkipTotalSize})
			continue
		}
		totalBytes += len(data)
		added++
		images = append(images, map[string]any{
			"type":     "image",
			"mimeType": mimeType,
			"data":     base64.StdEncoding.EncodeToString(data),
		})
	}
	return images, skipped
}

func buildACPPromptBlocks(text, cwd, home, collieHome string, supportsImage bool) []map[string]any {
	blocks := []map[string]any{
		{"type": "text", "text": text},
	}
	if !supportsImage {
		return blocks
	}
	images, skipped := buildPromptImageBlocks(text, cwd, home, collieHome)
	if notice := formatSkippedPromptImagesNotice(skipped); notice != "" {
		blocks[0]["text"] = appendPromptTextNotice(text, notice)
	}
	return append(blocks, images...)
}

func (b *acpBridge) buildPromptBlocks(text string) []map[string]any {
	home, _ := os.UserHomeDir()
	return buildACPPromptBlocks(text, b.cfg.Cwd, home, b.cfg.CollieHome, b.caps.PromptCapabilities.Image)
}

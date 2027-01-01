package collie

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------- ACP notifications & permissions

func (b *acpBridge) handleNotification(f rpcFrame) {
	if f.Method != "session/update" {
		return
	}
	var params struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if json.Unmarshal(f.Params, &params) != nil || len(params.Update) == 0 {
		return
	}
	var head struct {
		SessionUpdate string `json:"sessionUpdate"`
	}
	if json.Unmarshal(params.Update, &head) != nil {
		return
	}
	// Never persist available_commands_update (~60KB) into transcripts.
	if head.SessionUpdate == "available_commands_update" {
		return
	}

	b.stateMu.Lock()
	replaying := b.replaying
	skipLog := b.skipReplayLog
	b.stateMu.Unlock()
	if !replaying {
		switch head.SessionUpdate {
		case "agent_message_chunk", "agent_thought_chunk", "usage_update", "tool_call", "tool_call_update":
			b.cancelWD.noteProgress()
		}
	}

	placeholder := b.provider.PlaceholderToolTitle()

	switch head.SessionUpdate {
	case "user_message_chunk":
		var u struct {
			MessageID string          `json:"messageId"`
			Content   acpContentBlock `json:"content"`
		}
		if json.Unmarshal(params.Update, &u) == nil {
			if rendered := b.renderACPContentBlock(u.Content); rendered != "" {
				b.stateMu.Lock()
				b.curMsgID = ""
				b.curThoughtID = ""
				b.curThoughtRawID = ""
				b.stateMu.Unlock()
				if !skipLog {
					b.appendLog(acpLogEntry{Type: "user", ID: u.MessageID, Text: rendered})
				}
			}
		}

	case "agent_message_chunk":
		var u struct {
			MessageID string          `json:"messageId"`
			Content   acpContentBlock `json:"content"`
		}
		if json.Unmarshal(params.Update, &u) == nil {
			if rendered := b.renderACPContentBlock(u.Content); rendered != "" {
				rawID := strings.TrimSpace(u.MessageID)
				b.stateMu.Lock()
				b.curThoughtID = ""
				b.curThoughtRawID = ""
				var mid string
				if !skipLog {
					if rawID != "" {
						mid = rawID
						b.curMsgID = ""
					} else {
						if b.curMsgID == "" {
							b.msgSeq++
							b.curMsgID = fmt.Sprintf("msg-%d-%d", b.turnSeq, b.msgSeq)
						}
						mid = b.curMsgID
					}
				}
				b.stateMu.Unlock()
				if !skipLog {
					b.appendLog(acpLogEntry{Type: "assistant_chunk", ID: mid, Text: rendered})
				}
				if !replaying {
					b.stateMu.Lock()
					b.streamedText = true
					b.turnHadOutput = true
					b.stateMu.Unlock()
					b.printRaw(rendered)
				}
			}
		}

	case "agent_thought_chunk":
		// Persist thought deltas as dedicated thought_chunk entries for the
		// execution timeline; never mix into assistant_chunk, PTY stdout, or
		// Router context.
		var u struct {
			MessageID string `json:"messageId"`
			Content   struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(params.Update, &u) == nil && u.Content.Text != "" {
			rawID := strings.TrimSpace(u.MessageID)
			b.stateMu.Lock()
			if !replaying {
				b.turnHadOutput = true
			}
			b.curMsgID = ""
			var tid string
			if !skipLog {
				// Some ACP engines reuse a fixed messageId for every thought block
				// within a turn. Allocate a fresh per-segment ID whenever a new
				// thought segment starts (after turn start / tool / assistant chunk)
				// or when the upstream messageId changes.
				if b.curThoughtID == "" || (rawID != "" && rawID != b.curThoughtRawID) {
					b.thoughtSeq++
					b.curThoughtRawID = rawID
					if rawID != "" {
						b.curThoughtID = fmt.Sprintf("%s-%d", rawID, b.thoughtSeq)
					} else {
						b.curThoughtID = fmt.Sprintf("th-%d-%d", b.turnSeq, b.thoughtSeq)
					}
				}
				tid = b.curThoughtID
			}
			b.stateMu.Unlock()
			if !skipLog {
				b.appendLog(acpLogEntry{Type: "thought_chunk", ID: tid, Text: u.Content.Text})
			}
		}

	case "usage_update":
		used, win, inTok, outTok := parseACPUsagePayload(params.Update)
		if used > 0 {
			b.stateMu.Lock()
			b.turnUsageSeen = true
			model := b.modelLabel
			b.stateMu.Unlock()
			if !skipLog {
				b.appendLog(acpLogEntry{
					Type:         "usage",
					Model:        model,
					Used:         used,
					Window:       win,
					InputTokens:  inTok,
					OutputTokens: outTok,
				})
			}
		}

	case "session_info_update":
		var u struct {
			Title string `json:"title"`
		}
		if json.Unmarshal(params.Update, &u) == nil {
			if title := strings.TrimSpace(u.Title); title != "" {
				b.stateMu.Lock()
				changed := title != b.sessionTitle
				b.sessionTitle = title
				b.stateMu.Unlock()
				if changed {
					b.writePaneMeta()
				}
			}
		}

	case "tool_call", "tool_call_update":
		var u struct {
			ToolCallID string `json:"toolCallId"`
			Title      string `json:"title"`
			Kind       string `json:"kind"`
			Status     string `json:"status"`
			Locations  []struct {
				Path string `json:"path"`
			} `json:"locations"`
			RawInput  json.RawMessage `json:"rawInput"`
			RawOutput json.RawMessage `json:"rawOutput"`
			Content   json.RawMessage `json:"content"`
		}
		if json.Unmarshal(params.Update, &u) != nil {
			return
		}
		var locs []string
		for _, l := range u.Locations {
			if p := strings.TrimSpace(l.Path); p != "" {
				locs = append(locs, p)
			}
		}
		input := formatACPToolInput(u.RawInput)
		output := b.extractACPToolOutput(u.RawOutput, u.Content)
		diff := extractACPToolDiff(u.Content)
		isErr := strings.EqualFold(u.Status, "failed") || strings.EqualFold(u.Status, "error")

		b.stateMu.Lock()
		if !replaying {
			b.turnHadOutput = true
		}
		b.curMsgID = ""
		b.curThoughtID = ""
		b.curThoughtRawID = ""
		b.stateMu.Unlock()

		if !skipLog {
			b.appendLog(acpLogEntry{
				Type:      "tool",
				ID:        u.ToolCallID,
				Title:     strings.TrimSpace(u.Title),
				Kind:      strings.TrimSpace(u.Kind),
				Status:    strings.TrimSpace(u.Status),
				Locations: locs,
				Input:     input,
				Output:    output,
				Diff:      diff,
				Error:     isErr,
			})
		}

		if !replaying {
			title := strings.TrimSpace(u.Title)
			isPlaceholder := placeholder != "" && title == placeholder
			b.stateMu.Lock()
			prevTitle := b.toolTitles[u.ToolCallID]
			hadStream := b.streamedText
			if title != "" {
				b.toolTitles[u.ToolCallID] = title
			}
			if input != "" {
				if b.toolInputs == nil {
					b.toolInputs = map[string]string{}
				}
				b.toolInputs[u.ToolCallID] = input
			}
			if hadStream {
				b.streamedText = false
			}
			canReportWorking := b.working && b.activePerm == nil
			b.stateMu.Unlock()

			if hadStream {
				b.printRaw("\n")
			}
			if title != "" && title != prevTitle && (!isPlaceholder || prevTitle == "") {
				if strings.EqualFold(u.Status, "completed") {
					suffix := ""
					if len(locs) > 0 {
						suffix = " (" + locs[0] + ")"
					}
					b.printf("\x1b[2m  ✓ %s%s\x1b[0m\n", title, suffix)
				} else if isErr {
					b.printf("\x1b[31m  ✗ %s\x1b[0m\n", title)
				} else {
					b.printf("\x1b[2m● %s\x1b[0m\n", title)
				}
				if !isPlaceholder && canReportWorking {
					b.reportAgent("working", title)
				}
			} else if strings.EqualFold(u.Status, "completed") {
				display := orStr(title, prevTitle)
				if display != "" && (placeholder == "" || display != placeholder) {
					suffix := ""
					if len(locs) > 0 {
						suffix = " (" + locs[0] + ")"
					}
					b.printf("\x1b[2m  ✓ %s%s\x1b[0m\n", display, suffix)
				}
			} else if isErr {
				display := orStr(title, prevTitle)
				b.printf("\x1b[31m  ✗ %s\x1b[0m\n", orStr(display, "tool failed"))
			}
		}
	}
}

type acpContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
	URI      string `json:"uri"`
}

func (b *acpBridge) saveACPImageToken(mimeType, b64Data string) string {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if mimeType == "image/jpg" {
		mimeType = "image/jpeg"
	}
	b64Data = strings.TrimSpace(b64Data)
	if b64Data == "" || len(b64Data) > acpMaxInboundImageB64Bytes {
		return "[image]"
	}
	src := imageSource{Type: "base64", MediaType: mimeType, Data: b64Data}
	if b != nil && strings.TrimSpace(b.cfg.CollieHome) != "" {
		dir := filepath.Join(b.cfg.CollieHome, "images")
		prefix := "~/.collie/images/"
		if home, err := os.UserHomeDir(); err == nil && filepath.Clean(b.cfg.CollieHome) != filepath.Clean(filepath.Join(home, ".collie")) {
			prefix = filepath.ToSlash(dir) + "/"
		}
		return imageTokenInDir(dir, prefix, src)
	}
	return imageToken(src)
}

func (b *acpBridge) renderACPContentBlock(c acpContentBlock) string {
	if strings.EqualFold(strings.TrimSpace(c.Type), "image") {
		if strings.TrimSpace(c.Data) != "" {
			return b.saveACPImageToken(c.MimeType, c.Data)
		}
		if uri := strings.TrimSpace(c.URI); uri != "" {
			return "[image:" + uri + "]"
		}
		return "[image]"
	}
	return c.Text
}

func (b *acpBridge) extractACPToolOutput(rawOutput, content json.RawMessage) string {
	if s := decodeACPValue(rawOutput); s != "" {
		return s
	}
	var blocks []struct {
		Type     string          `json:"type"`
		Text     string          `json:"text"`
		MimeType string          `json:"mimeType"`
		Data     string          `json:"data"`
		URI      string          `json:"uri"`
		Path     string          `json:"path"`
		Content  json.RawMessage `json:"content"`
	}
	if json.Unmarshal(content, &blocks) == nil {
		var parts []string
		for _, bl := range blocks {
			if strings.EqualFold(bl.Type, "image") {
				if tok := b.renderACPContentBlock(acpContentBlock{Type: bl.Type, MimeType: bl.MimeType, Data: bl.Data, URI: bl.URI}); tok != "" {
					parts = append(parts, tok)
				}
				continue
			}
			if bl.Text != "" {
				parts = append(parts, bl.Text)
				continue
			}
			if len(bl.Content) > 0 {
				var inner acpContentBlock
				if json.Unmarshal(bl.Content, &inner) == nil {
					if rendered := b.renderACPContentBlock(inner); rendered != "" {
						parts = append(parts, rendered)
						continue
					}
				}
				if s := decodeACPValue(bl.Content); s != "" {
					parts = append(parts, s)
					continue
				}
			}
			if bl.Type == "diff" && strings.TrimSpace(bl.Path) != "" {
				parts = append(parts, "diff "+strings.TrimSpace(bl.Path))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	return ""
}

func extractACPToolOutput(rawOutput, content json.RawMessage) string {
	var zero *acpBridge
	return zero.extractACPToolOutput(rawOutput, content)
}

func extractACPToolDiff(content json.RawMessage) string {
	var blocks []struct {
		Type        string `json:"type"`
		Path        string `json:"path"`
		OldText     string `json:"oldText"`
		NewText     string `json:"newText"`
		Diff        string `json:"diff"`
		UnifiedDiff string `json:"unifiedDiff"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	for _, bl := range blocks {
		if bl.Type != "diff" {
			continue
		}
		if s := strings.TrimSpace(orStr(bl.UnifiedDiff, bl.Diff)); s != "" {
			return clip(s, maxDiff)
		}
		if bl.OldText != "" || bl.NewText != "" {
			if d, _ := buildUnifiedDiff(bl.OldText, bl.NewText, maxDiff); d != "" {
				return d
			}
		}
	}
	return ""
}

func decodeACPValue(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return s
	}
	return string(trimmed)
}

func isAskQuestionPerm(opts []acpPermOption) bool {
	for _, o := range opts {
		if o.OptionID == cursorAskQuestionSkipID {
			return true
		}
	}
	return false
}

func (b *acpBridge) handleServerRequest(f rpcFrame) {
	if f.Method != "session/request_permission" {
		_ = b.sendJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      f.ID,
			"error":   map[string]any{"code": -32601, "message": "method not supported: " + f.Method},
		})
		return
	}
	var p struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			ToolCallID string          `json:"toolCallId"`
			Title      string          `json:"title"`
			Kind       string          `json:"kind"`
			RawInput   json.RawMessage `json:"rawInput"`
			Content    json.RawMessage `json:"content"`
			Locations  []struct {
				Path string `json:"path"`
			} `json:"locations"`
		} `json:"toolCall"`
		Options []acpPermOption `json:"options"`
	}
	if json.Unmarshal(f.Params, &p) != nil {
		_ = b.sendJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      f.ID,
			"result":  map[string]any{"outcome": map[string]any{"outcome": "cancelled"}},
		})
		return
	}

	select {
	case <-b.done:
		b.sendPermOutcome(f.ID, "cancelled", "")
		return
	default:
	}
	isQuestion := isAskQuestionPerm(p.Options)
	b.stateMu.Lock()
	if b.working {
		b.turnHadOutput = true
	}
	b.stateMu.Unlock()

	// If bypass was enabled, approve tool permissions immediately without
	// blocking, but never auto-answer interactive model questions downgraded
	// from cursor/ask_question (marked with __ask_question_skip__).
	if b.cfg.Bypass && !isQuestion {
		if opt, ok := pickAllowOption(p.Options); ok {
			b.sendPermOutcome(f.ID, "selected", opt.OptionID)
			return
		}
	}

	if len(p.Options) == 0 {
		b.sendPermOutcome(f.ID, "cancelled", "")
		return
	}

	b.stateMu.Lock()
	cachedTitle := b.toolTitles[p.ToolCall.ToolCallID]
	cachedInput := b.toolInputs[p.ToolCall.ToolCallID]
	b.stateMu.Unlock()
	title := orStr(strings.TrimSpace(p.ToolCall.Title), orStr(cachedTitle, orStr(strings.TrimSpace(p.ToolCall.Kind), "Tool")))
	cmdSummary := orStr(formatACPToolInput(p.ToolCall.RawInput), cachedInput)
	if cmdSummary == "" {
		cmdSummary = strings.TrimSpace(extractACPToolOutput(nil, p.ToolCall.Content))
	}
	if cmdSummary == "" && len(p.ToolCall.Locations) > 0 {
		var locs []string
		for _, l := range p.ToolCall.Locations {
			if lp := strings.TrimSpace(l.Path); lp != "" {
				locs = append(locs, lp)
			}
		}
		cmdSummary = strings.Join(locs, ", ")
	}

	// Serialize interactive permission menus so concurrent requests queue
	// cleanly instead of overwriting activePerm or racing on permReply.
	b.permMu.Lock()
	defer b.permMu.Unlock()
	select {
	case <-b.done:
		b.sendPermOutcome(f.ID, "cancelled", "")
		return
	default:
	}

	// Drain any stale reply before waiting.
	drainBridgeReplies(b.permReply)

	b.stateMu.Lock()
	hadStream := b.streamedText
	b.streamedText = false
	b.stateMu.Unlock()
	if hadStream {
		b.printRaw("\n")
	}

	header := b.provider.DisplayName() + " 请求执行权限：" + title
	if isQuestion {
		header = b.provider.DisplayName() + " 提问：" + title
	}
	optLabels := make([]string, len(p.Options))
	for i, opt := range p.Options {
		optLabels[i] = orStr(strings.TrimSpace(opt.Name), opt.OptionID)
	}
	menuText, menuLines := renderBridgeMenu(header, cmdSummary, optLabels)

	req := &acpPermRequest{
		ID:         f.ID,
		Title:      title,
		Kind:       p.ToolCall.Kind,
		Command:    cmdSummary,
		IsQuestion: isQuestion,
		Options:    p.Options,
		Lines:      menuLines,
	}
	b.stateMu.Lock()
	b.activePerm = req
	b.stateMu.Unlock()

	b.printRaw(menuText)
	if isQuestion {
		b.reportAgent("blocked", "Question: "+title)
	} else {
		b.reportAgent("blocked", "Permission required: "+title)
	}

	var choice string
	select {
	case choice = <-b.permReply:
	case <-b.done:
		b.stateMu.Lock()
		b.activePerm = nil
		b.stateMu.Unlock()
		b.sendPermOutcome(f.ID, "cancelled", "")
		return
	}

	b.stateMu.Lock()
	b.activePerm = nil
	stillWorking := b.working
	b.stateMu.Unlock()

	// Erase the temporary approval menu so screenAsks() never false-triggers later.
	if seq := eraseBridgeMenuSeq(b.tty, menuLines); seq != "" {
		b.printRaw(seq)
	}

	reportResume := func(msg string) {
		if stillWorking {
			b.reportAgent("working", msg)
		} else {
			b.reportAgent("idle", "")
		}
	}

	if choice == "esc" {
		if opt, ok := pickRejectOption(p.Options); ok {
			b.printf("\x1b[33m[✗ 已拒绝: %s]\x1b[0m\n", title)
			reportResume("Permission rejected")
			b.sendPermOutcome(f.ID, "selected", opt.OptionID)
			return
		}
		b.printf("\x1b[33m[✗ 已取消: %s]\x1b[0m\n", title)
		reportResume("Permission cancelled")
		b.sendPermOutcome(f.ID, "cancelled", "")
		return
	}

	var picked acpPermOption
	found := false
	if idx, err := strconv.Atoi(choice); err == nil && idx >= 1 && idx <= len(p.Options) {
		picked, found = p.Options[idx-1], true
	} else if strings.EqualFold(choice, "y") && !isQuestion {
		picked, found = pickAllowOption(p.Options)
	} else if strings.EqualFold(choice, "n") {
		picked, found = pickRejectOption(p.Options)
	}
	if !found {
		picked = p.Options[0]
	}
	b.printf("\x1b[32m[✓ 已选择: %s · %s]\x1b[0m\n", orStr(picked.Name, picked.OptionID), title)
	reportResume("Continuing…")
	b.sendPermOutcome(f.ID, "selected", picked.OptionID)
}

func pickAllowOption(opts []acpPermOption) (acpPermOption, bool) {
	for _, o := range opts {
		if o.Kind == "allow_once" || o.Kind == "allow-once" || o.OptionID == "allow_once" || o.OptionID == "allow-once" {
			return o, true
		}
	}
	for _, o := range opts {
		if strings.HasPrefix(o.Kind, "allow") || strings.HasPrefix(o.OptionID, "allow") {
			return o, true
		}
	}
	return acpPermOption{}, false
}

func pickRejectOption(opts []acpPermOption) (acpPermOption, bool) {
	for _, o := range opts {
		if o.Kind == "reject_once" || o.Kind == "reject-once" || o.OptionID == "reject_once" || o.OptionID == "reject-once" {
			return o, true
		}
	}
	for _, o := range opts {
		if strings.HasPrefix(o.Kind, "reject") || strings.HasPrefix(o.OptionID, "reject") {
			return o, true
		}
	}
	return acpPermOption{}, false
}

func (b *acpBridge) sendPermOutcome(id json.RawMessage, outcome, optionID string) {
	out := map[string]any{"outcome": outcome}
	if optionID != "" {
		out["optionId"] = optionID
	}
	_ = b.sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  map[string]any{"outcome": out},
	})
}

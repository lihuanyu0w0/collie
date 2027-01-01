package collie

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// ---------------------------------------------------------------- ACP JSON-RPC transport

func (b *acpBridge) sendJSON(v any) error {
	return b.sendJSONWithTimeout(v, 15*time.Second)
}

func (b *acpBridge) sendJSONWithTimeout(v any, timeout time.Duration) error {
	_, err := b.sendJSONWithGuard(v, timeout, nil, nil)
	return err
}

// sendJSONWithGuard marshals v and, after acquiring writeMu, evaluates an
// optional canWrite predicate (lock order: writeMu -> stateMu; stateMu is
// never held across sendJSON). If canWrite returns false, the write is skipped
// cleanly. Optional onWrote runs while still holding writeMu once Write
// succeeds so state transitions are atomic with respect to subsequent writers.
func (b *acpBridge) sendJSONWithGuard(v any, timeout time.Duration, canWrite func() bool, onWrote func()) (bool, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	if canWrite != nil && !canWrite() {
		return false, nil
	}
	if b.acpIn == nil {
		return false, io.ErrClosedPipe
	}
	if timeout > 0 {
		if f, ok := b.acpIn.(*os.File); ok {
			if f.SetWriteDeadline(time.Now().Add(timeout)) == nil {
				defer f.SetWriteDeadline(time.Time{})
			}
		}
	}
	_, err = b.acpIn.Write(append(raw, '\n'))
	if err != nil {
		return false, err
	}
	if onWrote != nil {
		onWrote()
	}
	return true, nil
}

func (b *acpBridge) callACP(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := b.nextID.Add(1)
	ch := make(chan rpcFrame, 1)
	b.pendMu.Lock()
	if b.readClosed {
		b.pendMu.Unlock()
		return nil, io.EOF
	}
	b.pending[id] = ch
	b.pendMu.Unlock()
	defer func() {
		b.pendMu.Lock()
		delete(b.pending, id)
		b.pendMu.Unlock()
	}()
	if err := b.sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case resp, ok := <-ch:
		if !ok {
			return nil, io.EOF
		}
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	}
}

func (b *acpBridge) notifyACP(method string, params any) {
	_ = b.sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
}

const (
	acpReadBufBytes             = 256 * 1024
	acpMaxFrameBytes            = 16 * 1024 * 1024 // 16 MiB single-line frame limit (handles >=2 MiB tool outputs & multimodal payloads)
	acpOversizeHeadBytes        = 4096             // bounded header preview preserved when draining an oversize frame
	acpMaxPromptImages          = 8
	acpMaxPromptImageBytes      = 4 * 1024 * 1024
	acpMaxPromptImageTotalBytes = 10 * 1024 * 1024
	acpMaxInboundImageB64Bytes  = 8 * 1024 * 1024
)

// readACPLine reads one newline-delimited JSON-RPC frame up to maxBytes.
// If a frame exceeds maxBytes, the remainder of that line is drained cleanly
// and oversize=true is returned so the bridge stays alive instead of tearing down.
func readACPLine(r *bufio.Reader, maxBytes int) (line []byte, oversize bool, err error) {
	line, _, _, oversize, err = readACPLineWithMeta(r, maxBytes)
	return line, oversize, err
}

// readACPLineWithMeta reads one newline-delimited JSON-RPC frame up to maxBytes.
// When a frame exceeds maxBytes, it drains the remainder in bounded memory while
// returning a small prefix preview (head) and total byte count so the caller can
// fail pending RPC calls or reply to oversize server requests instead of hanging.
func readACPLineWithMeta(r *bufio.Reader, maxBytes int) (line []byte, head []byte, totalBytes int, oversize bool, err error) {
	if maxBytes <= 0 {
		maxBytes = acpMaxFrameBytes
	}
	for {
		frag, rerr := r.ReadSlice('\n')
		totalBytes += len(frag)
		if !oversize {
			if len(line)+len(frag) > maxBytes {
				oversize = true
				if len(line) > 0 {
					n := min(len(line), acpOversizeHeadBytes)
					head = append(head, line[:n]...)
				}
				if rem := acpOversizeHeadBytes - len(head); rem > 0 && len(frag) > 0 {
					head = append(head, frag[:min(len(frag), rem)]...)
				}
				line = nil
			} else if len(frag) > 0 {
				line = append(line, frag...)
			}
		} else if rem := acpOversizeHeadBytes - len(head); rem > 0 && len(frag) > 0 {
			head = append(head, frag[:min(len(frag), rem)]...)
		}
		if rerr == bufio.ErrBufferFull {
			continue
		}
		return line, head, totalBytes, oversize, rerr
	}
}

// extractOversizeRPCMeta scans a truncated JSON-RPC object prefix for top-level
// "id" and "method" fields so oversize responses/requests never deadlock callers.
func extractOversizeRPCMeta(head []byte) (id json.RawMessage, method string) {
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(head)))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, ""
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, ""
	}
	skipValue := func() bool {
		t, err := dec.Token()
		if err != nil {
			return false
		}
		d, isDelim := t.(json.Delim)
		if !isDelim {
			return true
		}
		if d != '{' && d != '[' {
			return false
		}
		depth := 1
		for depth > 0 {
			nt, err := dec.Token()
			if err != nil {
				return false
			}
			if nd, ok := nt.(json.Delim); ok {
				switch nd {
				case '{', '[':
					depth++
				case '}', ']':
					depth--
				}
			}
		}
		return true
	}
	for {
		kt, err := dec.Token()
		if err != nil {
			return id, method
		}
		if d, ok := kt.(json.Delim); ok && d == '}' {
			return id, method
		}
		key, ok := kt.(string)
		if !ok {
			return id, method
		}
		switch key {
		case "id":
			vt, err := dec.Token()
			if err != nil {
				return id, method
			}
			switch v := vt.(type) {
			case json.Number:
				id = json.RawMessage(v.String())
			case string:
				if raw, merr := json.Marshal(v); merr == nil {
					id = raw
				}
			case nil:
				id = json.RawMessage("null")
			case json.Delim:
				return id, method
			}
		case "method":
			vt, err := dec.Token()
			if err != nil {
				return id, method
			}
			if s, ok := vt.(string); ok {
				method = s
			}
		default:
			if !skipValue() {
				return id, method
			}
		}
		if len(id) > 0 && method != "" {
			return id, method
		}
	}
}

// readACPLoop reads newline-delimited JSON-RPC frames up to acpMaxFrameBytes (16 MiB)
// so large tool outputs, diffs, and multimodal payloads never silently drop.
func (b *acpBridge) readACPLoop() {
	r := bufio.NewReaderSize(b.acpOut, acpReadBufBytes)
	maxBytes := b.maxFrameBytes
	if maxBytes <= 0 {
		maxBytes = acpMaxFrameBytes
	}
	defer func() {
		b.pendMu.Lock()
		b.readClosed = true
		for id, ch := range b.pending {
			close(ch)
			delete(b.pending, id)
		}
		b.pendMu.Unlock()
	}()
	for {
		line, head, totalBytes, oversize, err := readACPLineWithMeta(r, maxBytes)
		if oversize {
			b.handleOversizeFrame(head, totalBytes, maxBytes)
		} else if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				var frame rpcFrame
				if json.Unmarshal(trimmed, &frame) == nil {
					b.dispatchACP(frame)
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (b *acpBridge) handleOversizeFrame(head []byte, totalBytes, maxBytes int) {
	msg := fmt.Sprintf("ACP frame exceeded %d bytes (%d bytes)", maxBytes, totalBytes)
	b.printf("\x1b[33m%s warning: %s\x1b[0m\n", b.provider.LogPrefix(), msg)
	id, method := extractOversizeRPCMeta(head)
	hasID := len(id) > 0 && string(id) != "null"
	switch {
	case hasID && method != "":
		_ = b.sendJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"error":   map[string]any{"code": -32603, "message": msg},
		})
	case hasID && method == "":
		b.dispatchACP(rpcFrame{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32001, Message: msg},
		})
	default:
		b.stateMu.Lock()
		skipLog := b.skipReplayLog
		b.stateMu.Unlock()
		if !skipLog {
			b.appendLog(acpLogEntry{Type: "error", Text: msg})
		}
	}
}

func (b *acpBridge) dispatchACP(f rpcFrame) {
	hasID := len(f.ID) > 0 && string(f.ID) != "null"
	if f.Method != "" && hasID {
		b.stateMu.Lock()
		working := b.working
		if working {
			b.turnHadOutput = true
		}
		b.stateMu.Unlock()
		if working {
			b.cancelWD.noteProgress()
		}
		b.requestWG.Add(1)
		go func() {
			defer b.requestWG.Done()
			b.handleServerRequest(f)
		}()
		return
	}
	if f.Method != "" {
		b.handleNotification(f)
		return
	}
	if hasID {
		var id int64
		if json.Unmarshal(f.ID, &id) == nil {
			b.pendMu.Lock()
			ch := b.pending[id]
			b.pendMu.Unlock()
			if ch != nil {
				select {
				case ch <- f:
				default:
				}
			}
		}
	}
}

// ACP capability objects are empty objects today; pointers distinguish
// advertising support ({}) from omitting it or returning null.
type acpAgentCapabilities struct {
	LoadSession        bool `json:"loadSession"`
	PromptCapabilities struct {
		Image           bool `json:"image"`
		Audio           bool `json:"audio"`
		EmbeddedContext bool `json:"embeddedContext"`
	} `json:"promptCapabilities"`
	SessionCapabilities struct {
		Resume *struct{} `json:"resume"`
		Close  *struct{} `json:"close"`
	} `json:"sessionCapabilities"`
}

type acpConfigChoice struct {
	Value string `json:"value"`
	Name  string `json:"name"`
	// ACP select choices may be grouped by provider rather than flat.
	Options []acpConfigChoice `json:"options"`
}

type acpConfigOption struct {
	ID           string            `json:"id"`
	Category     string            `json:"category"`
	CurrentValue string            `json:"currentValue"`
	Options      []acpConfigChoice `json:"options"`
}

func (o acpConfigOption) isModel() bool { return o.ID == "model" || o.Category == "model" }
func (o acpConfigOption) isEffort() bool {
	return o.ID == "effort" || o.ID == "thinking" || o.ID == "reasoning_effort" || o.Category == "thought_level"
}

func (o acpConfigOption) choices() []acpConfigChoice {
	var choices []acpConfigChoice
	for _, opt := range o.Options {
		if opt.Options != nil {
			choices = append(choices, opt.Options...)
		} else {
			choices = append(choices, opt)
		}
	}
	return choices
}

func acpModelTuple(value string) (provider, model string, ok bool) {
	var tuple []string
	if json.Unmarshal([]byte(value), &tuple) == nil && len(tuple) == 2 && tuple[0] != "" && tuple[1] != "" {
		return tuple[0], tuple[1], true
	}
	return "", "", false
}

func (o acpConfigOption) label(value string) string {
	for _, choice := range o.choices() {
		if choice.Value == value && choice.Name != "" {
			return choice.Name
		}
	}
	if o.isModel() {
		if provider, model, ok := acpModelTuple(value); ok {
			return provider + "/" + model
		}
	}
	return value
}

// Match the server's exact opaque value first, then its provider/model
// representation, then a short model ID (prefer the current provider if
// several providers advertise that ID). Legacy plain values pass through.
func resolveACPConfigValue(want string, opt acpConfigOption) string {
	choices := opt.choices()
	for _, choice := range choices {
		if choice.Value == want {
			return want
		}
	}
	if !opt.isModel() {
		return want
	}
	currentProvider, _, _ := acpModelTuple(opt.CurrentValue)
	shortMatch := ""
	ambiguous := false
	for _, choice := range choices {
		provider, model, ok := acpModelTuple(choice.Value)
		if !ok {
			continue
		}
		if provider+"/"+model == want {
			return choice.Value
		}
		if model == want {
			if provider == currentProvider {
				return choice.Value
			}
			if shortMatch != "" && shortMatch != choice.Value {
				ambiguous = true
			}
			shortMatch = choice.Value
		}
	}
	if !ambiguous && shortMatch != "" {
		return shortMatch
	}
	return want
}

func acpMethodMissing(err error) bool {
	var rpcErr *rpcError
	return errors.As(err, &rpcErr) && rpcErr.Code == -32601
}

func acpInternalError(err error) bool {
	var rpcErr *rpcError
	return errors.As(err, &rpcErr) && rpcErr.Code == -32603
}

func (b *acpBridge) setACPConfig(ctx context.Context, sid, id, value string) ([]acpConfigOption, error) {
	setCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	params := map[string]any{"sessionId": sid, "configId": id, "value": value}
	raw, err := b.callACP(setCtx, "session/set_config_option", params)
	if acpMethodMissing(err) {
		raw, err = b.callACP(setCtx, "session/config/set", params)
	}
	if err != nil {
		return nil, err
	}
	var result struct {
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	_ = json.Unmarshal(raw, &result)
	return result.ConfigOptions, nil
}

func (b *acpBridge) warnConfigSetError(id, want string, err error) {
	if !acpMethodMissing(err) {
		b.printf("\x1b[33m%s warning: session/set_config_option %s=%s: %v\x1b[0m\n", b.provider.LogPrefix(), id, want, err)
	}
}

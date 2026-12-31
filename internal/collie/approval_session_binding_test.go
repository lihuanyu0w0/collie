package collie

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func doOwnerReqWithHeaders(t *testing.T, hub *testPeerHub, method, path string, body any, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, hub.http.URL+path, rd)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+hub.token)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp, buf.Bytes()
}

func TestApprovalTokenStrictSessionPaneThreadBindingAndReplay(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "approval-sess-bind")
	digest := testSHA256Hex("deploy release notes")

	// Simulate an active canonical router session S1 on pane p-router-1.
	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("p-router-1", "claude", "sess-router-A", time.Now())
	hub.sup.st.Workers["wk-other"] = &Worker{
		ID: "w_other", Name: "wk-other", Kind: "codex", Thread: mainThread,
		PaneID: "p-worker-2", Session: "sess-worker-B", Status: workerStatusWorking,
	}
	hub.sup.mu.Unlock()

	// Issue an approval card from router session S1 (inherits canonical session & pane).
	entryID, pendRec := createReplyApprovalCard(t, hub, map[string]any{
		"text":                    "Publish release note?",
		"thread":                  mainThread,
		"options":                 []string{"Publish", "Cancel"},
		"approval_action":         "plugin:release:publish",
		"approval_target":         "repo:collie",
		"approval_payload_sha256": digest,
	})
	if pendRec.SessionID != "sess-router-A" || pendRec.PaneID != "p-router-1" || pendRec.ExplicitSession {
		t.Fatalf("pending approval missing implicit canonical session binding: %+v", pendRec)
	}

	// Cross-session card pick attempt must be rejected (409) without mutating/revoking card.
	if r, b := hub.doOwner("POST", "/api/super/say", map[string]any{
		"re":         entryID,
		"pick":       true,
		"text":       "Publish",
		"session_id": "sess-hijack-Z",
	}); r.StatusCode != http.StatusConflict || !strings.Contains(string(b), `"code":"approval_session_mismatch"`) {
		t.Fatalf("cross-session pick expected 409 approval_session_mismatch, got %d %s", r.StatusCode, b)
	}
	if rec, ok := hub.sup.approvalStatusForEntry(entryID); !ok || rec.Status != approvalStatusPending {
		t.Fatalf("rejected cross-session pick mutated approval state: %+v", rec)
	}

	// Cross-thread card pick attempt must also be rejected without activating.
	if r, b := hub.doOwner("POST", "/api/super/say", map[string]any{
		"re":     entryID,
		"pick":   true,
		"text":   "Publish",
		"thread": "chat:other-thread",
	}); r.StatusCode != http.StatusConflict || !strings.Contains(string(b), `"code":"approval_session_mismatch"`) {
		t.Fatalf("cross-thread pick expected 409 approval_session_mismatch, got %d %s", r.StatusCode, b)
	}

	// Valid human pick activates token (preserves session_id and pane_id in SQLite).
	actRec := activateReplyApprovalCard(t, hub, entryID, "Publish")
	if actRec.Status != approvalStatusActive || actRec.SessionID != "sess-router-A" || actRec.PaneID != "p-router-1" {
		t.Fatalf("activated approval lost session binding: %+v", actRec)
	}

	// Drop in-memory approval cache to prove session_id and pane_id survive SQLite reload.
	hub.sup.mu.Lock()
	hub.sup.approvalTokens = nil
	hub.sup.approvalLoaded = false
	hub.sup.mu.Unlock()

	// 1) Wrong session_id on implicit router-bound token -> 403 session_mismatch (token remains active).
	if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
		"token":          actRec.Token,
		"action":         "plugin:release:publish",
		"target":         "repo:collie",
		"payload_sha256": digest,
		"session_id":     "sess-router-B",
	}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
		t.Fatalf("wrong session_id expected 403 session_mismatch, got %d %s", r.StatusCode, b)
	}

	// 2) Unknown pane_id on implicit router-bound token -> 403 session_mismatch.
	if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
		"token":          actRec.Token,
		"action":         "plugin:release:publish",
		"target":         "repo:collie",
		"payload_sha256": digest,
		"pane_id":        "p-unknown-99",
	}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
		t.Fatalf("wrong pane_id expected 403 session_mismatch, got %d %s", r.StatusCode, b)
	}

	// 3) Worker pane stealing Router's token via X-Collie-Pane-ID -> 403 session_mismatch.
	if r, b := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
		"token":          actRec.Token,
		"action":         "plugin:release:publish",
		"target":         "repo:collie",
		"payload_sha256": digest,
	}, map[string]string{headerColliePaneID: "p-worker-2"}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
		t.Fatalf("worker pane hijack expected 403 session_mismatch, got %d %s", r.StatusCode, b)
	}

	// 4) Cross-thread consume -> 403 thread_mismatch.
	if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
		"token":          actRec.Token,
		"action":         "plugin:release:publish",
		"target":         "repo:collie",
		"payload_sha256": digest,
		"session_id":     "sess-router-A",
		"thread":         "chat:other-thread",
	}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"thread_mismatch"`) {
		t.Fatalf("cross-thread consume expected 403 thread_mismatch, got %d %s", r.StatusCode, b)
	}

	// 5) Exact matching pane header (resolving to sess-router-A) succeeds -> 200 OK.
	rOK, bOK := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
		"token":          actRec.Token,
		"action":         "plugin:release:publish",
		"target":         "repo:collie",
		"payload_sha256": digest,
		"thread":         mainThread,
	}, map[string]string{headerColliePaneID: "p-router-1"})
	if rOK.StatusCode != http.StatusOK || !strings.Contains(string(bOK), `"session_id":"sess-router-A"`) {
		t.Fatalf("matching session consume expected 200 with session_id receipt, got %d %s", rOK.StatusCode, bOK)
	}

	// 6) Replay with exact same matching session -> 409 already_used.
	if rRep, bRep := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
		"token":          actRec.Token,
		"action":         "plugin:release:publish",
		"target":         "repo:collie",
		"payload_sha256": digest,
		"session_id":     "sess-router-A",
	}, map[string]string{headerColliePaneID: "p-router-1"}); rRep.StatusCode != http.StatusConflict || !strings.Contains(string(bRep), `"code":"already_used"`) {
		t.Fatalf("replay consume expected 409 already_used, got %d %s", rRep.StatusCode, bRep)
	}

	// 7) Non-strict --confirm validation rejects a token after canonical router session rotated.
	entryRot, _ := createReplyApprovalCard(t, hub, map[string]any{
		"text":            "Send after rotation?",
		"options":         []string{"Send", "Cancel"},
		"approval_action": "feishu_reply",
		"approval_target": "oc_123:om_456",
	})
	actRot := activateReplyApprovalCard(t, hub, entryRot, "Send")
	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("p-router-2", "codex", "sess-router-ROTATED", time.Now())
	hub.sup.mu.Unlock()
	if err := hub.sup.validateApprovalTokenWithContext(actRot.Token, approvalActionFeishuReply, "oc_123:om_456", "", approvalContext{}); approvalErrCode(err) != "approval_session_mismatch" {
		t.Fatalf("post-rotation validation expected approval_session_mismatch, got err=%v", err)
	}
}

func TestApprovalTokenImplicitRouterBindingV053CompatAndRotation(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "approval-v053-compat")
	digest := testSHA256Hex("v0.5.3 plugin outbound payload")

	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("p-router-1", "claude", "sess-router-A", time.Now())
	hub.sup.st.Workers["wk-other"] = &Worker{
		ID: "w_other", Name: "wk-other", Kind: "codex", Thread: mainThread,
		PaneID: "p-worker-2", Session: "sess-worker-B", Status: workerStatusWorking,
	}
	hub.sup.mu.Unlock()

	t.Run("implicit_router_token_allows_v053_consume_without_session_or_pane", func(t *testing.T) {
		entryID, pendRec := createReplyApprovalCard(t, hub, map[string]any{
			"text":                    "Publish plugin message?",
			"pane":                    "p-router-1",
			"thread":                  mainThread,
			"options":                 []string{"Send", "Cancel"},
			"approval_action":         "plugin:notifier:send",
			"approval_target":         "room:ops",
			"approval_payload_sha256": digest,
		})
		if pendRec.SessionID != "sess-router-A" || pendRec.PaneID != "p-router-1" || pendRec.ExplicitSession {
			t.Fatalf("expected implicit router binding (explicit_session=false), got %+v", pendRec)
		}

		actRec := activateReplyApprovalCard(t, hub, entryID, "Send")
		if actRec.Status != approvalStatusActive || actRec.ExplicitSession {
			t.Fatalf("unexpected activated implicit record: %+v", actRec)
		}

		// Reload from SQLite to confirm explicit_session=0 persists across restarts.
		hub.sup.mu.Lock()
		hub.sup.approvalTokens = nil
		hub.sup.approvalLoaded = false
		hub.sup.mu.Unlock()

		// Scope checks remain strictly enforced even when session_id/pane_id are omitted.
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":          actRec.Token,
			"action":         "plugin:notifier:wrong",
			"target":         "room:ops",
			"payload_sha256": digest,
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"action_mismatch"`) {
			t.Fatalf("wrong action expected 403 action_mismatch, got %d %s", r.StatusCode, b)
		}
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":          actRec.Token,
			"action":         "plugin:notifier:send",
			"target":         "room:wrong",
			"payload_sha256": digest,
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"target_mismatch"`) {
			t.Fatalf("wrong target expected 403 target_mismatch, got %d %s", r.StatusCode, b)
		}
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":          actRec.Token,
			"action":         "plugin:notifier:send",
			"target":         "room:ops",
			"payload_sha256": testSHA256Hex("tampered"),
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"payload_mismatch"`) {
			t.Fatalf("wrong payload expected 403 payload_mismatch, got %d %s", r.StatusCode, b)
		}

		// Mismatched caller-supplied session_id / pane_id are still rejected with 403 session_mismatch.
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":          actRec.Token,
			"action":         "plugin:notifier:send",
			"target":         "room:ops",
			"payload_sha256": digest,
			"session_id":     "sess-router-WRONG",
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
			t.Fatalf("wrong session_id expected 403 session_mismatch, got %d %s", r.StatusCode, b)
		}
		if r, b := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
			"token":          actRec.Token,
			"action":         "plugin:notifier:send",
			"target":         "room:ops",
			"payload_sha256": digest,
		}, map[string]string{headerColliePaneID: "p-worker-2"}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
			t.Fatalf("wrong worker pane header expected 403 session_mismatch, got %d %s", r.StatusCode, b)
		}
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":          actRec.Token,
			"action":         "plugin:notifier:send",
			"target":         "room:ops",
			"payload_sha256": digest,
			"pane_id":        "p-unknown-42",
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
			t.Fatalf("wrong pane_id expected 403 session_mismatch, got %d %s", r.StatusCode, b)
		}

		// Pure v0.5.3 request omitting session_id and pane_id succeeds -> 200 OK.
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":          actRec.Token,
			"action":         "plugin:notifier:send",
			"target":         "room:ops",
			"payload_sha256": digest,
		}); r.StatusCode != http.StatusOK || !strings.Contains(string(b), `"ok":true`) {
			t.Fatalf("v0.5.3 consume without session_id/pane_id expected 200 OK, got %d %s", r.StatusCode, b)
		}

		// Single-use replay without session_id/pane_id -> 409 already_used.
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":          actRec.Token,
			"action":         "plugin:notifier:send",
			"target":         "room:ops",
			"payload_sha256": digest,
		}); r.StatusCode != http.StatusConflict || !strings.Contains(string(b), `"code":"already_used"`) {
			t.Fatalf("replay without session_id/pane_id expected 409 already_used, got %d %s", r.StatusCode, b)
		}

		// Paired machine device token can also consume an implicit router token without session_id/pane_id.
		const machineToken = "tok-paired-machine-1"
		machineHash := hashToken(machineToken)
		hub.srv.auths.mu.Lock()
		hub.srv.auths.devices[machineHash] = &Device{
			ID: "dev-machine-1", Name: "paired-worker-host", Kind: "machine", Hash: machineHash,
		}
		hub.srv.auths.mu.Unlock()
		entryMachine, _ := createReplyApprovalCard(t, hub, map[string]any{
			"text":            "Approve paired machine action?",
			"options":         []string{"Approve", "Cancel"},
			"approval_action": "plugin:runner:exec",
			"approval_target": "job:42",
		})
		actMachine := activateReplyApprovalCard(t, hub, entryMachine, "Approve")
		if r, b := postApprovalConsumeRaw(t, hub.http.URL, machineToken, map[string]any{
			"token":  actMachine.Token,
			"action": "plugin:runner:exec",
			"target": "job:42",
		}); r.StatusCode != http.StatusOK || !strings.Contains(string(b), `"ok":true`) {
			t.Fatalf("paired machine v0.5.3 consume expected 200 OK, got %d %s", r.StatusCode, b)
		}
	})

	t.Run("explicit_approval_session_requires_matching_session_on_consume", func(t *testing.T) {
		cliBody, err := parseReply([]string{
			"Run sensitive action?",
			"--opt", "Approve",
			"--opt", "Cancel",
			"--approval-action", "plugin:ops:run",
			"--approval-session", "sess-router-A",
		}, nil, true)
		if err != nil {
			t.Fatalf("parseReply --approval-session failed: %v", err)
		}
		if cliBody["approval_session"] != "sess-router-A" {
			t.Fatalf("parseReply approval_session = %v, want sess-router-A", cliBody["approval_session"])
		}

		// Explicitly bind to the SAME session as the active canonical router to prove
		// explicit_session=1 is persisted and enforced separately from implicit binding.
		entryExp, pendExp := createReplyApprovalCard(t, hub, map[string]any{
			"text":             "Run strict session-bound op?",
			"thread":           mainThread,
			"options":          []string{"Approve", "Cancel"},
			"approval_action":  "plugin:ops:strict",
			"approval_session": "sess-router-A",
		})
		if !pendExp.ExplicitSession || pendExp.SessionID != "sess-router-A" {
			t.Fatalf("expected explicit_session=true for --approval-session card, got %+v", pendExp)
		}

		// Human pick from UI passing thread without session_id must still activate cleanly.
		if r, b := hub.doOwner("POST", "/api/super/say", map[string]any{
			"re":     entryExp,
			"pick":   true,
			"text":   "Approve",
			"thread": mainThread,
		}); r.StatusCode != http.StatusOK {
			t.Fatalf("UI pick on explicit-session card expected 200, got %d %s", r.StatusCode, b)
		}
		actExp, ok := hub.sup.approvalStatusForEntry(entryExp)
		if !ok || actExp.Status != approvalStatusActive || !actExp.ExplicitSession {
			t.Fatalf("expected active explicit-session token, got %+v ok=%v", actExp, ok)
		}

		// Drop in-memory cache to confirm explicit_session=1 survives SQLite reload.
		hub.sup.mu.Lock()
		hub.sup.approvalTokens = nil
		hub.sup.approvalLoaded = false
		hub.sup.mu.Unlock()

		// Omitting session_id/pane_id MUST fail closed with 403 session_mismatch (token stays active).
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":  actExp.Token,
			"action": "plugin:ops:strict",
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
			t.Fatalf("explicit-session consume omitting session_id expected 403 session_mismatch, got %d %s", r.StatusCode, b)
		}

		// Non-strict --confirm validation omitting session_id also fails closed for explicit session tokens.
		if err := hub.sup.validateApprovalTokenWithContext(actExp.Token, "plugin:ops:strict", "", "", approvalContext{}); approvalErrCode(err) != "approval_session_mismatch" {
			t.Fatalf("explicit-session validate omitting session_id expected approval_session_mismatch, got err=%v", err)
		}

		// Wrong session_id -> 403 session_mismatch.
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":      actExp.Token,
			"action":     "plugin:ops:strict",
			"session_id": "sess-wrong",
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
			t.Fatalf("explicit-session consume with wrong session_id expected 403 session_mismatch, got %d %s", r.StatusCode, b)
		}

		// Matching session_id succeeds -> 200 OK.
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":      actExp.Token,
			"action":     "plugin:ops:strict",
			"session_id": "sess-router-A",
		}); r.StatusCode != http.StatusOK || !strings.Contains(string(b), `"ok":true`) {
			t.Fatalf("explicit-session consume with matching session_id expected 200 OK, got %d %s", r.StatusCode, b)
		}
	})

	t.Run("implicit_router_token_invalidated_after_router_rotation", func(t *testing.T) {
		entryRot, pendRot := createReplyApprovalCard(t, hub, map[string]any{
			"text":            "Approve action before router rotation?",
			"options":         []string{"Approve", "Cancel"},
			"approval_action": "plugin:notifier:rotate",
			"approval_target": "room:rotate",
		})
		if pendRot.ExplicitSession || pendRot.SessionID != "sess-router-A" {
			t.Fatalf("expected implicit router binding before rotation, got %+v", pendRot)
		}
		actRot := activateReplyApprovalCard(t, hub, entryRot, "Approve")

		// Also create a standalone explicit-session token before rotation to confirm
		// explicit non-router bindings stay bound to their explicit session ID.
		entryStandalone, _ := createReplyApprovalCard(t, hub, map[string]any{
			"text":             "Approve standalone explicit session op?",
			"options":          []string{"Approve", "Cancel"},
			"approval_action":  "plugin:ops:standalone",
			"approval_session": "sess-standalone-9",
		})
		actStandalone := activateReplyApprovalCard(t, hub, entryStandalone, "Approve")

		// Rotate canonical router session to S2.
		hub.sup.mu.Lock()
		hub.sup.recordCanonicalRouterLaunchLocked("p-router-2", "codex", "sess-router-ROTATED", time.Now())
		hub.sup.mu.Unlock()

		// 1) Implicit token omitting session_id/pane_id -> 403 session_mismatch after rotation.
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":  actRot.Token,
			"action": "plugin:notifier:rotate",
			"target": "room:rotate",
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
			t.Fatalf("post-rotation implicit consume (omitted session) expected 403 session_mismatch, got %d %s", r.StatusCode, b)
		}

		// 2) Implicit token echoing stale old session_id -> 403 session_mismatch after rotation.
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":      actRot.Token,
			"action":     "plugin:notifier:rotate",
			"target":     "room:rotate",
			"session_id": "sess-router-A",
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
			t.Fatalf("post-rotation implicit consume (stale session_id) expected 403 session_mismatch, got %d %s", r.StatusCode, b)
		}

		// 3) Worker pane, unknown pane, and superseded old router pane are still rejected -> 403 session_mismatch.
		for _, tc := range []struct {
			name    string
			pane    string
			session string
		}{
			{"worker_pane", "p-worker-2", ""},
			{"worker_pane_spoof_old_session", "p-worker-2", "sess-router-A"},
			{"worker_pane_spoof_new_session", "p-worker-2", "sess-router-ROTATED"},
			{"superseded_old_router_pane", "p-router-1", ""},
			{"unknown_pane", "p-unknown-42", ""},
		} {
			body := map[string]any{
				"token":  actRot.Token,
				"action": "plugin:notifier:rotate",
				"target": "room:rotate",
			}
			if tc.session != "" {
				body["session_id"] = tc.session
			}
			if r, b := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", body, map[string]string{headerColliePaneID: tc.pane}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
				t.Fatalf("post-rotation %s expected 403 session_mismatch, got %d %s", tc.name, r.StatusCode, b)
			}
		}

		// 4) Non-strict --confirm validation omitting pane/session still invalidates post-rotation implicit token.
		if err := hub.sup.validateApprovalTokenWithContext(actRot.Token, "plugin:notifier:rotate", "room:rotate", "", approvalContext{}); approvalErrCode(err) != "approval_session_mismatch" {
			t.Fatalf("post-rotation implicit validate expected approval_session_mismatch, got err=%v", err)
		}

		// 5) Active new router pane CAN consume the router-role token across rotation
		// while preserving strict action/target/single-use enforcement.
		if r, b := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
			"token":  actRot.Token,
			"action": "plugin:notifier:wrong",
			"target": "room:rotate",
		}, map[string]string{headerColliePaneID: "p-router-2"}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"action_mismatch"`) {
			t.Fatalf("active new router pane with wrong action expected 403 action_mismatch, got %d %s", r.StatusCode, b)
		}
		if r, b := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
			"token":  actRot.Token,
			"action": "plugin:notifier:rotate",
			"target": "room:rotate",
		}, map[string]string{headerColliePaneID: "p-router-2"}); r.StatusCode != http.StatusOK || !strings.Contains(string(b), `"ok":true`) {
			t.Fatalf("post-rotation implicit consume by active new router pane expected 200 OK, got %d %s", r.StatusCode, b)
		}
		if r, b := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
			"token":  actRot.Token,
			"action": "plugin:notifier:rotate",
			"target": "room:rotate",
		}, map[string]string{headerColliePaneID: "p-router-2"}); r.StatusCode != http.StatusConflict || !strings.Contains(string(b), `"code":"already_used"`) {
			t.Fatalf("replay by active new router pane expected 409 already_used, got %d %s", r.StatusCode, b)
		}

		// 6) Standalone explicit-session token still rejects missing session and new router pane without matching session.
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":  actStandalone.Token,
			"action": "plugin:ops:standalone",
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
			t.Fatalf("standalone explicit token omitting session expected 403 session_mismatch, got %d %s", r.StatusCode, b)
		}
		if r, b := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
			"token":  actStandalone.Token,
			"action": "plugin:ops:standalone",
		}, map[string]string{headerColliePaneID: "p-router-2"}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
			t.Fatalf("standalone explicit token from active new router pane expected 403 session_mismatch, got %d %s", r.StatusCode, b)
		}
		if r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
			"token":      actStandalone.Token,
			"action":     "plugin:ops:standalone",
			"session_id": "sess-standalone-9",
		}); r.StatusCode != http.StatusOK || !strings.Contains(string(b), `"ok":true`) {
			t.Fatalf("standalone explicit token with matching session expected 200 OK, got %d %s", r.StatusCode, b)
		}
	})

	t.Run("in_memory_fallback_matches_sqlite_semantics", func(t *testing.T) {
		now := time.Now()
		sp := &Super{
			st: &State{routerKV: map[string]string{}},
		}
		sp.approvalTokens = map[string]*approvalToken{
			"apv_mem_implicit": {
				Token: "apv_mem_implicit", EntryID: "e1", Thread: mainThread,
				Action: "plugin:mem:send", SessionID: "sess-mem-A", PaneID: "p-mem-1",
				ExplicitSession: false, Status: approvalStatusActive,
				CreatedAt: now, ActivatedAt: now, ExpiresAt: now.Add(time.Hour),
			},
			"apv_mem_implicit_rot": {
				Token: "apv_mem_implicit_rot", EntryID: "e2", Thread: mainThread,
				Action: "plugin:mem:send", SessionID: "sess-mem-A", PaneID: "p-mem-1",
				ExplicitSession: false, Status: approvalStatusActive,
				CreatedAt: now, ActivatedAt: now, ExpiresAt: now.Add(time.Hour),
			},
			"apv_mem_explicit": {
				Token: "apv_mem_explicit", EntryID: "e3", Thread: mainThread,
				Action: "plugin:mem:send", SessionID: "sess-mem-A", PaneID: "p-mem-1",
				ExplicitSession: true, Status: approvalStatusActive,
				CreatedAt: now, ActivatedAt: now, ExpiresAt: now.Add(time.Hour),
			},
		}
		sp.approvalLoaded = true
		sp.recordCanonicalRouterLaunchLocked("p-mem-1", "claude", "sess-mem-A", now)

		if _, err := sp.consumeApprovalTokenStrictWithContext("apv_mem_explicit", "plugin:mem:send", "", "", approvalContext{}); approvalErrCode(err) != "session_mismatch" {
			t.Fatalf("in-memory explicit omit expected session_mismatch, got %v", err)
		}
		if _, err := sp.consumeApprovalTokenStrictWithContext("apv_mem_implicit", "plugin:mem:send", "", "", approvalContext{SessionID: "sess-wrong"}); approvalErrCode(err) != "session_mismatch" {
			t.Fatalf("in-memory implicit wrong session expected session_mismatch, got %v", err)
		}
		if res, err := sp.consumeApprovalTokenStrictWithContext("apv_mem_implicit", "plugin:mem:send", "", "", approvalContext{}); err != nil || res == nil {
			t.Fatalf("in-memory implicit omit expected success, got res=%+v err=%v", res, err)
		}

		sp.recordCanonicalRouterLaunchLocked("p-mem-2", "codex", "sess-mem-ROTATED", now.Add(time.Second))
		if _, err := sp.consumeApprovalTokenStrictWithContext("apv_mem_implicit_rot", "plugin:mem:send", "", "", approvalContext{}); approvalErrCode(err) != "session_mismatch" {
			t.Fatalf("in-memory post-rotation implicit omit expected session_mismatch, got %v", err)
		}
		sp.st.Workers = map[string]*Worker{
			"wk-mem": {Name: "wk-mem", PaneID: "p-mem-worker", Session: "sess-mem-wk", Status: workerStatusWorking},
		}
		if _, err := sp.consumeApprovalTokenStrictWithContext("apv_mem_implicit_rot", "plugin:mem:send", "", "", approvalContext{PaneID: "p-mem-worker"}); approvalErrCode(err) != "session_mismatch" {
			t.Fatalf("in-memory worker pane expected session_mismatch, got %v", err)
		}
		if res, err := sp.consumeApprovalTokenStrictWithContext("apv_mem_implicit_rot", "plugin:mem:send", "", "", approvalContext{PaneID: "p-mem-2"}); err != nil || res == nil {
			t.Fatalf("in-memory active new router pane expected success, got res=%+v err=%v", res, err)
		}
	})
}

func TestApprovalTokensExplicitSessionMigrationCompat(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "pre_explicit_session.db")

	// Seed a SQLite DB with session_id/pane_id present but predating explicit_session.
	rawDB, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	preDDL := `
	CREATE TABLE approval_tokens (
		token           TEXT PRIMARY KEY,
		entry_id        TEXT NOT NULL,
		thread          TEXT NOT NULL DEFAULT '',
		action          TEXT NOT NULL DEFAULT '',
		target          TEXT NOT NULL DEFAULT '',
		payload_sha256  TEXT NOT NULL DEFAULT '',
		session_id      TEXT NOT NULL DEFAULT '',
		pane_id         TEXT NOT NULL DEFAULT '',
		options_json    TEXT NOT NULL DEFAULT '[]',
		approve_opts    TEXT NOT NULL DEFAULT '[]',
		status          TEXT NOT NULL,
		picked_option   TEXT NOT NULL DEFAULT '',
		trigger_id      TEXT NOT NULL DEFAULT '',
		created_at      INTEGER NOT NULL,
		activated_at    INTEGER NOT NULL DEFAULT 0,
		expires_at      INTEGER NOT NULL,
		used_at         INTEGER NOT NULL DEFAULT 0,
		used_action     TEXT NOT NULL DEFAULT '',
		used_target     TEXT NOT NULL DEFAULT ''
	);`
	if _, err := rawDB.Exec(preDDL); err != nil {
		rawDB.Close()
		t.Fatalf("create pre-migration approval_tokens: %v", err)
	}
	now := time.Now().Unix()
	if _, err := rawDB.Exec(`
		INSERT INTO approval_tokens(
			token, entry_id, thread, action, target, payload_sha256, session_id, pane_id,
			options_json, approve_opts, status, picked_option, trigger_id, created_at, activated_at, expires_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, "apv_pre_mig_router", "e_pre_1", mainThread, "plugin:bridge:send", "room:1", "",
		"sess-router-A", "p-router-1", `["Send","Cancel"]`, `["Send"]`, approvalStatusActive, "Send", "t_pre_1",
		now-60, now-30, now+3600); err != nil {
		rawDB.Close()
		t.Fatalf("seed pre-migration token: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close pre-migration sqlite: %v", err)
	}

	db, err := openDB(dbPath)
	if err != nil {
		t.Fatalf("openDB on pre-migration db: %v", err)
	}
	defer db.Close()

	hasCol, err := tableHasColumn(db, "approval_tokens", "explicit_session")
	if err != nil || !hasCol {
		t.Fatalf("expected explicit_session column after migration: has=%v err=%v", hasCol, err)
	}
	if err := migrateDB(db); err != nil {
		t.Fatalf("second migrateDB must be idempotent: %v", err)
	}

	sp := &Super{db: db, st: &State{routerKV: map[string]string{}}}
	sp.recordCanonicalRouterLaunchLocked("p-router-1", "claude", "sess-router-A", time.Unix(now, 0))

	rec := sp.lookupApprovalTokenLocked("apv_pre_mig_router")
	if rec == nil || rec.SessionID != "sess-router-A" || rec.PaneID != "p-router-1" || rec.ExplicitSession {
		t.Fatalf("migrated token mismatch: %+v", rec)
	}

	// Migrated active token defaults to explicit_session=0 so v0.5.3 callers succeed without session_id.
	res, err := sp.consumeApprovalTokenStrict("apv_pre_mig_router", "plugin:bridge:send", "room:1", "")
	if err != nil || res == nil || res.Token != "apv_pre_mig_router" {
		t.Fatalf("consume migrated implicit token failed: res=%+v err=%v", res, err)
	}

	// Newly persisted explicit_session=1 token survives reload and fails closed when session_id is omitted.
	expRec := &approvalToken{
		Token:           "apv_post_mig_explicit",
		EntryID:         "e_post_1",
		Thread:          mainThread,
		Action:          "plugin:bridge:send",
		Target:          "room:2",
		SessionID:       "sess-router-A",
		PaneID:          "p-router-1",
		ExplicitSession: true,
		Status:          approvalStatusActive,
		CreatedAt:       time.Unix(now, 0),
		ActivatedAt:     time.Unix(now, 0),
		ExpiresAt:       time.Unix(now+3600, 0),
	}
	sp.mu.Lock()
	if err := sp.persistApprovalTokenLocked(expRec); err != nil {
		sp.mu.Unlock()
		t.Fatalf("persist explicit token: %v", err)
	}
	sp.approvalTokens = nil
	sp.approvalLoaded = false
	sp.mu.Unlock()

	if _, err := sp.consumeApprovalTokenStrict("apv_post_mig_explicit", "plugin:bridge:send", "room:2", ""); approvalErrCode(err) != "session_mismatch" {
		t.Fatalf("post-migration explicit token omitting session expected session_mismatch, got %v", err)
	}
	resExp, err := sp.consumeApprovalTokenStrictWithContext("apv_post_mig_explicit", "plugin:bridge:send", "room:2", "", approvalContext{SessionID: "sess-router-A"})
	if err != nil || resExp == nil || resExp.Token != "apv_post_mig_explicit" {
		t.Fatalf("post-migration explicit token with matching session failed: res=%+v err=%v", resExp, err)
	}
}

func TestApprovalTokenSessionBindingConcurrentConsumeRace(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "approval-sess-race")

	entryID, _ := createReplyApprovalCard(t, hub, map[string]any{
		"text":             "Approve single-use action?",
		"options":          []string{"Approve", "Cancel"},
		"approval_action":  "plugin:ops:run",
		"approval_session": "sess-exact-1",
	})
	act := activateReplyApprovalCard(t, hub, entryID, "Approve")

	const total = 16
	var okCount, mismatchCount, usedCount atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(total)
	for i := 0; i < total; i++ {
		i := i
		go func() {
			defer wg.Done()
			<-start
			sess := "sess-exact-1"
			if i%2 == 1 {
				sess = "sess-wrong-2"
			}
			r, b := hub.doOwner("POST", "/api/super/approvals/consume", map[string]any{
				"token":      act.Token,
				"action":     "plugin:ops:run",
				"session_id": sess,
			})
			switch {
			case r.StatusCode == http.StatusOK:
				okCount.Add(1)
			case r.StatusCode == http.StatusForbidden && strings.Contains(string(b), `"code":"session_mismatch"`):
				mismatchCount.Add(1)
			case r.StatusCode == http.StatusConflict && strings.Contains(string(b), `"code":"already_used"`):
				usedCount.Add(1)
			default:
				t.Errorf("unexpected response for worker %d (sess=%s): HTTP %d %s", i, sess, r.StatusCode, b)
			}
		}()
	}
	close(start)
	wg.Wait()

	if okCount.Load() != 1 {
		t.Fatalf("concurrent consume okCount = %d, want strictly 1", okCount.Load())
	}
	if mismatchCount.Load() != total/2 {
		t.Fatalf("concurrent consume wrong-session mismatchCount = %d, want %d", mismatchCount.Load(), total/2)
	}
	if usedCount.Load() != total/2-1 {
		t.Fatalf("concurrent consume already_used count = %d, want %d", usedCount.Load(), total/2-1)
	}
}

func TestInteractiveAskBeforeToolSessionDialogBindingAndReplay(t *testing.T) {
	t.Parallel()

	promptA := strings.Join([]string{
		"────────────────────────────────────────",
		"Do you want to allow running `git status`?",
		"❯ 1. Yes, allow once",
		"  2. No, cancel",
		"Enter to confirm · Esc to cancel",
	}, "\n")
	promptB := strings.Join([]string{
		"────────────────────────────────────────",
		"Do you want to allow running `rm -rf ./dist`?",
		"❯ 1. Yes, allow once",
		"  2. No, cancel",
		"Enter to confirm · Esc to cancel",
	}, "\n")

	srv, sp, mock, _ := newQuotaFallbackTestEnv(t, promptA)
	wkPane := "w2:p2"
	mock.mu.Lock()
	mock.panes = append(mock.panes, workerErrMockPane{
		paneID:  wkPane,
		wsID:    "w2",
		name:    "wk-ask",
		kind:    "claude",
		status:  "blocked",
		session: "sess-wk-A",
		screen:  promptA,
	})
	mock.mu.Unlock()

	sp.mu.Lock()
	sp.st.Workers["wk-ask"] = &Worker{
		ID:        "w_ask_1",
		Name:      "wk-ask",
		Kind:      "claude",
		Cwd:       "/tmp/repo",
		Task:      "inspect",
		Thread:    mainThread,
		PaneID:    wkPane,
		Session:   "sess-wk-A",
		Status:    workerStatusBlocked,
		CreatedAt: sp.now().Add(-time.Minute),
	}
	sp.mu.Unlock()

	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	call := func(method, path string, body any) (*http.Response, []byte) {
		t.Helper()
		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, ts.URL+path, rd)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+srv.token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp, buf.Bytes()
	}

	// 1) GET /api/panes/{id}/ask emits pane_id, session_id, and dialog_id.
	rAsk, bAsk := call("GET", "/api/panes/"+wkPane+"/ask", nil)
	if rAsk.StatusCode != http.StatusOK {
		t.Fatalf("GET ask status=%d body=%s", rAsk.StatusCode, bAsk)
	}
	var askResp struct {
		Asking   bool     `json:"asking"`
		Approval Approval `json:"approval"`
	}
	if err := json.Unmarshal(bAsk, &askResp); err != nil {
		t.Fatalf("decode ask: %v", err)
	}
	if !askResp.Asking || askResp.Approval.PaneID != wkPane || askResp.Approval.SessionID != "sess-wk-A" || !strings.HasPrefix(askResp.Approval.DialogID, "dlg_") {
		t.Fatalf("unexpected ask approval binding: %+v", askResp)
	}
	dlgA := askResp.Approval.DialogID

	// 2) Cross-session answer on /api/super/answer is rejected (0 keystrokes sent).
	if r, b := call("POST", "/api/super/answer", map[string]any{
		"worker":     "wk-ask",
		"choice":     "1",
		"session_id": "sess-wk-OTHER",
		"pane_id":    wkPane,
		"dialog_id":  dlgA,
	}); r.StatusCode != http.StatusConflict || !strings.Contains(string(b), `"code":"session_mismatch"`) {
		t.Fatalf("cross-session answer expected 409 session_mismatch, got %d %s", r.StatusCode, b)
	}

	// 3) Cross-pane answer on /api/super/answer is rejected.
	if r, b := call("POST", "/api/super/answer", map[string]any{
		"worker":     "wk-ask",
		"choice":     "1",
		"session_id": "sess-wk-A",
		"pane_id":    "w9:p9",
		"dialog_id":  dlgA,
	}); r.StatusCode != http.StatusConflict || !strings.Contains(string(b), `"code":"session_mismatch"`) {
		t.Fatalf("cross-pane answer expected 409 session_mismatch, got %d %s", r.StatusCode, b)
	}

	// 4) Stale dialog_id when the pane switched to prompt B is rejected (prevents approving a different tool!).
	mock.mu.Lock()
	mock.panes[1].screen = promptB
	mock.mu.Unlock()
	if r, b := call("POST", "/api/super/answer", map[string]any{
		"worker":     "wk-ask",
		"choice":     "1",
		"session_id": "sess-wk-A",
		"pane_id":    wkPane,
		"dialog_id":  dlgA,
	}); r.StatusCode != http.StatusConflict || !strings.Contains(string(b), `"code":"dialog_mismatch"`) {
		t.Fatalf("stale dialog answer expected 409 dialog_mismatch, got %d %s", r.StatusCode, b)
	}

	// Restore prompt A and verify valid matching answer succeeds once and blocks replay.
	mock.mu.Lock()
	mock.panes[1].screen = promptA
	mock.mu.Unlock()

	if r, b := call("POST", "/api/super/answer", map[string]any{
		"worker":     "wk-ask",
		"choice":     "1",
		"session_id": "sess-wk-A",
		"pane_id":    wkPane,
		"dialog_id":  dlgA,
	}); r.StatusCode != http.StatusOK {
		t.Fatalf("valid bound answer expected 200, got %d %s", r.StatusCode, b)
	}

	// Replay same dialog_id -> 409 approval_replayed.
	if r, b := call("POST", "/api/super/answer", map[string]any{
		"worker":     "wk-ask",
		"choice":     "1",
		"session_id": "sess-wk-A",
		"pane_id":    wkPane,
		"dialog_id":  dlgA,
	}); r.StatusCode != http.StatusConflict || !strings.Contains(string(b), `"code":"approval_replayed"`) {
		t.Fatalf("replayed answer expected 409 approval_replayed, got %d %s", r.StatusCode, b)
	}

	// 5) Direct /api/panes/{id}/keys concurrent race with fresh prompt B: strictly 1 succeeds, others get 409 approval_replayed.
	mock.mu.Lock()
	mock.panes[1].screen = promptB
	mock.mu.Unlock()
	rAskB, bAskB := call("GET", "/api/panes/"+wkPane+"/ask", nil)
	if rAskB.StatusCode != http.StatusOK {
		t.Fatalf("GET ask B status=%d", rAskB.StatusCode)
	}
	var askB struct {
		Approval Approval `json:"approval"`
	}
	_ = json.Unmarshal(bAskB, &askB)
	dlgB := askB.Approval.DialogID
	if dlgB == "" || dlgB == dlgA {
		t.Fatalf("expected distinct dialog_id for prompt B, got %q (dlgA=%q)", dlgB, dlgA)
	}

	// Wrong session on /api/panes/{id}/text -> 409 session_mismatch.
	if r, b := call("POST", "/api/panes/"+wkPane+"/text", map[string]any{
		"text":       "1",
		"session_id": "sess-wk-WRONG",
		"dialog_id":  dlgB,
	}); r.StatusCode != http.StatusConflict || !strings.Contains(string(b), `"code":"session_mismatch"`) {
		t.Fatalf("wrong session on /text expected 409 session_mismatch, got %d %s", r.StatusCode, b)
	}

	const N = 12
	var keysOK, keysReplayed atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(N)
	for i := 0; i < N; i++ {
		go func() {
			defer wg.Done()
			<-start
			r, b := call("POST", "/api/panes/"+wkPane+"/keys", map[string]any{
				"keys":       []string{"enter"},
				"session_id": "sess-wk-A",
				"dialog_id":  dlgB,
			})
			switch {
			case r.StatusCode == http.StatusOK:
				keysOK.Add(1)
			case r.StatusCode == http.StatusConflict && strings.Contains(string(b), `"code":"approval_replayed"`):
				keysReplayed.Add(1)
			default:
				t.Errorf("unexpected /keys race response: HTTP %d %s", r.StatusCode, b)
			}
		}()
	}
	close(start)
	wg.Wait()

	if keysOK.Load() != 1 || keysReplayed.Load() != N-1 {
		t.Fatalf("concurrent /keys race: ok=%d replayed=%d, want 1 and %d", keysOK.Load(), keysReplayed.Load(), N-1)
	}
}

func TestApprovalTokenRouterPaneSwitchAllowsActiveRouterAndBlocksWorkers(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "approval-router-switch")
	commentBody := "LGTM, ready to merge."
	commentSHA := sha256HexString(commentBody)
	target := "github:octodev/collie#42"

	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wA6F:p1", "claude", "sess-router-old", time.Now())
	hub.sup.st.Workers["wk-active"] = &Worker{
		ID: "w_act", Name: "wk-active", Kind: "codex", Thread: mainThread,
		PaneID: "wB1C:p2", Session: "sess-worker-active", Status: workerStatusWorking,
	}
	hub.sup.st.Workers["wk-ended"] = &Worker{
		ID: "w_end", Name: "wk-ended", Kind: "codex", Thread: mainThread,
		PaneID: "wB2D:p3", Session: "sess-worker-ended", Status: workerStatusDone, Ended: true,
	}
	hub.sup.mu.Unlock()
	hub.srv.herdr.Remember("wA6F:p1", routerName)
	hub.srv.herdr.Remember("wD1E:p1", dreamName)

	// Old router pane wA6F:p1 drafts an approval card for forge_comment.
	entryID, pendRec := createReplyApprovalCard(t, hub, map[string]any{
		"text":                    "Post PR comment?",
		"pane":                    "wA6F:p1",
		"thread":                  mainThread,
		"options":                 []string{"Post", "Cancel"},
		"approval_action":         approvalActionForgeComment,
		"approval_target":         target,
		"approval_payload_sha256": commentSHA,
	})
	if pendRec.PaneID != "wA6F:p1" || pendRec.ExplicitSession {
		t.Fatalf("unexpected pending record: %+v", pendRec)
	}

	// Router restarts/switches to a brand-new pane wA7B:p1 and session before
	// (or around) human approval.
	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wA7B:p1", "codex", "sess-router-new", time.Now())
	hub.sup.mu.Unlock()
	hub.srv.herdr.Remember("wA7B:p1", routerName)

	// Human approves the old card; drop in-memory cache to prove SQLite reload works.
	actRec := activateReplyApprovalCard(t, hub, entryID, "Post")
	hub.sup.mu.Lock()
	hub.sup.approvalTokens = nil
	hub.sup.approvalLoaded = false
	hub.sup.mu.Unlock()

	// 1) Non-router panes MUST remain strictly rejected (token stays active).
	deniedCases := []struct {
		name string
		actx approvalContext
	}{
		{"active_worker_pane", approvalContext{PaneID: "wB1C:p2"}},
		{"active_worker_spoof_old_session", approvalContext{PaneID: "wB1C:p2", SessionID: "sess-router-old"}},
		{"active_worker_spoof_new_session", approvalContext{PaneID: "wB1C:p2", SessionID: "sess-router-new"}},
		{"ended_worker_pane", approvalContext{PaneID: "wB2D:p3"}},
		{"dream_pane", approvalContext{PaneID: "wD1E:p1"}},
		{"remote_machine_pane", approvalContext{PaneID: "wA7B:p1@remote-node"}},
		{"unknown_pane", approvalContext{PaneID: "wZ9Z:p9"}},
		{"superseded_old_router_pane", approvalContext{PaneID: "wA6F:p1"}},
		{"new_router_pane_wrong_explicit_session", approvalContext{PaneID: "wA7B:p1", SessionID: "sess-wrong"}},
		{"new_router_pane_stale_old_session", approvalContext{PaneID: "wA7B:p1", SessionID: "sess-router-old"}},
		{"new_router_pane_wrong_thread", approvalContext{PaneID: "wA7B:p1", Thread: "chat:other"}},
	}
	for _, tc := range deniedCases {
		if err := hub.sup.validateApprovalTokenWithContext(actRec.Token, approvalActionForgeComment, target, commentSHA, tc.actx); approvalErrCode(err) != "approval_session_mismatch" {
			t.Fatalf("%s: validate expected approval_session_mismatch, got err=%v", tc.name, err)
		}
		if _, err := hub.sup.acquireApprovalLeaseWithContext(actRec.Token, approvalActionForgeComment, target, commentSHA, tc.actx); approvalErrCode(err) != "approval_session_mismatch" {
			t.Fatalf("%s: lease expected approval_session_mismatch, got err=%v", tc.name, err)
		}
	}

	// 2) Active new router pane STILL enforces action / target / payload_sha256 strictly.
	if err := hub.sup.validateApprovalTokenWithContext(actRec.Token, approvalActionFeishuReply, target, commentSHA, approvalContext{PaneID: "wA7B:p1"}); approvalErrCode(err) != "approval_scope_mismatch" {
		t.Fatalf("wrong action on new router pane expected approval_scope_mismatch, got %v", err)
	}
	if err := hub.sup.validateApprovalTokenWithContext(actRec.Token, approvalActionForgeComment, "github:octodev/collie#99", commentSHA, approvalContext{PaneID: "wA7B:p1"}); approvalErrCode(err) != "approval_target_mismatch" {
		t.Fatalf("wrong target on new router pane expected approval_target_mismatch, got %v", err)
	}
	if err := hub.sup.validateApprovalTokenWithContext(actRec.Token, approvalActionForgeComment, target, sha256HexString("tampered"), approvalContext{PaneID: "wA7B:p1"}); approvalErrCode(err) != "approval_payload_mismatch" {
		t.Fatalf("wrong payload on new router pane expected approval_payload_mismatch, got %v", err)
	}

	// 3) Active new router pane wA7B:p1 succeeds with pane-only header (normal CLI)
	// AND with matching new router session; single-use still blocks replay.
	if err := hub.sup.validateApprovalTokenWithContext(actRec.Token, approvalActionForgeComment, target, commentSHA, approvalContext{PaneID: "wA7B:p1", SessionID: "sess-router-new"}); err != nil {
		t.Fatalf("active new router pane with matching new session failed validate: %v", err)
	}
	lease, err := hub.sup.acquireApprovalLeaseWithContext(actRec.Token, approvalActionForgeComment, target, commentSHA, approvalContext{PaneID: "wA7B:p1"})
	if err != nil || lease == nil {
		t.Fatalf("active new router pane acquireApprovalLease failed: lease=%+v err=%v", lease, err)
	}
	if err := lease.Commit(); err != nil {
		t.Fatalf("lease commit failed: %v", err)
	}
	if _, err := hub.sup.acquireApprovalLeaseWithContext(actRec.Token, approvalActionForgeComment, target, commentSHA, approvalContext{PaneID: "wA7B:p1"}); approvalErrCode(err) != "approval_used" {
		t.Fatalf("replay on active new router pane expected approval_used, got %v", err)
	}

	// 4) Session-less pane switch (canon.Session == "") and expiry check remain intact.
	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wC11:p1", "codex", "", time.Now())
	hub.sup.mu.Unlock()
	entryNoSess, _ := createReplyApprovalCard(t, hub, map[string]any{
		"text":            "Approve sessionless switch?",
		"pane":            "wC11:p1",
		"options":         []string{"Approve", "Cancel"},
		"approval_action": approvalActionForgeComment,
		"approval_target": target,
	})
	actNoSess := activateReplyApprovalCard(t, hub, entryNoSess, "Approve")
	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wC22:p1", "codex", "", time.Now())
	hub.sup.mu.Unlock()
	if err := hub.sup.validateApprovalTokenWithContext(actNoSess.Token, approvalActionForgeComment, target, "", approvalContext{PaneID: "wB1C:p2"}); approvalErrCode(err) != "approval_session_mismatch" {
		t.Fatalf("worker pane on sessionless switch expected approval_session_mismatch, got %v", err)
	}
	if err := hub.sup.validateApprovalTokenWithContext(actNoSess.Token, approvalActionForgeComment, target, "", approvalContext{PaneID: "wC22:p1"}); err != nil {
		t.Fatalf("active new router pane on sessionless switch expected success, got %v", err)
	}
	// Expired token is still rejected even for the active new router pane.
	hub.sup.mu.Lock()
	if rec := hub.sup.lookupApprovalTokenLocked(actNoSess.Token); rec != nil {
		rec.ExpiresAt = time.Now().Add(-time.Minute)
		_ = hub.sup.persistApprovalTokenLocked(rec)
	}
	hub.sup.mu.Unlock()
	if err := hub.sup.validateApprovalTokenWithContext(actNoSess.Token, approvalActionForgeComment, target, "", approvalContext{PaneID: "wC22:p1"}); approvalErrCode(err) != "approval_expired" {
		t.Fatalf("expired token on active new router pane expected approval_expired, got %v", err)
	}
}

func TestApprovalTokenRemoteMachineCannotSpoofRouterPane(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "approval-machine-spoof")
	now := time.Now()

	const machineToken = "tok-paired-machine-r2-spoof"
	machineHash := hashToken(machineToken)
	hub.srv.auths.mu.Lock()
	hub.srv.auths.devices[machineHash] = &Device{
		ID: "dev-remote-r2", Name: "remote-node-1", Kind: "machine", Hash: machineHash,
	}
	hub.srv.auths.mu.Unlock()

	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wA6F:p1", "claude", "sess-router-old", now)
	hub.sup.st.Workers["wk-local"] = &Worker{
		ID: "w_loc", Name: "wk-local", Kind: "codex", Thread: mainThread,
		PaneID: "wB1C:p2", Session: "sess-wk-local", Status: workerStatusWorking,
	}
	hub.sup.mu.Unlock()

	entryID, _ := createReplyApprovalCard(t, hub, map[string]any{
		"text":            "Approve sensitive plugin op?",
		"pane":            "wA6F:p1",
		"thread":          mainThread,
		"options":         []string{"Approve", "Cancel"},
		"approval_action": "plugin:ops:deploy",
		"approval_target": "env:prod",
	})
	act := activateReplyApprovalCard(t, hub, entryID, "Approve")

	// Rotate canonical router to wA7B:p1 (with empty session, standard freshly launched state).
	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wA7B:p1", "codex", "", now.Add(time.Second))
	hub.sup.mu.Unlock()

	doMachineReq := func(path string, body any, headers map[string]string) (*http.Response, []byte) {
		t.Helper()
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		req, err := http.NewRequest(http.MethodPost, hub.http.URL+path, bytes.NewReader(b))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+machineToken)
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do request: %v", err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp, buf.Bytes()
	}

	// 1) Paired machine passing bare active router pane in X-Collie-Pane-ID -> MUST be rejected (403).
	if r, b := doMachineReq("/api/super/approvals/consume", map[string]any{
		"token":  act.Token,
		"action": "plugin:ops:deploy",
		"target": "env:prod",
	}, map[string]string{headerColliePaneID: "wA7B:p1"}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
		t.Fatalf("remote machine spoofing bare router pane header expected 403 session_mismatch, got %d %s", r.StatusCode, b)
	}

	// 2) Paired machine passing bare active router pane in JSON body -> MUST be rejected (403).
	if r, b := doMachineReq("/api/super/approvals/consume", map[string]any{
		"token":   act.Token,
		"action":  "plugin:ops:deploy",
		"target":  "env:prod",
		"pane_id": "wA7B:p1",
	}, nil); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
		t.Fatalf("remote machine spoofing bare router pane body expected 403 session_mismatch, got %d %s", r.StatusCode, b)
	}

	// 3) Paired machine spoofing old router pane + old session_id -> MUST be rejected (403).
	if r, b := doMachineReq("/api/super/approvals/consume", map[string]any{
		"token":      act.Token,
		"action":     "plugin:ops:deploy",
		"target":     "env:prod",
		"pane_id":    "wA6F:p1",
		"session_id": "sess-router-old",
	}, nil); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
		t.Fatalf("remote machine spoofing old pane+session expected 403 session_mismatch, got %d %s", r.StatusCode, b)
	}

	// 4) Paired machine omitting pane/session after rotation (even with empty canon.Session) -> MUST be rejected (403).
	if r, b := doMachineReq("/api/super/approvals/consume", map[string]any{
		"token":  act.Token,
		"action": "plugin:ops:deploy",
		"target": "env:prod",
	}, nil); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
		t.Fatalf("remote machine omitting pane/session after rotation expected 403 session_mismatch, got %d %s", r.StatusCode, b)
	}

	// 5) Local worker pane header CANNOT be overridden by forging JSON body pane_id="wA7B:p1".
	if r, b := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
		"token":   act.Token,
		"action":  "plugin:ops:deploy",
		"target":  "env:prod",
		"pane_id": "wA7B:p1",
	}, map[string]string{headerColliePaneID: "wB1C:p2"}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"session_mismatch"`) {
		t.Fatalf("worker header overridden by router body pane_id expected 403 session_mismatch, got %d %s", r.StatusCode, b)
	}

	// 6) Token remains active and genuine hub-local active router pane wA7B:p1 succeeds -> 200 OK.
	if r, b := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
		"token":  act.Token,
		"action": "plugin:ops:deploy",
		"target": "env:prod",
	}, map[string]string{headerColliePaneID: "wA7B:p1"}); r.StatusCode != http.StatusOK || !strings.Contains(string(b), `"ok":true`) {
		t.Fatalf("genuine hub active router pane expected 200 OK, got %d %s", r.StatusCode, b)
	}
}

func TestApprovalTokenEmptySessionRotationFailClosedAndStaleFields(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "approval-empty-sess-stale")
	now := time.Now()

	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wA6F:p1", "claude", "sess-router-old", now)
	hub.sup.mu.Unlock()
	hub.srv.herdr.Remember("wA6F:p1", routerName)
	hub.srv.herdr.Remember("w-post-dream:p1", dreamName)

	entryID, _ := createReplyApprovalCard(t, hub, map[string]any{
		"text":            "Approve deployment?",
		"pane":            "wA6F:p1",
		"thread":          mainThread,
		"options":         []string{"Approve", "Cancel"},
		"approval_action": "plugin:ops:ship",
		"approval_target": "rel:v1",
	})
	act := activateReplyApprovalCard(t, hub, entryID, "Approve")

	// Simulate router relaunch/handover where canonPane switched to wA7B:p1 with
	// EMPTY canon.Session, while stale transitional fields still retain wA6F:p1
	// and a non-launching collie-next-1 entry lingers in herdr.
	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wA7B:p1", "codex", "", now.Add(time.Second))
	hub.sup.routerTurnPane = "wA6F:p1"
	hub.sup.routerWorkingPane = "wA6F:p1"
	hub.sup.handover = &handover{pane: "wA6F:p1"}
	hub.sup.routerLaunching = false
	hub.sup.mu.Unlock()
	hub.srv.herdr.Remember("w-stale-next:p1", routerName+"-next-1")

	// Every non-active-router caller MUST fail closed (403) even when canon.Session == "".
	denied := []struct {
		name string
		actx approvalContext
	}{
		{"old_router_with_stale_fields", approvalContext{PaneID: "wA6F:p1"}},
		{"old_router_with_stale_fields_and_old_session", approvalContext{PaneID: "wA6F:p1", SessionID: "sess-router-old"}},
		{"non_launching_collie_next", approvalContext{PaneID: "w-stale-next:p1"}},
		{"non_launching_collie_next_with_old_session", approvalContext{PaneID: "w-stale-next:p1", SessionID: "sess-router-old"}},
		{"remote_node_pane_with_old_session", approvalContext{PaneID: "wA7B:p1@remote-node", SessionID: "sess-router-old"}},
		{"unknown_pane_with_old_session", approvalContext{PaneID: "w-unknown:p9", SessionID: "sess-router-old"}},
		{"post_dream_remembered_with_old_session", approvalContext{PaneID: "w-post-dream:p1", SessionID: "sess-router-old"}},
		{"post_dream_forgotten_with_old_session", approvalContext{PaneID: "w-dream-gone:p1", SessionID: "sess-router-old"}},
		{"omitted_pane_and_session", approvalContext{}},
		{"omitted_pane_with_stale_old_session", approvalContext{SessionID: "sess-router-old"}},
		{"active_new_router_passing_stale_old_session", approvalContext{PaneID: "wA7B:p1", SessionID: "sess-router-old"}},
	}
	for _, tc := range denied {
		if err := hub.sup.validateApprovalTokenWithContext(act.Token, "plugin:ops:ship", "rel:v1", "", tc.actx); approvalErrCode(err) != "approval_session_mismatch" {
			t.Fatalf("%s: validate expected approval_session_mismatch, got %v", tc.name, err)
		}
		if _, err := hub.sup.consumeApprovalTokenStrictWithContext(act.Token, "plugin:ops:ship", "rel:v1", "", tc.actx); approvalErrCode(err) != "session_mismatch" {
			t.Fatalf("%s: consume expected session_mismatch, got %v", tc.name, err)
		}
	}

	// collie-next-1 is recognized ONLY while routerLaunching == true.
	hub.sup.mu.Lock()
	hub.sup.routerLaunching = true
	hub.sup.mu.Unlock()
	if err := hub.sup.validateApprovalTokenWithContext(act.Token, "plugin:ops:ship", "rel:v1", "", approvalContext{PaneID: "w-stale-next:p1"}); err != nil {
		t.Fatalf("collie-next-1 during active routerLaunching expected validate success, got %v", err)
	}
	hub.sup.mu.Lock()
	hub.sup.routerLaunching = false
	hub.sup.mu.Unlock()
	if err := hub.sup.validateApprovalTokenWithContext(act.Token, "plugin:ops:ship", "rel:v1", "", approvalContext{PaneID: "w-stale-next:p1"}); approvalErrCode(err) != "approval_session_mismatch" {
		t.Fatalf("collie-next-1 after routerLaunching=false expected approval_session_mismatch, got %v", err)
	}

	// Active new hub-local router pane wA7B:p1 succeeds and consumes once.
	res, err := hub.sup.consumeApprovalTokenStrictWithContext(act.Token, "plugin:ops:ship", "rel:v1", "", approvalContext{PaneID: "wA7B:p1"})
	if err != nil || res == nil || res.Token != act.Token {
		t.Fatalf("active new router pane consume failed: res=%+v err=%v", res, err)
	}
	if _, err := hub.sup.consumeApprovalTokenStrictWithContext(act.Token, "plugin:ops:ship", "rel:v1", "", approvalContext{PaneID: "wA7B:p1"}); approvalErrCode(err) != "already_used" {
		t.Fatalf("replay after consume expected already_used, got %v", err)
	}
}

func TestApprovalTokenRouterSwitchConcurrentRace(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "approval-switch-race")
	now := time.Now()

	const machineToken = "tok-race-machine-1"
	machineHash := hashToken(machineToken)
	hub.srv.auths.mu.Lock()
	hub.srv.auths.devices[machineHash] = &Device{
		ID: "dev-race-1", Name: "race-node", Kind: "machine", Hash: machineHash,
	}
	hub.srv.auths.mu.Unlock()

	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wA6F:p1", "claude", "sess-race-old", now)
	hub.sup.st.Workers["wk-race"] = &Worker{
		ID: "w_race", Name: "wk-race", Kind: "codex", Thread: mainThread,
		PaneID: "wB1C:p2", Session: "sess-wk-race", Status: workerStatusWorking,
	}
	hub.sup.mu.Unlock()

	entryID, _ := createReplyApprovalCard(t, hub, map[string]any{
		"text":            "Approve race op?",
		"pane":            "wA6F:p1",
		"options":         []string{"Approve", "Cancel"},
		"approval_action": "plugin:ops:race",
		"approval_target": "job:race",
	})
	act := activateReplyApprovalCard(t, hub, entryID, "Approve")

	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wA7B:p1", "codex", "", now.Add(time.Second))
	hub.sup.routerTurnPane = "wA6F:p1"
	hub.sup.mu.Unlock()

	const routerCallers = 6
	const deniedCallers = 12
	var okCount, usedCount, deniedCount atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(routerCallers + deniedCallers)

	for i := 0; i < routerCallers; i++ {
		go func() {
			defer wg.Done()
			<-start
			r, b := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
				"token":  act.Token,
				"action": "plugin:ops:race",
				"target": "job:race",
			}, map[string]string{headerColliePaneID: "wA7B:p1"})
			switch {
			case r.StatusCode == http.StatusOK:
				okCount.Add(1)
			case r.StatusCode == http.StatusConflict && strings.Contains(string(b), `"code":"already_used"`):
				usedCount.Add(1)
			default:
				t.Errorf("router caller unexpected response: HTTP %d %s", r.StatusCode, b)
			}
		}()
	}

	for i := 0; i < deniedCallers; i++ {
		i := i
		go func() {
			defer wg.Done()
			<-start
			var (
				r *http.Response
				b []byte
			)
			switch i % 4 {
			case 0: // worker pane
				r, b = doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
					"token": act.Token, "action": "plugin:ops:race", "target": "job:race",
				}, map[string]string{headerColliePaneID: "wB1C:p2"})
			case 1: // superseded old router pane with stale routerTurnPane
				r, b = doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
					"token": act.Token, "action": "plugin:ops:race", "target": "job:race",
				}, map[string]string{headerColliePaneID: "wA6F:p1"})
			case 2: // paired remote machine spoofing bare wA7B:p1
				raw, _ := json.Marshal(map[string]any{
					"token": act.Token, "action": "plugin:ops:race", "target": "job:race",
				})
				req, _ := http.NewRequest(http.MethodPost, hub.http.URL+"/api/super/approvals/consume", bytes.NewReader(raw))
				req.Header.Set("Authorization", "Bearer "+machineToken)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set(headerColliePaneID, "wA7B:p1")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Errorf("machine req err: %v", err)
					return
				}
				var buf bytes.Buffer
				_, _ = buf.ReadFrom(resp.Body)
				resp.Body.Close()
				r, b = resp, buf.Bytes()
			default: // unknown pane spoofing old session_id
				r, b = doOwnerReqWithHeaders(t, hub, "POST", "/api/super/approvals/consume", map[string]any{
					"token": act.Token, "action": "plugin:ops:race", "target": "job:race", "session_id": "sess-race-old",
				}, map[string]string{headerColliePaneID: "w-unknown:p9"})
			}
			if r.StatusCode == http.StatusForbidden && strings.Contains(string(b), `"code":"session_mismatch"`) {
				deniedCount.Add(1)
			} else {
				t.Errorf("denied caller %d expected 403 session_mismatch, got HTTP %d %s", i, r.StatusCode, b)
			}
		}()
	}

	close(start)
	wg.Wait()

	if okCount.Load() != 1 || usedCount.Load() != routerCallers-1 || deniedCount.Load() != deniedCallers {
		t.Fatalf("concurrent race mismatch: ok=%d (want 1), used=%d (want %d), denied=%d (want %d)",
			okCount.Load(), usedCount.Load(), routerCallers-1, deniedCount.Load(), deniedCallers)
	}
}

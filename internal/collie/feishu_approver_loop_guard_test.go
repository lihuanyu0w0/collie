package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	larkcallback "github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func applyFeishuTestConfig(sp *Super, fa *FeishuAdapter, cfg FeishuConfig) {
	cfgJSON, _ := json.Marshal(cfg)
	rec := IntegrationRecord{Kind: feishuKind, Enabled: true, Config: cfgJSON}
	_ = saveIntegration(sp.db, rec)
	sp.integrations.mu.Lock()
	sp.integrations.records[feishuKind] = rec
	sp.integrations.mu.Unlock()
	fa.mu.Lock()
	fa.activeCfg = cfg
	fa.mu.Unlock()
}

func makeFeishuP2PTextMsg(eventID, msgID, chatID, openID, text string) *larkim.P2MessageReceiveV1 {
	body, _ := json.Marshal(map[string]string{"text": text})
	return &larkim.P2MessageReceiveV1{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{EventID: eventID}},
		Event: &larkim.P2MessageReceiveV1Data{
			Sender: &larkim.EventSender{
				SenderType: strPtr("user"),
				SenderId:   &larkim.UserId{OpenId: strPtr(openID)},
			},
			Message: &larkim.EventMessage{
				MessageId:   strPtr(msgID),
				ChatId:      strPtr(chatID),
				ChatType:    strPtr("p2p"),
				MessageType: strPtr("text"),
				Content:     strPtr(string(body)),
			},
		},
	}
}

func makeFeishuCardClickEvent(eventID, opOpenID, chatID, msgID string, value map[string]any, inputVal string) *larkcallback.CardActionTriggerEvent {
	act := &larkcallback.CallBackAction{
		Tag:        "button",
		Value:      value,
		InputValue: inputVal,
	}
	return &larkcallback.CardActionTriggerEvent{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{EventID: eventID}},
		Event: &larkcallback.CardActionTriggerRequest{
			Operator: &larkcallback.Operator{OpenID: opOpenID},
			Context:  &larkcallback.Context{OpenChatID: chatID, OpenMessageID: msgID},
			Action:   act,
		},
	}
}

func TestFeishuApproverAndLoopGuardConfigRoundtrip(t *testing.T) {
	t.Parallel()
	fa := newFeishuAdapter(nil, nil)

	// 1) Legacy config without new fields: 100% omitted on ValidateSave & SanitizeConfig.
	legacyRaw := json.RawMessage(`{"region":"cn","app_id":"cli_legacy","allow_open_ids":["ou_owner"]}`)
	legacyNorm, err := fa.ValidateSave(legacyRaw)
	if err != nil {
		t.Fatalf("ValidateSave legacy: %v", err)
	}
	for _, key := range []string{"approver_open_ids", "require_mention_open_ids", "max_consecutive_auto_replies"} {
		if strings.Contains(string(legacyNorm), key) {
			t.Fatalf("legacy marshaled JSON unexpectedly contains %q: %s", key, string(legacyNorm))
		}
	}
	legacySan := fa.SanitizeConfig(IntegrationConfig{Config: legacyNorm})
	for _, key := range []string{"approver_open_ids", "require_mention_open_ids", "max_consecutive_auto_replies"} {
		if _, exists := legacySan[key]; exists {
			t.Fatalf("legacy SanitizeConfig unexpectedly exposed %q: %+v", key, legacySan)
		}
	}

	// 2) Negative max_consecutive_auto_replies is rejected by ValidateSave and fails closed at runtime.
	if _, err := fa.ValidateSave(json.RawMessage(`{"max_consecutive_auto_replies":-3}`)); err == nil {
		t.Fatalf("expected ValidateSave to reject negative max_consecutive_auto_replies")
	}
	negCfg := parseFeishuConfig(json.RawMessage(`{"max_consecutive_auto_replies":-3}`))
	if !negCfg.maxAutoRepliesConfigInvalid || negCfg.MaxConsecutiveAutoReplies != 1 {
		t.Fatalf("negative max_consecutive_auto_replies must fail closed to 1, got (%d, invalid=%v)",
			negCfg.MaxConsecutiveAutoReplies, negCfg.maxAutoRepliesConfigInvalid)
	}

	// 3) Array, comma/Chinese-comma/newline string, singular alias, dedup, and roundtrip.
	richRaw := json.RawMessage(`{
		"region": "cn",
		"app_id": "cli_guard",
		"allow_open_ids": ["ou_owner", "ou_peer"],
		"approver_open_ids": "ou_owner, ou_sec_approver\nou_owner",
		"approver_open_id": "ou_third_approver",
		"require_mention_open_ids": ["ou_peer", "ou_peer_2，ou_peer"],
		"require_mention_open_id": "ou_peer_3",
		"max_consecutive_auto_replies": 4
	}`)
	norm, err := fa.ValidateSave(richRaw)
	if err != nil {
		t.Fatalf("ValidateSave rich: %v", err)
	}
	parsed := parseFeishuConfig(norm)
	if len(parsed.ApproverOpenIDs) != 3 ||
		parsed.ApproverOpenIDs[0] != "ou_owner" ||
		parsed.ApproverOpenIDs[1] != "ou_sec_approver" ||
		parsed.ApproverOpenIDs[2] != "ou_third_approver" {
		t.Fatalf("ApproverOpenIDs = %+v, want [ou_owner ou_sec_approver ou_third_approver]", parsed.ApproverOpenIDs)
	}
	if len(parsed.RequireMentionOpenIDs) != 3 ||
		parsed.RequireMentionOpenIDs[0] != "ou_peer" ||
		parsed.RequireMentionOpenIDs[1] != "ou_peer_2" ||
		parsed.RequireMentionOpenIDs[2] != "ou_peer_3" {
		t.Fatalf("RequireMentionOpenIDs = %+v, want [ou_peer ou_peer_2 ou_peer_3]", parsed.RequireMentionOpenIDs)
	}
	if parsed.MaxConsecutiveAutoReplies != 4 {
		t.Fatalf("MaxConsecutiveAutoReplies = %d, want 4", parsed.MaxConsecutiveAutoReplies)
	}
	san := fa.SanitizeConfig(IntegrationConfig{Config: norm})
	gotApprovers, _ := san["approver_open_ids"].([]string)
	gotReqMention, _ := san["require_mention_open_ids"].([]string)
	gotMax, _ := san["max_consecutive_auto_replies"].(int)
	if len(gotApprovers) != 3 || len(gotReqMention) != 3 || gotMax != 4 {
		t.Fatalf("SanitizeConfig mismatch: %+v", san)
	}
}

func TestFeishuApproverOpenIDsSeparation(t *testing.T) {
	t.Parallel()

	t.Run("empty approver_open_ids preserves default allow_open_ids approval", func(t *testing.T) {
		t.Parallel()
		_, sp, fa, _, sink := setupFeishuTestHarness(t)
		sp.integrations.humanBurst = 50
		ctx := context.Background()

		applyFeishuTestConfig(sp, fa, FeishuConfig{
			Region:           "cn",
			AppID:            "cli_test_app",
			AllowOpenIDs:     []string{"ou_member_a", "ou_member_b"},
			GroupMentionOnly: true,
			InstantChatSync:  true,
		})

		scope, err := normalizeApprovalScope(approvalActionPeerSend, "peer-demo", "", []string{"1"}, []string{"确认发送", "取消"})
		if err != nil {
			t.Fatalf("normalizeApprovalScope: %v", err)
		}
		apvEntry, _, err := sp.postReplyWithGrounding(mainThread, "是否发送通知？", "", "", []string{"确认发送", "取消"}, false, nil, SourceMeta{}, false, "", nil, scope)
		if err != nil {
			t.Fatalf("postReplyWithGrounding: %v", err)
		}
		_ = saveIntegrationMessage(sp.db, IntegrationMessage{
			EntryID: apvEntry.ID, Kind: feishuKind, ChatID: "oc_p2p_a", ExternalID: "om_card_" + apvEntry.ID,
		})

		// Non-allowlisted stranger is still rejected with the legacy allowlist message.
		strangerResp, err := fa.handleCardAction(ctx, makeFeishuCardClickEvent(
			"evt_legacy_stranger", "ou_stranger", "oc_p2p_a", "om_card_"+apvEntry.ID,
			map[string]any{"action": "pick_opt", "entry_id": apvEntry.ID, "opt_idx": "0"}, "",
		), sink)
		if err != nil || strangerResp == nil || strangerResp.Toast == nil || strangerResp.Toast.Type != "warning" || strangerResp.Card != nil {
			t.Fatalf("stranger must be rejected with warning & nil card: resp=%+v err=%v", strangerResp, err)
		}
		if !strings.Contains(strangerResp.Toast.Content, "白名单") {
			t.Fatalf("legacy rejection toast changed unexpectedly: %q", strangerResp.Toast.Content)
		}
		if rec, ok := sp.approvalStatusForEntry(apvEntry.ID); !ok || rec.Status != approvalStatusPending {
			t.Fatalf("stranger click mutated approval status: ok=%v rec=%+v", ok, rec)
		}

		// Any allowlisted member can still approve when approver_open_ids is unset.
		okResp, err := fa.handleCardAction(ctx, makeFeishuCardClickEvent(
			"evt_legacy_member_b", "ou_member_b", "oc_p2p_a", "om_card_"+apvEntry.ID,
			map[string]any{"action": "pick_opt", "entry_id": apvEntry.ID, "opt_idx": "0"}, "",
		), sink)
		if err != nil || okResp == nil || okResp.Toast == nil || okResp.Toast.Type != "success" {
			t.Fatalf("allowlisted member_b should approve when approver_open_ids is empty: resp=%+v err=%v", okResp, err)
		}
		if rec, ok := sp.approvalStatusForEntry(apvEntry.ID); !ok || rec.Status != approvalStatusActive {
			t.Fatalf("expected active approval token, got ok=%v rec=%+v", ok, rec)
		}
	})

	t.Run("non-empty approver_open_ids separates dispatchers from approvers", func(t *testing.T) {
		t.Parallel()
		_, sp, fa, _, sink := setupFeishuTestHarness(t)
		sp.integrations.humanBurst = 50
		ctx := context.Background()

		applyFeishuTestConfig(sp, fa, FeishuConfig{
			Region:           "cn",
			AppID:            "cli_test_app",
			AllowOpenIDs:     []string{"ou_dispatcher", "ou_approver"},
			ApproverOpenIDs:  []string{"ou_approver", "ou_dedicated_approver"},
			GroupMentionOnly: true,
			InstantChatSync:  true,
		})

		// 1) Allowlisted dispatcher can still dispatch normal messages (DM and group @Collie).
		if err := fa.handleMessageReceive(ctx, makeFeishuP2PTextMsg(
			"evt_disp_p2p", "om_disp_p2p", "oc_p2p_disp", "ou_dispatcher", "帮我起一个任务",
		), sink); err != nil {
			t.Fatalf("dispatcher DM failed: %v", err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_disp_grp", "om_disp_grp", "oc_grp_shared", "", "", "", "ou_dispatcher", "@_user_1 帮我整理发布清单", true,
		), sink); err != nil {
			t.Fatalf("dispatcher group @Collie failed: %v", err)
		}
		// Dedicated approver who is NOT in allow_open_ids cannot dispatch normal chat messages.
		if err := fa.handleMessageReceive(ctx, makeFeishuP2PTextMsg(
			"evt_ded_apv_dm", "om_ded_apv_dm", "oc_p2p_ded", "ou_dedicated_approver", "尝试直接发消息",
		), sink); err != nil {
			t.Fatalf("dedicated approver DM err: %v", err)
		}
		sp.mu.Lock()
		userEntries := 0
		for _, e := range sp.st.Entries {
			if e.Role == "user" {
				userEntries++
			}
		}
		sp.mu.Unlock()
		if userEntries != 2 {
			t.Fatalf("expected 2 dispatcher user entries (and 0 from non-allowlisted dedicated approver), got %d", userEntries)
		}

		// 2) Create approval-scoped card, normal option card, --check card, and quota-switch card.
		scope, err := normalizeApprovalScope(approvalActionFeishuReply, "oc_fb:om_fb_1", "", []string{"1"}, []string{"确认外发", "先不发"})
		if err != nil {
			t.Fatalf("normalizeApprovalScope: %v", err)
		}
		apvEntry, _, err := sp.postReplyWithGrounding(mainThread, "准备外发群回复草稿", "", "", []string{"确认外发", "先不发"}, false, nil, SourceMeta{}, false, "", nil, scope)
		if err != nil {
			t.Fatalf("postReplyWithGrounding: %v", err)
		}
		apvRecBefore, ok := sp.approvalStatusForEntry(apvEntry.ID)
		if !ok || apvRecBefore.Status != approvalStatusPending || !strings.HasPrefix(apvRecBefore.Token, approvalTokenPrefix) {
			t.Fatalf("unexpected pending approval record: ok=%v rec=%+v", ok, apvRecBefore)
		}
		optEntry, _ := sp.Reply(mainThread, "选一个执行方案", "", []string{"方案 A", "方案 B"}, false)
		checkEntry, _ := sp.Reply(mainThread, "请确认回滚脚本已检查", "", nil, true)
		switchEntry, _ := sp.Reply(mainThread, "额度已满，请选切换目标", "", []string{"切 A", "切 B"}, false)
		sp.mu.Lock()
		if se := sp.findEntryLocked(switchEntry.ID); se != nil {
			se.Tone = "quota-switch"
			se.SwitchOptions = []RouterSwitchOption{{Label: "切 A", Kind: "codex"}, {Label: "切 B", Kind: "claude"}}
		}
		trigBefore := len(sp.st.Triggers)
		sp.mu.Unlock()

		for _, id := range []string{apvEntry.ID, optEntry.ID, checkEntry.ID, switchEntry.ID} {
			_ = saveIntegrationMessage(sp.db, IntegrationMessage{
				EntryID: id, Kind: feishuKind, ChatID: "oc_grp_shared", ExternalID: "om_card_" + id,
			})
		}

		// 3) Dispatcher (in allow_open_ids, NOT in approver_open_ids) is blocked on ALL card actions.
		rejectCases := []struct {
			name   string
			opID   string
			entry  string
			action map[string]any
			input  string
		}{
			{
				name:   "dispatcher clicks approval pick_opt",
				opID:   "ou_dispatcher",
				entry:  apvEntry.ID,
				action: map[string]any{"action": "pick_opt", "entry_id": apvEntry.ID, "opt_idx": "0"},
			},
			{
				name:   "dispatcher clicks delegate",
				opID:   "ou_dispatcher",
				entry:  optEntry.ID,
				action: map[string]any{"action": "delegate", "entry_id": optEntry.ID},
			},
			{
				name:   "dispatcher submits inline_reply",
				opID:   "ou_dispatcher",
				entry:  optEntry.ID,
				action: map[string]any{"action": "inline_reply", "entry_id": optEntry.ID},
				input:  "帮我直接执行",
			},
			{
				name:   "dispatcher clicks check ack",
				opID:   "ou_dispatcher",
				entry:  checkEntry.ID,
				action: map[string]any{"action": "ack", "entry_id": checkEntry.ID},
			},
			{
				name:   "dispatcher clicks quota-switch pick_opt",
				opID:   "ou_dispatcher",
				entry:  switchEntry.ID,
				action: map[string]any{"action": "pick_opt", "entry_id": switchEntry.ID, "opt_idx": "0"},
			},
			{
				name:   "stranger clicks approval pick_opt",
				opID:   "ou_stranger",
				entry:  apvEntry.ID,
				action: map[string]any{"action": "pick_opt", "entry_id": apvEntry.ID, "opt_idx": "0"},
			},
			{
				name:   "empty operator clicks approval pick_opt",
				opID:   "",
				entry:  apvEntry.ID,
				action: map[string]any{"action": "pick_opt", "entry_id": apvEntry.ID, "opt_idx": "0"},
			},
		}

		for i, tc := range rejectCases {
			resp, err := fa.handleCardAction(ctx, makeFeishuCardClickEvent(
				fmt.Sprintf("evt_rej_%d", i), tc.opID, "oc_grp_shared", "om_card_"+tc.entry, tc.action, tc.input,
			), sink)
			if err != nil {
				t.Fatalf("%s: unexpected err: %v", tc.name, err)
			}
			if resp == nil || resp.Toast == nil || resp.Toast.Type != "warning" || resp.Card != nil {
				t.Fatalf("%s: want warning toast with nil card, got %+v", tc.name, resp)
			}
			if !strings.Contains(resp.Toast.Content, "审批人") || !strings.Contains(resp.Toast.Content, "Approver") {
				t.Fatalf("%s: want bilingual approver-required hint, got %q", tc.name, resp.Toast.Content)
			}
			if strings.Contains(resp.Toast.Content, approvalTokenPrefix) || strings.Contains(resp.Toast.Content, apvRecBefore.Token) {
				t.Fatalf("%s: toast leaked approval token: %q", tc.name, resp.Toast.Content)
			}
		}

		// Verify zero side effects across all cards after rejected clicks.
		if rec, ok := sp.approvalStatusForEntry(apvEntry.ID); !ok || rec.Status != approvalStatusPending {
			t.Fatalf("rejected clicks altered approval status: ok=%v rec=%+v", ok, rec)
		}
		for _, id := range []string{apvEntry.ID, optEntry.ID, checkEntry.ID, switchEntry.ID} {
			if im, _ := getIntegrationMessage(sp.db, id, feishuKind); im == nil || im.Resolved {
				t.Fatalf("card %s must stay unresolved after non-approver clicks: %+v", id, im)
			}
		}
		sp.mu.Lock()
		if len(sp.st.Triggers) != trigBefore {
			sp.mu.Unlock()
			t.Fatalf("rejected card clicks emitted unexpected triggers: before=%d after=%d", trigBefore, len(sp.st.Triggers))
		}
		if sp.st.Dismissed[checkEntry.ID] {
			sp.mu.Unlock()
			t.Fatalf("non-approver ack must not dismiss checkEntry")
		}
		sp.mu.Unlock()

		// 4) Dispatcher quoting the approval card via plain message cannot activate the approval token either.
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_disp_quote_apv", "om_disp_quote_apv", "oc_grp_shared", "om_card_"+apvEntry.ID, "", "", "ou_dispatcher", "@_user_1 确认外发", true,
		), sink); err != nil {
			t.Fatalf("dispatcher quote approval card err: %v", err)
		}
		if rec, ok := sp.approvalStatusForEntry(apvEntry.ID); !ok || rec.Status != approvalStatusPending {
			t.Fatalf("plain-text quote by non-approver must never activate approval token: ok=%v rec=%+v", ok, rec)
		}

		// 5) Real approver clicking the approval card succeeds and activates the token.
		apvResp, err := fa.handleCardAction(ctx, makeFeishuCardClickEvent(
			"evt_apv_allow_1", "ou_approver", "oc_grp_shared", "om_card_"+apvEntry.ID,
			map[string]any{"action": "pick_opt", "entry_id": apvEntry.ID, "opt_idx": "0"}, "",
		), sink)
		if err != nil || apvResp == nil || apvResp.Toast == nil || apvResp.Toast.Type != "success" || apvResp.Card == nil {
			t.Fatalf("approver click must succeed: resp=%+v err=%v", apvResp, err)
		}
		if rec, ok := sp.approvalStatusForEntry(apvEntry.ID); !ok || rec.Status != approvalStatusActive {
			t.Fatalf("approver click must activate token, got ok=%v rec=%+v", ok, rec)
		}

		// 6) Dedicated approver (listed in approver_open_ids only) can confirm cards as well.
		ackResp, err := fa.handleCardAction(ctx, makeFeishuCardClickEvent(
			"evt_ded_apv_ack", "ou_dedicated_approver", "oc_grp_shared", "om_card_"+checkEntry.ID,
			map[string]any{"action": "ack", "entry_id": checkEntry.ID}, "",
		), sink)
		if err != nil || ackResp == nil || ackResp.Toast == nil || ackResp.Toast.Type != "success" {
			t.Fatalf("dedicated approver ack must succeed: resp=%+v err=%v", ackResp, err)
		}
		sp.mu.Lock()
		dismissed := sp.st.Dismissed[checkEntry.ID]
		sp.mu.Unlock()
		if !dismissed {
			t.Fatalf("expected checkEntry dismissed by dedicated approver")
		}
	})
}

func TestFeishuRequireMentionOpenIDsBlocksMentionFreeContinuation(t *testing.T) {
	t.Parallel()
	_, sp, fa, _, sink := setupFeishuTestHarness(t)
	sp.integrations.humanBurst = 50
	ctx := context.Background()

	cfg := FeishuConfig{
		Region:                 "cn",
		AppID:                  "cli_test_app",
		AllowOpenIDs:           []string{"ou_human_owner", "ou_ai_peer"},
		FeedbackChatIDs:        []string{"oc_fb_strict"},
		GroupMentionOnly:       true,
		FeedbackThreadFollowUp: true,
		RequireMentionOpenIDs:  []string{"ou_ai_peer", "ou_ext_ai"},
		InstantChatSync:        true,
	}
	applyFeishuTestConfig(sp, fa, cfg)

	entryCount := func() int {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		return len(sp.st.Entries)
	}
	triggerCount := func() int {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		return len(sp.st.Triggers)
	}

	// Establish a participated group thread, root chain, and bot card anchor.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_rm_seed", "om_rm_root", "oc_grp_ai", "", "om_rm_root", "omt_rm_1", "ou_human_owner", "@_user_1 开始协作", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	fa.recordGroupParticipation(cfg, "oc_grp_ai", "omt_rm_1", "om_rm_root", "om_bot_anchor_1", fa.now())
	if entryCount() != 1 {
		t.Fatalf("seed @Collie failed, entries=%d", entryCount())
	}

	// Direct helper check must fail closed for require_mention_open_ids.
	if fa.allowGroupThreadFollowUp(cfg, "oc_grp_ai", "ou_ai_peer", "omt_rm_1", "om_rm_root", "om_bot_anchor_1") {
		t.Fatal("allowGroupThreadFollowUp must return false for require_mention_open_ids")
	}
	if !fa.allowGroupThreadFollowUp(cfg, "oc_grp_ai", "ou_human_owner", "omt_rm_1", "om_rm_root", "om_bot_anchor_1") {
		t.Fatal("allowGroupThreadFollowUp must stay true for unrestricted allowlisted human")
	}

	// All mention-free follow-ups from ou_ai_peer MUST be dropped (thread, root, bot quote, image).
	blocked := []*larkim.P2MessageReceiveV1{
		makeFeishuGroupTextMsg("evt_rm_blk_1", "om_rm_blk_1", "oc_grp_ai", "", "om_rm_root", "omt_rm_1", "ou_ai_peer", "免 @ 话题续聊", false),
		makeFeishuGroupTextMsg("evt_rm_blk_2", "om_rm_blk_2", "oc_grp_ai", "om_rm_root", "om_rm_root", "", "ou_ai_peer", "免 @ root 链路续聊", false),
		makeFeishuGroupTextMsg("evt_rm_blk_3", "om_rm_blk_3", "oc_grp_ai", "om_bot_anchor_1", "", "", "ou_ai_peer", "免 @ 引用机器人卡片", false),
		makeFeishuGroupReplyMsg("evt_rm_blk_4", "om_rm_blk_4", "oc_grp_ai", "", "om_rm_root", "omt_rm_1", "ou_ai_peer", "image", `{"image_key":"img_peer_1"}`, false),
	}
	for i, ev := range blocked {
		if err := fa.handleMessageReceive(ctx, ev, sink); err != nil {
			t.Fatalf("blocked case %d err: %v", i, err)
		}
		if entryCount() != 1 {
			t.Fatalf("blocked case %d was accepted unexpectedly, entries=%d", i, entryCount())
		}
	}

	// Unrestricted human still enjoys mention-free continuation in the same thread.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_rm_human_follow", "om_rm_hf_1", "oc_grp_ai", "", "om_rm_root", "omt_rm_1", "ou_human_owner", "人类免 @ 补充一句", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 2 {
		t.Fatalf("unrestricted human mention-free follow-up should be accepted, entries=%d", entryCount())
	}

	// Explicit @Collie from ou_ai_peer IS accepted.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_rm_ai_at", "om_rm_ai_at", "oc_grp_ai", "", "om_rm_root", "omt_rm_1", "ou_ai_peer", "@_user_1 显式 @ 的消息", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 3 {
		t.Fatalf("explicit @Collie from require_mention sender should be accepted, entries=%d", entryCount())
	}

	// Private DM from ou_ai_peer is unaffected by group require_mention_open_ids.
	if err := fa.handleMessageReceive(ctx, makeFeishuP2PTextMsg(
		"evt_rm_ai_dm", "om_rm_ai_dm", "oc_p2p_ai", "ou_ai_peer", "私聊消息不受群免@限制",
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 4 {
		t.Fatalf("private DM from require_mention sender should be accepted, entries=%d", entryCount())
	}

	// Even when GroupMentionOnly=false, ou_ai_peer STILL must explicitly @Collie in groups.
	cfgNoMentionOnly := cfg
	cfgNoMentionOnly.GroupMentionOnly = false
	applyFeishuTestConfig(sp, fa, cfgNoMentionOnly)
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_rm_gmo_false_blk", "om_rm_gmo_1", "oc_grp_ai", "", "", "", "ou_ai_peer", "未 @ 即使关闭 GroupMentionOnly 也应拦截", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 4 {
		t.Fatalf("require_mention sender without @ must be blocked even when GroupMentionOnly=false, entries=%d", entryCount())
	}
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_rm_gmo_false_ok", "om_rm_gmo_2", "oc_grp_ai", "", "", "", "ou_ai_peer", "@_user_1 显式 @ 放行", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 5 {
		t.Fatalf("require_mention sender with @ should pass when GroupMentionOnly=false, entries=%d", entryCount())
	}

	// Feedback group with feedback_thread_follow_up=true: ou_ext_ai in require_mention_open_ids
	// must NOT get mention-free follow-up, while ou_ext_human still does.
	applyFeishuTestConfig(sp, fa, cfg)
	trigBefore := triggerCount()
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_fb_ai_at", "om_fb_root", "oc_fb_strict", "", "om_fb_root", "omt_fb_1", "ou_ext_ai", "@_user_1 反馈群显式 @", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	if triggerCount() != trigBefore+1 {
		t.Fatalf("expected feedback @Collie accepted, triggers=%d want=%d", triggerCount(), trigBefore+1)
	}
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_fb_ai_nomention", "om_fb_ai_2", "oc_fb_strict", "", "om_fb_root", "omt_fb_1", "ou_ext_ai", "反馈群免 @ 续聊应被拦截", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if triggerCount() != trigBefore+1 {
		t.Fatalf("require_mention sender in feedback group must not get mention-free follow-up, triggers=%d", triggerCount())
	}
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_fb_human_nomention", "om_fb_h_2", "oc_fb_strict", "", "om_fb_root", "omt_fb_1", "ou_ext_human", "普通外部成员免 @ 续聊放行", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if triggerCount() != trigBefore+2 {
		t.Fatalf("unrestricted feedback member follow-up should still pass, triggers=%d want=%d", triggerCount(), trigBefore+2)
	}
}

// Note: no t.Parallel() on the outer test because one subtest captures standard log output.
func TestFeishuMaxConsecutiveAutoRepliesCircuitBreakerAndReset(t *testing.T) {
	t.Run("unset max_consecutive_auto_replies preserves unlimited compatibility", func(t *testing.T) {
		_, sp, fa, _, sink := setupFeishuTestHarness(t)
		sp.integrations.humanBurst = 50
		ctx := context.Background()

		applyFeishuTestConfig(sp, fa, FeishuConfig{
			Region:                "cn",
			AppID:                 "cli_test_app",
			AllowOpenIDs:          []string{"ou_human_owner", "ou_ai_peer"},
			GroupMentionOnly:      true,
			RequireMentionOpenIDs: []string{"ou_ai_peer"},
			InstantChatSync:       true,
			// MaxConsecutiveAutoReplies == 0 (disabled)
		})

		for i := 1; i <= 5; i++ {
			if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
				fmt.Sprintf("evt_unlim_%d", i), fmt.Sprintf("om_unlim_%d", i), "oc_grp_unlim",
				"", "om_unlim_root", "omt_unlim", "ou_ai_peer", fmt.Sprintf("@_user_1 第 %d 轮", i), true,
			), sink); err != nil {
				t.Fatal(err)
			}
		}
		sp.mu.Lock()
		n := len(sp.st.Entries)
		sp.mu.Unlock()
		if n != 5 {
			t.Fatalf("when max_consecutive_auto_replies=0, all 5 turns should pass, got %d", n)
		}
	})

	t.Run("dual-AI breaker trips with clear log, isolates chats, and resets on unrestricted human or manual reset", func(t *testing.T) {
		_, sp, fa, _, sink := setupFeishuTestHarness(t)
		sp.integrations.humanBurst = 100
		ctx := context.Background()

		var logBuf bytes.Buffer
		origOut := log.Writer()
		log.SetOutput(&logBuf)
		t.Cleanup(func() { log.SetOutput(origOut) })

		applyFeishuTestConfig(sp, fa, FeishuConfig{
			Region:                    "cn",
			AppID:                     "cli_test_app",
			AllowOpenIDs:              []string{"ou_human_owner", "ou_ai_peer"},
			GroupMentionOnly:          true,
			RequireMentionOpenIDs:     []string{"ou_ai_peer"},
			MaxConsecutiveAutoReplies: 2,
			InstantChatSync:           true,
		})

		entryCount := func() int {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return len(sp.st.Entries)
		}

		// Turn 1 from peer AI -> accepted (1/2).
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_1", "om_ai_1", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 peer turn 1", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 1 {
			t.Fatalf("turn 1 should pass, entries=%d", entryCount())
		}

		// Duplicate redelivery of Turn 1 must NOT consume auto-reply budget.
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_1", "om_ai_1", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 peer turn 1", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 1 {
			t.Fatalf("duplicate redelivery should not add entry, entries=%d", entryCount())
		}

		// Turn 2 from peer AI -> accepted (2/2).
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_2", "om_ai_2", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 peer turn 2", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 2 {
			t.Fatalf("turn 2 should pass, entries=%d", entryCount())
		}

		// Turn 3 & Turn 4 from peer AI -> PAUSED by breaker!
		for _, n := range []int{3, 4} {
			if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
				fmt.Sprintf("evt_ai_%d", n), fmt.Sprintf("om_ai_%d", n), "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", fmt.Sprintf("@_user_1 peer turn %d", n), true,
			), sink); err != nil {
				t.Fatal(err)
			}
			if entryCount() != 2 {
				t.Fatalf("turn %d must be paused by circuit breaker, entries=%d", n, entryCount())
			}
		}
		logs := logBuf.String()
		if !strings.Contains(logs, "paused group auto-reply") || !strings.Contains(logs, "max_consecutive_auto_replies=2") {
			t.Fatalf("expected clear circuit-breaker pause log, got:\n%s", logs)
		}
		if strings.Contains(logs, "ou_ai_peer") || strings.Contains(logs, "oc_grp_a") {
			t.Fatalf("pause log must mask chat_id and sender open_id, got:\n%s", logs)
		}

		// Per-group isolation: group B and private DM are completely unaffected while group A is paused.
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_grp_b_1", "om_grp_b_1", "oc_grp_b", "", "om_b_root", "omt_b", "ou_ai_peer", "@_user_1 group B turn 1", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuP2PTextMsg(
			"evt_dm_1", "om_dm_1", "oc_p2p_peer", "ou_ai_peer", "私聊不受单群熔断影响",
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 4 {
			t.Fatalf("group B and DM should pass independently, entries=%d", entryCount())
		}

		// Reset path 1: unrestricted human explicitly @Collie in group A.
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_human_at_1", "om_h_1", "oc_grp_a", "", "om_a_root", "omt_a", "ou_human_owner", "@_user_1 人类介入继续", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 5 {
			t.Fatalf("unrestricted human @Collie should pass and reset breaker, entries=%d", entryCount())
		}
		if !strings.Contains(logBuf.String(), "resumed group auto-reply") {
			t.Fatalf("expected clear resume log after human intervention, got:\n%s", logBuf.String())
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_after_at_1", "om_ai_5", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 after reset 1", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_after_at_2", "om_ai_6", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 after reset 2", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_after_at_3", "om_ai_7", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 after reset 3 paused", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 7 {
			t.Fatalf("after reset, 2 turns should pass and 3rd should pause again, entries=%d", entryCount())
		}

		// Reset path 2: unrestricted human mention-free intervention inside participated thread.
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_human_thread_1", "om_h_2", "oc_grp_a", "", "om_a_root", "omt_a", "ou_human_owner", "我来接管，按方案 B 推进", false,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 8 {
			t.Fatalf("unrestricted human mention-free thread reply should pass & reset restricted streak, entries=%d", entryCount())
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_after_thread_1", "om_ai_8", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 resumed 1", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_after_thread_2", "om_ai_9", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 resumed 2", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_after_thread_3", "om_ai_10", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 resumed 3 paused", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 10 {
			t.Fatalf("expected 2 more peer turns then pause, entries=%d", entryCount())
		}

		// Reset path 3: unrestricted human standalone group message (ignored by GroupMentionOnly, still resets breaker).
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_human_standalone", "om_h_3", "oc_grp_a", "", "", "", "ou_human_owner", "大家先停一下看群公告", false,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 10 {
			t.Fatalf("standalone chatter should still be ignored by GroupMentionOnly, entries=%d", entryCount())
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_after_standalone_1", "om_ai_11", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 after standalone 1", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_after_standalone_2", "om_ai_12", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 after standalone 2", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_after_standalone_3", "om_ai_13", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 after standalone 3 paused", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 12 {
			t.Fatalf("after standalone human message, 2 turns should pass and 3rd pause, entries=%d", entryCount())
		}

		// Reset path 4: explicit manual reset via ResetGroupAutoReplyGuard.
		fa.ResetGroupAutoReplyGuard("oc_grp_a")
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_ai_after_manual_1", "om_ai_14", "oc_grp_a", "", "om_a_root", "omt_a", "ou_ai_peer", "@_user_1 after manual reset", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 13 {
			t.Fatalf("after manual reset, peer turn should pass, entries=%d", entryCount())
		}
	})

	t.Run("mention-free thread follow-up cap without require_mention_open_ids resets on explicit mention", func(t *testing.T) {
		_, sp, fa, _, sink := setupFeishuTestHarness(t)
		sp.integrations.humanBurst = 50
		ctx := context.Background()

		applyFeishuTestConfig(sp, fa, FeishuConfig{
			Region:                    "cn",
			AppID:                     "cli_test_app",
			AllowOpenIDs:              []string{"ou_human_owner"},
			GroupMentionOnly:          true,
			MaxConsecutiveAutoReplies: 2,
			InstantChatSync:           true,
		})

		entryCount := func() int {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return len(sp.st.Entries)
		}

		// Seed thread with explicit @Collie (resets counter to 0).
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_mf_seed", "om_mf_root", "oc_grp_mf", "", "om_mf_root", "omt_mf", "ou_human_owner", "@_user_1 开始话题", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		// 2 mention-free follow-ups pass; 3rd pauses.
		for i := 1; i <= 3; i++ {
			if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
				fmt.Sprintf("evt_mf_%d", i), fmt.Sprintf("om_mf_%d", i), "oc_grp_mf", "", "om_mf_root", "omt_mf", "ou_human_owner", fmt.Sprintf("免 @ 续聊 %d", i), false,
			), sink); err != nil {
				t.Fatal(err)
			}
		}
		if entryCount() != 3 { // 1 seed + 2 mention-free
			t.Fatalf("expected 1 seed + 2 mention-free turns (3rd paused), entries=%d", entryCount())
		}

		// Explicit @Collie resets the counter so mention-free follow-up works again.
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_mf_reset_at", "om_mf_4", "oc_grp_mf", "", "om_mf_root", "omt_mf", "ou_human_owner", "@_user_1 显式 @ 重置", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_mf_after_reset", "om_mf_5", "oc_grp_mf", "", "om_mf_root", "omt_mf", "ou_human_owner", "重置后的免 @ 续聊", false,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != 5 {
			t.Fatalf("expected explicit @ and next follow-up to pass, entries=%d", entryCount())
		}
	})

	t.Run("feedback group mention-free follow-up breaker trips and resets", func(t *testing.T) {
		_, sp, fa, _, sink := setupFeishuTestHarness(t)
		sp.integrations.humanBurst = 50
		ctx := context.Background()

		applyFeishuTestConfig(sp, fa, FeishuConfig{
			Region:                    "cn",
			AppID:                     "cli_test_app",
			AllowOpenIDs:              []string{"ou_human_owner"},
			FeedbackChatIDs:           []string{"oc_fb_loop"},
			GroupMentionOnly:          true,
			FeedbackThreadFollowUp:    true,
			MaxConsecutiveAutoReplies: 2,
			InstantChatSync:           true,
		})

		triggerCount := func() int {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return len(sp.st.Triggers)
		}

		// External user @Collie starts a feedback thread.
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_fbl_seed", "om_fbl_root", "oc_fb_loop", "", "om_fbl_root", "omt_fbl", "ou_ext_user", "@_user_1 反馈问题", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		// 2 mention-free feedback follow-ups pass; 3rd pauses.
		for i := 1; i <= 3; i++ {
			if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
				fmt.Sprintf("evt_fbl_%d", i), fmt.Sprintf("om_fbl_%d", i), "oc_fb_loop", "", "om_fbl_root", "omt_fbl", "ou_ext_user", fmt.Sprintf("补充日志 %d", i), false,
			), sink); err != nil {
				t.Fatal(err)
			}
		}
		if triggerCount() != 3 { // 1 @Collie + 2 mention-free
			t.Fatalf("expected 3 feedback triggers (3rd mention-free paused), got %d", triggerCount())
		}

		// Allowlisted unrestricted human speaking in the feedback group resets the breaker.
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_fbl_owner", "om_fbl_owner", "oc_fb_loop", "", "", "", "ou_human_owner", "我来跟进一下", false,
		), sink); err != nil {
			t.Fatal(err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_fbl_after", "om_fbl_4", "oc_fb_loop", "", "om_fbl_root", "omt_fbl", "ou_ext_user", "主人发言后的补充", false,
		), sink); err != nil {
			t.Fatal(err)
		}
		if triggerCount() != 4 {
			t.Fatalf("after owner message in feedback group, follow-up should resume, got %d", triggerCount())
		}
	})

	t.Run("concurrent flood enforces exact cap under race detector", func(t *testing.T) {
		_, sp, fa, _, sink := setupFeishuTestHarness(t)
		sp.integrations.humanBurst = 100
		ctx := context.Background()

		applyFeishuTestConfig(sp, fa, FeishuConfig{
			Region:                    "cn",
			AppID:                     "cli_test_app",
			AllowOpenIDs:              []string{"ou_human_owner", "ou_ai_peer"},
			GroupMentionOnly:          true,
			RequireMentionOpenIDs:     []string{"ou_ai_peer"},
			MaxConsecutiveAutoReplies: 3,
			InstantChatSync:           true,
		})

		const workers = 10
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go func(idx int) {
				defer wg.Done()
				<-start
				ev := makeFeishuGroupTextMsg(
					fmt.Sprintf("evt_race_%d", idx),
					fmt.Sprintf("om_race_%d", idx),
					"oc_grp_race",
					"", "om_race_root", "omt_race",
					"ou_ai_peer",
					fmt.Sprintf("@_user_1 concurrent msg %d", idx),
					true,
				)
				if err := fa.handleMessageReceive(ctx, ev, sink); err != nil {
					t.Errorf("worker %d err: %v", idx, err)
				}
			}(i)
		}
		close(start)
		wg.Wait()

		sp.mu.Lock()
		got := len(sp.st.Entries)
		sp.mu.Unlock()
		if got != 3 {
			t.Fatalf("concurrent flood accepted %d entries, want exact cap 3", got)
		}
	})
}

// Regression for review finding #1: saving partial Feishu config (e.g., from Web UI)
// must preserve omitted security guard fields while explicit empty values still clear them,
// and web/js/07b-integrations.js must passthrough configured guard fields on save and clear on reset.
func TestFeishuValidateSavePreservesOmittedSecurityFieldsAndWebPassthrough(t *testing.T) {
	t.Parallel()
	_, sp, fa, _, _ := setupFeishuTestHarness(t)
	mgr := sp.integrations

	// Seed full security config via IntegrationManager.Save.
	seedRaw := json.RawMessage(`{
		"region": "cn",
		"app_id": "cli_preserve",
		"allow_open_ids": ["ou_human_owner", "ou_ai_peer"],
		"approver_open_ids": ["ou_human_owner"],
		"feedback_chat_ids": ["oc_fb_1"],
		"group_mention_only": true,
		"feedback_thread_follow_up": false,
		"require_mention_open_ids": ["ou_ai_peer"],
		"max_consecutive_auto_replies": 3,
		"instant_chat_sync": true
	}`)
	disabled := false
	if _, err := mgr.Save(feishuKind, SaveRequest{Enabled: &disabled, Config: seedRaw}); err != nil {
		t.Fatalf("initial Save: %v", err)
	}

	// 1) Partial Web UI save touching unrelated fields (omitting all 3 security guard keys)
	//    MUST preserve approver_open_ids, require_mention_open_ids, and max_consecutive_auto_replies.
	partialRaw := json.RawMessage(`{
		"region": "cn",
		"app_id": "cli_preserve",
		"allow_open_id": "ou_human_owner, ou_ai_peer",
		"feedback_chat_ids": ["oc_fb_1", "oc_fb_2"],
		"group_mention_only": false,
		"feedback_thread_follow_up": true,
		"instant_chat_sync": true
	}`)
	v, err := mgr.Save(feishuKind, SaveRequest{Enabled: &disabled, Config: partialRaw})
	if err != nil {
		t.Fatalf("partial Save: %v", err)
	}
	afterPartial := parseFeishuConfig(mgr.ConfigSnapshot(feishuKind).Config)
	if afterPartial.GroupMentionOnly != false || !afterPartial.FeedbackThreadFollowUp || len(afterPartial.FeedbackChatIDs) != 2 {
		t.Fatalf("unrelated partial updates did not apply: %+v", afterPartial)
	}
	if len(afterPartial.ApproverOpenIDs) != 1 || afterPartial.ApproverOpenIDs[0] != "ou_human_owner" {
		t.Fatalf("partial Save wiped approver_open_ids: %+v", afterPartial.ApproverOpenIDs)
	}
	if len(afterPartial.RequireMentionOpenIDs) != 1 || afterPartial.RequireMentionOpenIDs[0] != "ou_ai_peer" {
		t.Fatalf("partial Save wiped require_mention_open_ids: %+v", afterPartial.RequireMentionOpenIDs)
	}
	if afterPartial.MaxConsecutiveAutoReplies != 3 {
		t.Fatalf("partial Save wiped max_consecutive_auto_replies: %d", afterPartial.MaxConsecutiveAutoReplies)
	}
	if gotApv, _ := v.Config["approver_open_ids"].([]string); len(gotApv) != 1 || gotApv[0] != "ou_human_owner" {
		t.Fatalf("IntegrationView missing preserved approver_open_ids: %+v", v.Config)
	}

	// 2) Explicit clear via [], "", 0, or null MUST clear each corresponding guard field.
	clearRaw := json.RawMessage(`{
		"region": "cn",
		"app_id": "cli_preserve",
		"allow_open_ids": ["ou_human_owner"],
		"approver_open_ids": [],
		"require_mention_open_ids": "",
		"max_consecutive_auto_replies": 0
	}`)
	if _, err := mgr.Save(feishuKind, SaveRequest{Enabled: &disabled, Config: clearRaw}); err != nil {
		t.Fatalf("explicit clear Save: %v", err)
	}
	afterClear := parseFeishuConfig(mgr.ConfigSnapshot(feishuKind).Config)
	if len(afterClear.ApproverOpenIDs) != 0 || len(afterClear.RequireMentionOpenIDs) != 0 || afterClear.MaxConsecutiveAutoReplies != 0 {
		t.Fatalf("explicit clear failed: %+v", afterClear)
	}
	if fa == nil {
		t.Fatal("nil adapter")
	}

	// 3) Web UI 07b-integrations.js passthrough & reset contract check.
	jsPath := filepath.Join("..", "..", "web", "js", "07b-integrations.js")
	jsBytes, err := os.ReadFile(jsPath)
	if err != nil {
		t.Fatalf("read 07b-integrations.js: %v", err)
	}
	jsSrc := string(jsBytes)
	for _, needle := range []string{
		"payload.approver_open_ids = d.approver_open_ids",
		"payload.require_mention_open_ids = d.require_mention_open_ids",
		"payload.max_consecutive_auto_replies = d.max_consecutive_auto_replies",
		"approver_open_ids: [], feedback_chat_ids: [], group_mention_only: true, feedback_thread_follow_up: false, require_mention_open_ids: [], max_consecutive_auto_replies: 0",
	} {
		if !strings.Contains(jsSrc, needle) {
			t.Fatalf("07b-integrations.js missing expected passthrough/reset contract %q", needle)
		}
	}
}

// Regression for review finding #2: ValidateSave rejects malformed types and invalid/uppercase
// open_id entries; runtime parsing fails closed without wiping sibling fields or falling open.
func TestFeishuStrictConfigValidationAndFailClosedRuntime(t *testing.T) {
	t.Parallel()
	_, sp, fa, _, sink := setupFeishuTestHarness(t)
	ctx := context.Background()

	invalidPayloads := []struct {
		name string
		raw  string
	}{
		{"malformed JSON", `{bad json`},
		{"string max_consecutive_auto_replies", `{"app_id":"cli_1","max_consecutive_auto_replies":"3"}`},
		{"float max_consecutive_auto_replies", `{"app_id":"cli_1","max_consecutive_auto_replies":2.5}`},
		{"negative max_consecutive_auto_replies", `{"app_id":"cli_1","max_consecutive_auto_replies":-1}`},
		{"number approver_open_ids", `{"app_id":"cli_1","approver_open_ids":123}`},
		{"object approver_open_ids", `{"app_id":"cli_1","approver_open_ids":{"a":"ou_1"}}`},
		{"mixed int array approver_open_ids", `{"app_id":"cli_1","approver_open_ids":["ou_1", 42]}`},
		{"empty element in approver_open_ids array", `{"app_id":"cli_1","approver_open_ids":[""]}`},
		{"whitespace element in approver_open_ids array", `{"app_id":"cli_1","approver_open_ids":["   "]}`},
		{"uppercase OU_ in approver_open_ids", `{"app_id":"cli_1","approver_open_ids":["OU_owner"]}`},
		{"mixed-case Ou_ in approver_open_ids", `{"app_id":"cli_1","approver_open_ids":["Ou_owner"]}`},
		{"non-ou prefix in approver_open_ids", `{"app_id":"cli_1","approver_open_ids":["oc_group_1"]}`},
		{"partial invalid in approver_open_ids", `{"app_id":"cli_1","approver_open_ids":["ou_valid","OU_bad"]}`},
		{"string uppercase OU_ in approver_open_ids", `{"app_id":"cli_1","approver_open_ids":"OU_owner"}`},
		{"number require_mention_open_ids", `{"app_id":"cli_1","require_mention_open_ids":99}`},
		{"empty element in require_mention_open_ids", `{"app_id":"cli_1","require_mention_open_ids":[""]}`},
		{"uppercase OU_ in require_mention_open_ids", `{"app_id":"cli_1","require_mention_open_ids":["OU_peer"]}`},
		{"non-ou prefix in require_mention_open_ids", `{"app_id":"cli_1","require_mention_open_ids":["plain_user"]}`},
	}
	for _, tc := range invalidPayloads {
		if _, err := fa.ValidateSave(json.RawMessage(tc.raw)); err == nil {
			t.Fatalf("%s: expected ValidateSave error, got nil for %s", tc.name, tc.raw)
		}
	}

	// Runtime fail-closed on corrupted persisted JSON (e.g., out-of-band DB edit):
	// must NOT swallow errors to fail open to allow_open_ids or wipe allow_open_ids.
	corruptRaw := json.RawMessage(`{
		"region": "cn",
		"app_id": "cli_corrupt",
		"allow_open_ids": ["ou_human_owner", "ou_ai_peer"],
		"approver_open_ids": "OU_HUMAN_OWNER",
		"require_mention_open_ids": ["OU_AI_PEER"],
		"max_consecutive_auto_replies": "3"
	}`)
	corruptCfg := parseFeishuConfig(corruptRaw)
	if len(corruptCfg.AllowOpenIDs) != 2 {
		t.Fatalf("malformed guard fields must NOT wipe sibling allow_open_ids: %+v", corruptCfg.AllowOpenIDs)
	}
	if !corruptCfg.approverConfigInvalid || !corruptCfg.requireMentionConfigInvalid || !corruptCfg.maxAutoRepliesConfigInvalid {
		t.Fatalf("expected fail-closed flags set on corrupted config: %+v", corruptCfg)
	}
	if corruptCfg.MaxConsecutiveAutoReplies != 1 {
		t.Fatalf("corrupted max_consecutive_auto_replies must fail closed to 1, got %d", corruptCfg.MaxConsecutiveAutoReplies)
	}
	if fa.allowApprover(corruptCfg, "ou_human_owner") || fa.allowApprover(corruptCfg, "ou_ai_peer") {
		t.Fatalf("corrupted approver_open_ids must fail closed for all senders")
	}
	if !fa.requiresMention(corruptCfg, "ou_human_owner") || !fa.requiresMention(corruptCfg, "ou_ai_peer") {
		t.Fatalf("corrupted require_mention_open_ids must fail closed (require mention for all senders)")
	}
	if fa.allowGroupThreadFollowUp(corruptCfg, "oc_grp_x", "ou_human_owner", "omt_1", "om_r", "om_p") {
		t.Fatalf("corrupted require_mention_open_ids must block mention-free group follow-up")
	}

	// Card action under corrupted approver_open_ids MUST fail closed without resolving approval card.
	scope, err := normalizeApprovalScope(approvalActionPeerSend, "peer-x", "", []string{"1"}, []string{"确认发送", "取消"})
	if err != nil {
		t.Fatalf("normalizeApprovalScope: %v", err)
	}
	apvEntry, _, err := sp.postReplyWithGrounding(mainThread, "审批测试卡", "", "", []string{"确认发送", "取消"}, false, nil, SourceMeta{}, false, "", nil, scope)
	if err != nil {
		t.Fatalf("postReplyWithGrounding: %v", err)
	}
	_ = saveIntegrationMessage(sp.db, IntegrationMessage{
		EntryID: apvEntry.ID, Kind: feishuKind, ChatID: "oc_p2p_c", ExternalID: "om_card_" + apvEntry.ID,
	})
	fa.mu.Lock()
	fa.activeCfg = corruptCfg
	fa.mu.Unlock()

	resp, err := fa.handleCardAction(ctx, makeFeishuCardClickEvent(
		"evt_corrupt_apv", "ou_human_owner", "oc_p2p_c", "om_card_"+apvEntry.ID,
		map[string]any{"action": "pick_opt", "entry_id": apvEntry.ID, "opt_idx": "0"}, "",
	), sink)
	if err != nil || resp == nil || resp.Toast == nil || resp.Toast.Type != "warning" || resp.Card != nil {
		t.Fatalf("card action under corrupted approver_open_ids must fail closed: resp=%+v err=%v", resp, err)
	}
	if rec, ok := sp.approvalStatusForEntry(apvEntry.ID); !ok || rec.Status != approvalStatusPending {
		t.Fatalf("corrupted approver_open_ids must keep approval pending: ok=%v rec=%+v", ok, rec)
	}

	// Direct in-memory struct with uppercase OU_ entry must also fail closed.
	structInvalidCfg := FeishuConfig{
		AllowOpenIDs:    []string{"ou_human_owner"},
		ApproverOpenIDs: []string{"OU_human_owner"},
	}
	if fa.allowApprover(structInvalidCfg, "ou_human_owner") || fa.allowApprover(structInvalidCfg, "OU_human_owner") {
		t.Fatalf("invalid uppercase ApproverOpenIDs struct must fail closed")
	}

	// Partial ValidateSave when persisted DB has corrupted approver_open_ids must refuse to silently clear it.
	sp.integrations.mu.Lock()
	sp.integrations.records[feishuKind] = IntegrationRecord{Kind: feishuKind, Enabled: false, Config: corruptRaw}
	sp.integrations.mu.Unlock()
	if _, err := fa.ValidateSave(json.RawMessage(`{"region":"cn","app_id":"cli_corrupt","allow_open_ids":["ou_human_owner"]}`)); err == nil {
		t.Fatalf("partial ValidateSave must refuse to silently drop corrupted persisted guard config")
	}
}

// Regression for review finding #3: when require_mention_open_ids is configured,
// normal human group conversation (mention-free thread follow-up OR group_mention_only=false)
// must NEVER be paused by max_consecutive_auto_replies and must NEVER consume AI quota;
// human messages interleave-reset AI quota cleanly.
func TestFeishuMaxConsecutiveAutoRepliesHumanNotMisblocked(t *testing.T) {
	t.Parallel()
	_, sp, fa, _, sink := setupFeishuTestHarness(t)
	sp.integrations.humanBurst = 100
	ctx := context.Background()

	cfg := FeishuConfig{
		Region:                    "cn",
		AppID:                     "cli_test_app",
		AllowOpenIDs:              []string{"ou_human_owner", "ou_ai_peer"},
		GroupMentionOnly:          true,
		RequireMentionOpenIDs:     []string{"ou_ai_peer"},
		MaxConsecutiveAutoReplies: 2,
		InstantChatSync:           true,
	}
	applyFeishuTestConfig(sp, fa, cfg)

	entryCount := func() int {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		return len(sp.st.Entries)
	}

	// Scenario 1: Human consecutive mention-free messages in a participated thread (5 turns > max=2).
	// All 5 MUST pass and MUST NOT consume AI's 2-turn budget.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_hum_seed", "om_hum_root", "oc_grp_hum", "", "om_hum_root", "omt_hum", "ou_human_owner", "@_user_1 开始讨论", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			fmt.Sprintf("evt_hum_follow_%d", i), fmt.Sprintf("om_hum_f_%d", i), "oc_grp_hum",
			"", "om_hum_root", "omt_hum", "ou_human_owner", fmt.Sprintf("人类免@连续发言 %d", i), false,
		), sink); err != nil {
			t.Fatal(err)
		}
	}
	if entryCount() != 6 {
		t.Fatalf("human consecutive mention-free turns must never be blocked, entries=%d want=6", entryCount())
	}

	// Scenario 2: AI consecutive turns right after human's 5 turns -> full 2-turn budget intact, 3rd pauses.
	for i := 1; i <= 3; i++ {
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			fmt.Sprintf("evt_ai_seq_%d", i), fmt.Sprintf("om_ai_seq_%d", i), "oc_grp_hum",
			"", "om_hum_root", "omt_hum", "ou_ai_peer", fmt.Sprintf("@_user_1 AI 连续发言 %d", i), true,
		), sink); err != nil {
			t.Fatal(err)
		}
	}
	if entryCount() != 8 { // 6 human + 2 AI (3rd AI paused)
		t.Fatalf("AI should get full 2-turn budget after human chatter then pause on 3rd, entries=%d want=8", entryCount())
	}

	// Scenario 3: Human interleaving (mention-free in thread) resets AI counter before & after limit.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_hum_interleave_1", "om_hum_il_1", "oc_grp_hum", "", "om_hum_root", "omt_hum", "ou_human_owner", "人类穿插一句", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	// AI gets 1 turn -> human interleaves again (resets 1 -> 0) -> AI gets 2 more turns -> 3rd pauses.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_ai_il_1", "om_ai_il_1", "oc_grp_hum", "", "om_hum_root", "omt_hum", "ou_ai_peer", "@_user_1 AI 穿插后第 1 轮", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_hum_interleave_2", "om_hum_il_2", "oc_grp_hum", "", "om_hum_root", "omt_hum", "ou_human_owner", "人类再次穿插重置", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	for i := 2; i <= 4; i++ {
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			fmt.Sprintf("evt_ai_il_%d", i), fmt.Sprintf("om_ai_il_%d", i), "oc_grp_hum",
			"", "om_hum_root", "omt_hum", "ou_ai_peer", fmt.Sprintf("@_user_1 AI 重置后第 %d 轮", i), true,
		), sink); err != nil {
			t.Fatal(err)
		}
	}
	if entryCount() != 13 { // 8 + hum_il_1 + ai_il_1 + hum_il_2 + ai_il_2 + ai_il_3 (ai_il_4 paused)
		t.Fatalf("human interleaving must reset AI counter cleanly, entries=%d want=13", entryCount())
	}

	// Scenario 4: GroupMentionOnly=false with require_mention_open_ids configured -> human consecutive
	// messages without @ still all pass while AI still requires @ and is capped at 2.
	cfgNoMentionOnly := cfg
	cfgNoMentionOnly.GroupMentionOnly = false
	applyFeishuTestConfig(sp, fa, cfgNoMentionOnly)
	base := entryCount()
	for i := 1; i <= 4; i++ {
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			fmt.Sprintf("evt_gmo_hum_%d", i), fmt.Sprintf("om_gmo_hum_%d", i), "oc_grp_gmo_false",
			"", "", "", "ou_human_owner", fmt.Sprintf("自由群人类连续发言 %d", i), false,
		), sink); err != nil {
			t.Fatal(err)
		}
	}
	if entryCount() != base+4 {
		t.Fatalf("GroupMentionOnly=false human turns must all pass, entries=%d want=%d", entryCount(), base+4)
	}
}

// Regression for review finding #4:
// - Stale WS redeliveries of old human messages (committed, standalone, or feedback) must NOT reset a tripped breaker.
// - test_ping, already-resolved, or invalid card actions must NOT reset a tripped breaker; only valid committed card actions do.
// - Concurrent in-flight WS redelivery of a restricted AI message must wait on beginInboundMessage and NEVER double-deduct quota.
// - Stale rollback closure after state eviction/replacement must NOT decrement the new state (cur != st guard).
func TestFeishuLoopGuardDedupAndInFlightOrdering(t *testing.T) {
	t.Parallel()

	t.Run("stale WS redeliveries and non-resolving card clicks never bypass tripped breaker", func(t *testing.T) {
		t.Parallel()
		_, sp, fa, _, sink := setupFeishuTestHarness(t)
		sp.integrations.humanBurst = 100
		ctx := context.Background()

		applyFeishuTestConfig(sp, fa, FeishuConfig{
			Region:                    "cn",
			AppID:                     "cli_test_app",
			AllowOpenIDs:              []string{"ou_human_owner", "ou_ai_peer"},
			FeedbackChatIDs:           []string{"oc_fb_dedup"},
			GroupMentionOnly:          true,
			FeedbackThreadFollowUp:    true,
			RequireMentionOpenIDs:     []string{"ou_ai_peer"},
			MaxConsecutiveAutoReplies: 2,
			InstantChatSync:           true,
		})

		entryCount := func() int {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return len(sp.st.Entries)
		}
		triggerCount := func() int {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return len(sp.st.Triggers)
		}

		// Record an earlier committed human message and an earlier standalone human message in oc_grp_dedup.
		oldHumanMsg := makeFeishuGroupTextMsg("evt_h_old_1", "om_h_old_1", "oc_grp_dedup", "", "om_d_root", "omt_d", "ou_human_owner", "@_user_1 历史人类消息", true)
		if err := fa.handleMessageReceive(ctx, oldHumanMsg, sink); err != nil {
			t.Fatal(err)
		}
		oldStandaloneMsg := makeFeishuGroupTextMsg("evt_h_stand_1", "om_h_stand_1", "oc_grp_dedup", "", "", "", "ou_human_owner", "历史闲聊", false)
		if err := fa.handleMessageReceive(ctx, oldStandaloneMsg, sink); err != nil {
			t.Fatal(err)
		}

		// Prepare one already-resolved card and one unresolved card in oc_grp_dedup.
		resolvedCard, _ := sp.Reply(mainThread, "已处理的历史卡片", "", []string{"同意", "取消"}, false)
		_ = saveIntegrationMessage(sp.db, IntegrationMessage{
			EntryID: resolvedCard.ID, Kind: feishuKind, ChatID: "oc_grp_dedup", ExternalID: "om_card_done", Resolved: true,
		})
		sp.mu.Lock()
		sp.st.Dismissed[resolvedCard.ID] = true
		sp.mu.Unlock()

		liveCard, _ := sp.Reply(mainThread, "待处理的群卡片", "", nil, true)
		_ = saveIntegrationMessage(sp.db, IntegrationMessage{
			EntryID: liveCard.ID, Kind: feishuKind, ChatID: "oc_grp_dedup", ExternalID: "om_card_live",
		})

		// Trip the breaker with 2 AI turns -> 3rd AI turn paused.
		for i := 1; i <= 3; i++ {
			if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
				fmt.Sprintf("evt_d_ai_%d", i), fmt.Sprintf("om_d_ai_%d", i), "oc_grp_dedup",
				"", "om_d_root", "omt_d", "ou_ai_peer", fmt.Sprintf("@_user_1 AI turn %d", i), true,
			), sink); err != nil {
				t.Fatal(err)
			}
		}
		trippedEntries := entryCount()

		// 1) WS redelivery of old committed human message MUST NOT reset breaker.
		if err := fa.handleMessageReceive(ctx, oldHumanMsg, sink); err != nil {
			t.Fatal(err)
		}
		// 2) WS redelivery of old standalone human message MUST NOT reset breaker.
		if err := fa.handleMessageReceive(ctx, oldStandaloneMsg, sink); err != nil {
			t.Fatal(err)
		}
		// 3) Clicking test_ping card button MUST NOT reset breaker.
		if _, err := fa.handleCardAction(ctx, makeFeishuCardClickEvent(
			"evt_card_ping", "ou_human_owner", "oc_grp_dedup", "om_ping",
			map[string]any{"action": "test_ping"}, "",
		), sink); err != nil {
			t.Fatal(err)
		}
		// 4) Clicking an already-resolved card MUST NOT reset breaker.
		if _, err := fa.handleCardAction(ctx, makeFeishuCardClickEvent(
			"evt_card_already_done", "ou_human_owner", "oc_grp_dedup", "om_card_done",
			map[string]any{"action": "pick_opt", "entry_id": resolvedCard.ID, "opt_idx": "0"}, "",
		), sink); err != nil {
			t.Fatal(err)
		}
		// 5) Clicking an unknown action on liveCard MUST NOT reset breaker.
		if _, err := fa.handleCardAction(ctx, makeFeishuCardClickEvent(
			"evt_card_unknown_act", "ou_human_owner", "oc_grp_dedup", "om_card_live",
			map[string]any{"action": "unknown_op", "entry_id": liveCard.ID}, "",
		), sink); err != nil {
			t.Fatal(err)
		}

		// Verify breaker is STILL paused after all 5 bypass attempts!
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_d_ai_still_paused", "om_d_ai_still_paused", "oc_grp_dedup",
			"", "om_d_root", "omt_d", "ou_ai_peer", "@_user_1 应仍处于熔断状态", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != trippedEntries {
			t.Fatalf("stale redeliveries / test_ping / resolved card bypassed tripped breaker! before=%d after=%d", trippedEntries, entryCount())
		}

		// 6) Clicking a REAL unresolved card action (ack) commits -> DOES reset breaker!
		ackResp, err := fa.handleCardAction(ctx, makeFeishuCardClickEvent(
			"evt_card_real_ack", "ou_human_owner", "oc_grp_dedup", "om_card_live",
			map[string]any{"action": "ack", "entry_id": liveCard.ID}, "",
		), sink)
		if err != nil || ackResp == nil || ackResp.Toast == nil || ackResp.Toast.Type != "success" {
			t.Fatalf("real unresolved ack failed: resp=%+v err=%v", ackResp, err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_d_ai_after_real_ack", "om_d_ai_after_real_ack", "oc_grp_dedup",
			"", "om_d_root", "omt_d", "ou_ai_peer", "@_user_1 有效卡片操作后恢复", true,
		), sink); err != nil {
			t.Fatal(err)
		}
		if entryCount() != trippedEntries+1 {
			t.Fatalf("expected AI turn accepted after real unresolved card commit, before=%d after=%d", trippedEntries, entryCount())
		}

		// 7) Feedback group stale WS redelivery of earlier @Collie MUST NOT reset tripped feedback breaker.
		oldFbMention := makeFeishuGroupTextMsg("evt_fb_old_at", "om_fb_old_root", "oc_fb_dedup", "", "om_fb_old_root", "omt_fbd", "ou_ext_user", "@_user_1 历史反馈 @", true)
		if err := fa.handleMessageReceive(ctx, oldFbMention, sink); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 3; i++ {
			if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
				fmt.Sprintf("evt_fbd_f_%d", i), fmt.Sprintf("om_fbd_f_%d", i), "oc_fb_dedup",
				"", "om_fb_old_root", "omt_fbd", "ou_ext_user", fmt.Sprintf("反馈续聊 %d", i), false,
			), sink); err != nil {
				t.Fatal(err)
			}
		}
		fbPausedTriggers := triggerCount()
		// Redeliver oldFbMention -> must NOT reset feedback breaker!
		if err := fa.handleMessageReceive(ctx, oldFbMention, sink); err != nil {
			t.Fatal(err)
		}
		if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
			"evt_fbd_still_paused", "om_fbd_still_paused", "oc_fb_dedup",
			"", "om_fb_old_root", "omt_fbd", "ou_ext_user", "重投旧 @ 不应解熔断", false,
		), sink); err != nil {
			t.Fatal(err)
		}
		if triggerCount() != fbPausedTriggers {
			t.Fatalf("stale feedback @Collie redelivery bypassed tripped breaker! before=%d after=%d", fbPausedTriggers, triggerCount())
		}
	})

	t.Run("concurrent in-flight WS redelivery never double-deducts quota", func(t *testing.T) {
		t.Parallel()
		_, sp, fa, _, sink := setupFeishuTestHarness(t)
		sp.integrations.humanBurst = 100
		ctx := context.Background()

		// Custom fake Feishu HTTP server that holds ONLY the first chat history lookup
		// (for om_inflight_1) behind a barrier so we deterministically test an in-flight
		// duplicate redelivery arriving concurrently with a legitimate 2nd message (om_inflight_2).
		firstEntered := make(chan struct{})
		releaseFirst := make(chan struct{})
		var histCalls atomic.Int32
		gateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
				_, _ = w.Write([]byte(`{"code":0,"msg":"ok","tenant_access_token":"t-gate-tok","expire":7200}`))
			case r.Method == http.MethodGet && r.URL.Path == "/open-apis/im/v1/messages":
				if histCalls.Add(1) == 1 {
					close(firstEntered)
					<-releaseFirst
				}
				_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":{"items":[],"has_more":false}}`))
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reactions"):
				_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":{"reaction_id":"r_1"}}`))
			default:
				_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":{}}`))
			}
		}))
		t.Cleanup(gateSrv.Close)

		fa.baseURLOverride = gateSrv.URL
		fa.httpClient = gateSrv.Client()
		fa.mu.Lock()
		fa.activeClient = fa.newSDKClient("cli_test_app", "sec_valid_feishu_test", "cn")
		fa.mu.Unlock()

		applyFeishuTestConfig(sp, fa, FeishuConfig{
			Region:                    "cn",
			AppID:                     "cli_test_app",
			AllowOpenIDs:              []string{"ou_human_owner", "ou_ai_peer"},
			GroupMentionOnly:          true,
			RequireMentionOpenIDs:     []string{"ou_ai_peer"},
			MaxConsecutiveAutoReplies: 2,
			InstantChatSync:           true,
		})

		msg1 := makeFeishuGroupTextMsg("evt_inf_1", "om_inf_1", "oc_grp_inf", "", "om_inf_root", "omt_inf", "ou_ai_peer", "@_user_1 first AI turn", true)
		msg2 := makeFeishuGroupTextMsg("evt_inf_2", "om_inf_2", "oc_grp_inf", "", "om_inf_root", "omt_inf", "ou_ai_peer", "@_user_1 second AI turn", true)

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := fa.handleMessageReceive(ctx, msg1, sink); err != nil {
				t.Errorf("msg1 err: %v", err)
			}
		}()

		// Wait until msg1 holds beginInboundMessage("om_inf_1") and slot 1/2.
		select {
		case <-firstEntered:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for msg1 to enter in-flight group context fetch")
		}

		// Launch concurrent WS redelivery of msg1: it MUST block on beginInboundMessage
		// without reserving slot 2/2.
		go func() {
			defer wg.Done()
			if err := fa.handleMessageReceive(ctx, msg1, sink); err != nil {
				t.Errorf("msg1 dup err: %v", err)
			}
		}()
		// Give the duplicate goroutine time to reach beginInboundMessage.
		time.Sleep(40 * time.Millisecond)

		// Now send legitimate msg2 WHILE msg1 and its duplicate are still in-flight:
		// msg2 MUST NOT be dropped by a double-reserved quota!
		if err := fa.handleMessageReceive(ctx, msg2, sink); err != nil {
			t.Fatalf("msg2 err: %v", err)
		}

		close(releaseFirst)
		wg.Wait()

		sp.mu.Lock()
		got := len(sp.st.Entries)
		sp.mu.Unlock()
		if got != 2 {
			t.Fatalf("in-flight WS redelivery caused false drop or duplicate commit: got %d entries, want 2", got)
		}
	})

	t.Run("rollback cur != st guard ignores evicted and recreated chat state", func(t *testing.T) {
		t.Parallel()
		fa := newFeishuAdapter(nil, nil)

		ok, rollback := fa.reserveGroupAutoReply("oc_grp_evict", 2, "ou_ai_peer")
		if !ok || rollback == nil {
			t.Fatalf("initial reserve failed")
		}
		// Simulate map eviction followed by creation of a brand-new state with the same epoch=0.
		fresh := &feishuGroupAutoReplyState{consecutive: 1, epoch: 0}
		fa.mu.Lock()
		fa.groupAutoReplies["oc_grp_evict"] = fresh
		fa.mu.Unlock()

		// Invoking the stale rollback MUST NOT touch the fresh state pointer.
		rollback()

		fa.mu.Lock()
		got := fresh.consecutive
		fa.mu.Unlock()
		if got != 1 {
			t.Fatalf("stale rollback mutated recreated state: consecutive=%d, want 1", got)
		}
	})
}

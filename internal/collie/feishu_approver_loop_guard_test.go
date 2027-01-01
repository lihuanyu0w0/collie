package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"testing"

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

	// 2) Negative max_consecutive_auto_replies clamps safely to 0 (disabled).
	negCfg := parseFeishuConfig(json.RawMessage(`{"max_consecutive_auto_replies":-3}`))
	if negCfg.MaxConsecutiveAutoReplies != 0 {
		t.Fatalf("negative max_consecutive_auto_replies = %d, want 0", negCfg.MaxConsecutiveAutoReplies)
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

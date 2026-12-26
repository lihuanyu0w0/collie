package collie

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTelegramMarkdownToHTMLConversionAndTagSafeChunking(t *testing.T) {
	// 1. Screenshot regression: bold, inline code, paths, and #IDs render cleanly as Telegram HTML.
	sample := "### 电影订阅总览\n" +
		"当前共有 **13 部** 电影订阅 (全部为订阅中 `R`):\n\n" +
		"**手动订阅 (admin, 7 部)**\n" +
		"1. 复仇者联盟 5 (2026) — `#369`\n" +
		"路径 `~/MoviePilot-Skill` 与 *斜体备注*，参考 [官方文档](https://example.com/docs?a=1&b=2)。\n" +
		"危险链接 [xss](javascript:alert(1)) 与 HTML <script>&\"test\"</script> 和 2 * 3 * 4 以及 sync_hub_messages。\n\n" +
		"```go\nif a < b && c > d {\n    fmt.Println(\"**not bold**\")\n}\n```\n\n" +
		"```\nplain <code_block>\n```"

	got := markdownToTelegramHTML(sample)

	for _, want := range []string{
		"<b>电影订阅总览</b>",
		"<b>13 部</b>",
		"<code>R</code>",
		"<b>手动订阅 (admin, 7 部)</b>",
		"<code>#369</code>",
		"<code>~/MoviePilot-Skill</code>",
		"<i>斜体备注</i>",
		`<a href="https://example.com/docs?a=1&amp;b=2">官方文档</a>`,
		"&lt;script&gt;&amp;&#34;test&#34;&lt;/script&gt;",
		"2 * 3 * 4",
		"sync_hub_messages",
		`<pre><code class="language-go">if a &lt; b &amp;&amp; c &gt; d {`,
		`fmt.Println(&#34;**not bold**&#34;)`,
		"</code></pre>",
		"<pre><code>plain &lt;code_block&gt;</code></pre>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("markdownToTelegramHTML missing %q\nfull output:\n%s", want, got)
		}
	}
	for _, forbidden := range []string{
		"**13 部**",
		"`#369`",
		"`~/MoviePilot-Skill`",
		"<script>",
		`href="javascript:`,
		"<b><b>",
	} {
		if strings.Contains(got, forbidden) {
			t.Errorf("markdownToTelegramHTML must not contain %q\nfull output:\n%s", forbidden, got)
		}
	}

	// 2. Long message with large fenced code block + bold + inline code splits cleanly without ever breaking HTML tags.
	longCode := "```python\n" + strings.Repeat("print('hello <world> & **raw**', 12345)\n", 60) + "```\n\n" +
		strings.Repeat("普通段落 **加粗内容** 与 `inline_code` 说明文本。\n", 40)
	chunks := formatTelegramEntryChunks(&Entry{
		ID:      "e-long-md",
		Role:    "collie",
		Text:    longCode,
		Options: []string{"确认继续", "先取消"},
	}, 900)
	if len(chunks) < 3 {
		t.Fatalf("expected >=3 chunks for long markdown, got %d", len(chunks))
	}
	for i, ch := range chunks {
		if utf8.RuneCountInString(ch.html) > 4096 {
			t.Fatalf("chunk %d exceeded Telegram 4096 rune limit: %d", i, utf8.RuneCountInString(ch.html))
		}
		for _, tag := range []string{"pre", "code", "b", "i"} {
			openCnt := strings.Count(ch.html, "<"+tag+">") + strings.Count(ch.html, "<"+tag+" ")
			closeCnt := strings.Count(ch.html, "</"+tag+">")
			if openCnt != closeCnt {
				t.Fatalf("chunk %d has unbalanced <%s> tags (open=%d close=%d):\n%s", i, tag, openCnt, closeCnt, ch.html)
			}
		}
		// InlineKeyboard must be attached ONLY to the final chunk.
		if i < len(chunks)-1 && ch.replyMarkup != nil {
			t.Fatalf("non-final chunk %d should not carry replyMarkup", i)
		}
		if i == len(chunks)-1 {
			if ch.replyMarkup == nil || len(ch.replyMarkup.InlineKeyboard) != 2 {
				t.Fatalf("final chunk missing 2-row inline keyboard: %+v", ch.replyMarkup)
			}
		}
	}
}

func TestTelegramHTML400ParseFallbackPreservesMarkup(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	const token = "444555666:AA_HTML_FALLBACK_MARKUP_TOKEN"
	var (
		mu     sync.Mutex
		bodies []map[string]any
		errMsg atomic.Value
	)
	errMsg.Store("Bad Request: can't parse entities: unsupported start tag")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		if body["parse_mode"] == "HTML" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"` + errMsg.Load().(string) + `"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":202}}`))
	}))
	defer srv.Close()

	_, _, tg, _ := newTestTelegramEnv(t)
	tg.apiBaseURL = srv.URL

	tc := TelegramConfig{ChatID: "123456", Bidirectional: true, DisableLinkPreview: true}
	markup := buildTelegramOptionsMarkup("e99", []string{"执行发布", "暂缓"})
	mid, err := tg.sendMessageWithMarkupAndRetry(context.Background(), srv.Client(), token, tc, "<b>broken", "fallback plain", markup)
	if err != nil || mid != "202" {
		t.Fatalf("expected HTML 400 fallback to succeed, mid=%q err=%v", mid, err)
	}
	mu.Lock()
	if len(bodies) != 2 || bodies[0]["parse_mode"] != "HTML" || bodies[1]["parse_mode"] != nil || bodies[1]["text"] != "fallback plain" || bodies[1]["reply_markup"] == nil {
		mu.Unlock()
		t.Fatalf("unexpected fallback bodies: %+v", bodies)
	}
	bodies = nil
	mu.Unlock()

	// Also verify generic 400 parse error triggers fallback.
	errMsg.Store("Bad Request: HTML parse error at byte offset 5")
	if _, err := tg.sendMessageWithMarkupAndRetry(context.Background(), srv.Client(), token, tc, "<b>bad2", "plain2", markup); err != nil {
		t.Fatalf("expected generic 400 parse fallback to succeed, got %v", err)
	}
	mu.Lock()
	if len(bodies) != 2 || bodies[1]["parse_mode"] != nil || bodies[1]["text"] != "plain2" {
		mu.Unlock()
		t.Fatalf("unexpected generic parse fallback bodies: %+v", bodies)
	}
	mu.Unlock()
}

func TestTelegramInlineKeyboardAndCallbackQueryFullLifecycle(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	const token = "666777888:AA_INLINE_KB_CALLBACK_TOKEN"

	var (
		mu              sync.Mutex
		allowedUpdates  []string
		sentPayloads    []map[string]any
		answerCalls     []map[string]any
		editMarkupCalls []map[string]any
		pollSeq         atomic.Int32
	)
	var callbackUpdates []telegramUpdate
	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		method := strings.TrimPrefix(r.URL.Path, "/bot"+token+"/")
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)

		switch method {
		case "getMe":
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":777,"is_bot":true,"first_name":"Collie","username":"collie_kb_bot"}}`))
		case "deleteWebhook", "setMyCommands", "sendChatAction":
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "sendMessage":
			mu.Lock()
			sentPayloads = append(sentPayloads, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":808}}`))
		case "answerCallbackQuery":
			mu.Lock()
			answerCalls = append(answerCalls, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "editMessageReplyMarkup":
			mu.Lock()
			editMarkupCalls = append(editMarkupCalls, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "getUpdates":
			if au, ok := body["allowed_updates"].([]any); ok {
				mu.Lock()
				allowedUpdates = nil
				for _, v := range au {
					if s, ok := v.(string); ok {
						allowedUpdates = append(allowedUpdates, s)
					}
				}
				mu.Unlock()
			}
			if pollSeq.Add(1) == 1 {
				b, _ := json.Marshal(map[string]any{"ok": true, "result": callbackUpdates})
				_, _ = w.Write(b)
				return
			}
			cancelRun()
			_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	sp, mgr, tg, _ := newTestTelegramEnv(t)
	tg.apiBaseURL = srv.URL

	enabled := true
	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"chat_id":"123456","bidirectional":true}`),
		Secrets: map[string]string{"bot_token": token},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// 1. Inbound Telegram message -> Collie posts --opt reply with approval scope ->
	//    Telegram receives HTML + native InlineKeyboard with 1 button per row and <=64B callback_data.
	sink := &managerSink{mgr: mgr, kind: telegramKind}
	var userEntryID string
	if err := sink.EmitHuman(context.Background(), HumanEvent{
		Source:   telegramKind,
		DedupKey: "tg-kb-in-1",
		Thread:   mainThread,
		From:     telegramKind,
		Text:     "请准备发布脚本",
		ChatID:   "123456",
		ChatType: "p2p",
		OnEntry:  func(id string) { userEntryID = id },
	}); err != nil {
		t.Fatalf("EmitHuman: %v", err)
	}

	replyEntry, _, err := sp.postReplyWithGrounding(
		mainThread,
		"已准备好 **NAS v4** 发布脚本，是否立即部署？",
		userEntryID,
		"",
		[]string{"立即部署", "先跳过"},
		false,
		nil,
		SourceMeta{},
		false,
		"",
		nil,
		approvalScope{label: "external"},
	)
	if err != nil || replyEntry == nil {
		t.Fatalf("postReplyWithGrounding: entry=%v err=%v", replyEntry, err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(sentPayloads)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	mu.Lock()
	if len(sentPayloads) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 sendMessage payload, got %d", len(sentPayloads))
	}
	payload := sentPayloads[0]
	mu.Unlock()

	if payload["parse_mode"] != "HTML" {
		t.Fatalf("expected parse_mode=HTML, got %v", payload["parse_mode"])
	}
	if txt, _ := payload["text"].(string); !strings.Contains(txt, "<b>NAS v4</b>") {
		t.Fatalf("expected Markdown bold converted to HTML <b>, got %q", txt)
	}
	rm, ok := payload["reply_markup"].(map[string]any)
	if !ok {
		t.Fatalf("expected reply_markup in sendMessage, got %+v", payload)
	}
	rows, _ := rm["inline_keyboard"].([]any)
	if len(rows) != 2 {
		t.Fatalf("expected 2 inline_keyboard rows (1 button/row), got %+v", rows)
	}
	wantCB1 := "opt:" + replyEntry.ID + ":1"
	wantCB2 := "opt:" + replyEntry.ID + ":2"
	if len(wantCB1) > 64 || len(wantCB2) > 64 {
		t.Fatalf("callback_data exceeded 64 bytes: %q %q", wantCB1, wantCB2)
	}
	row0 := rows[0].([]any)[0].(map[string]any)
	row1 := rows[1].([]any)[0].(map[string]any)
	if row0["callback_data"] != wantCB1 || row0["text"] != "1. 立即部署" ||
		row1["callback_data"] != wantCB2 || row1["text"] != "2. 先跳过" {
		t.Fatalf("unexpected inline_keyboard buttons: row0=%+v row1=%+v", row0, row1)
	}

	// 2. Poll callback_query updates:
	//    - Update 1: unauthorized chat_id (999999) -> rejected, must NOT pick option!
	//    - Update 2: authorized chat_id (123456) tapping option 1 -> answers callback, picks option, activates approval token, clears buttons!
	//    - Update 3: duplicate tap with same callback_query ID -> deduped!
	//    - Update 4: second tap with new callback_query ID on already-resolved entry -> rejected, no duplicate trigger!
	callbackUpdates = []telegramUpdate{
		{
			UpdateID: 501,
			CallbackQuery: &telegramCallbackQuery{
				ID:   "cb-unauth",
				From: &telegramUser{ID: 99, IsBot: false},
				Message: &telegramMessage{
					MessageID: 808,
					Chat:      telegramChat{ID: 999999, Type: "private"},
				},
				Data: wantCB1,
			},
		},
		{
			UpdateID: 502,
			CallbackQuery: &telegramCallbackQuery{
				ID:   "cb-valid-1",
				From: &telegramUser{ID: 42, IsBot: false},
				Message: &telegramMessage{
					MessageID: 808,
					Chat:      telegramChat{ID: 123456, Type: "private"},
				},
				Data: wantCB1,
			},
		},
		{
			UpdateID: 503,
			CallbackQuery: &telegramCallbackQuery{
				ID:   "cb-valid-1",
				From: &telegramUser{ID: 42, IsBot: false},
				Message: &telegramMessage{
					MessageID: 808,
					Chat:      telegramChat{ID: 123456, Type: "private"},
				},
				Data: wantCB1,
			},
		},
		{
			UpdateID: 504,
			CallbackQuery: &telegramCallbackQuery{
				ID:   "cb-repeat-2",
				From: &telegramUser{ID: 42, IsBot: false},
				Message: &telegramMessage{
					MessageID: 808,
					Chat:      telegramChat{ID: 123456, Type: "private"},
				},
				Data: wantCB2,
			},
		},
	}

	if err := tg.Run(runCtx, mgr.ConfigSnapshot(telegramKind), sink); err != nil {
		t.Fatalf("tg.Run callback poll: %v", err)
	}

	// Verify allowed_updates included both message and callback_query.
	mu.Lock()
	gotAU := append([]string(nil), allowedUpdates...)
	gotAnswers := append([]map[string]any(nil), answerCalls...)
	gotEdits := append([]map[string]any(nil), editMarkupCalls...)
	mu.Unlock()
	if len(gotAU) != 2 || gotAU[0] != "message" || gotAU[1] != "callback_query" {
		t.Fatalf("expected allowed_updates=[message callback_query], got %+v", gotAU)
	}
	if len(gotAnswers) != 4 {
		t.Fatalf("expected 4 answerCallbackQuery calls (unauth + valid + dup + resolved), got %d: %+v", len(gotAnswers), gotAnswers)
	}
	if txt, _ := gotAnswers[0]["text"].(string); !strings.Contains(txt, "无权限") {
		t.Fatalf("expected unauthorized callback answer, got %+v", gotAnswers[0])
	}
	if txt, _ := gotAnswers[1]["text"].(string); !strings.Contains(txt, "已选择：立即部署") {
		t.Fatalf("expected chosen option callback answer, got %+v", gotAnswers[1])
	}
	if len(gotEdits) < 1 {
		t.Fatalf("expected editMessageReplyMarkup to remove buttons after pick, got %d", len(gotEdits))
	}
	if int64(gotEdits[0]["message_id"].(float64)) != 808 || gotEdits[0]["chat_id"] != "123456" {
		t.Fatalf("unexpected editMessageReplyMarkup payload: %+v", gotEdits[0])
	}

	// Verify entry was picked ONCE as "立即部署", pending cleared, and approval token activated on the single pick trigger!
	sp.mu.Lock()
	picked := sp.findEntryLocked(replyEntry.ID)
	var pickTriggers []*Trigger
	for _, tr := range sp.st.Triggers {
		if tr != nil && tr.Source == "chat" && tr.Ref == replyEntry.ID {
			pickTriggers = append(pickTriggers, tr)
		}
	}
	pendingAfter := sp.pendingLocked(time.Now())
	sp.mu.Unlock()

	if picked == nil || picked.Pick == nil || picked.Pick.State != "picked" || picked.Pick.Text != "立即部署" {
		t.Fatalf("expected replyEntry picked='立即部署', got %+v", picked)
	}
	if len(pendingAfter) != 0 {
		t.Fatalf("expected pending cleared after button pick, got %+v", pendingAfter)
	}
	if len(pickTriggers) != 1 {
		t.Fatalf("expected exactly 1 pick trigger (no dup/unauth leaks), got %d: %+v", len(pickTriggers), pickTriggers)
	}
	if pickTriggers[0].ApprovalToken == "" {
		t.Fatalf("expected approval token activated on Telegram inline button pick, got empty token on %+v", pickTriggers[0])
	}
	if pickTriggers[0].Channel != telegramKind || !pickTriggers[0].Immediate {
		t.Fatalf("expected immediate telegram channel trigger, got %+v", pickTriggers[0])
	}
}

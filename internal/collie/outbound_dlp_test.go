package collie

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	larksdk "github.com/larksuite/oapi-sdk-go/v3"
)

func TestDetectOutboundSecretLeakPatternsAndFalsePositives(t *testing.T) {
	t.Parallel()

	sec, err := openSecretStore(t.TempDir())
	if err != nil {
		t.Fatalf("openSecretStore: %v", err)
	}
	const (
		regSecret   = "feishu_app_secret_val_9876543210"
		masterTok   = "collie_master_token_abcdef123456"
		nonSecAppID = "cli_a1b2c3d4e5f67890"
	)
	if err := sec.Update("feishu", map[string]string{
		"app_id":     nonSecAppID,
		"app_secret": regSecret,
	}); err != nil {
		t.Fatalf("sec.Update: %v", err)
	}

	mustBlock := []struct {
		name string
		text string
	}{
		{"registered secret", "here is app_secret: " + regSecret},
		{"hub master token", "use token " + masterTok + " to login"},
		{"RSA PEM private key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA"},
		{"OPENSSH private key", "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjE="},
		{"PGP private key block", "-----BEGIN PGP PRIVATE KEY BLOCK-----\nlQOYBG123456"},
		{"peer clp token", "peer token clp_0123456789abcdef0123456789abcdef01234567"},
		{"GitHub ghp token", "export GH_TOKEN=ghp" + "_ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890"},
		{"GitHub fine-grained PAT", "github_pat" + "_11AAABBBCCC222333444555_abcdefGHIJKL"},
		{"GitLab PAT", "glpat" + "-AbCdEfGhIjKlMnOpQrSt1234"},
		{"Telegram bot token", "bot=123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghi"},
		{"Telegram official bot URL", "https://api.telegram.org/bot123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghi/sendMessage"},
		{"Telegram token ending with hyphen", "123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefgh-"},
		{"Telegram URL token ending with hyphen", "https://api.telegram.org/bot123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefgh-/getMe"},
		{"OpenAI sk key", "OPENAI_API_KEY=sk-proj" + "-abc123DEF456ghi789JKL012"},
		{"AWS access key", "aws_access_key_id=AKIA" + "IOSFODNN7REALKEY"},
		{"Slack bot token", "xoxb" + "-123456789012-1234567890123-AbCdEfGhIjKlMnOp"},
		{"Google API key", "key=AIza" + "SyDaGmWKa4JsXZ-HjGw7ISLn_3namBGewQe"},
		{"Google API key ending with hyphen", "key=AIza" + "SyDaGmWKa4JsXZ-HjGw7ISLn_3namBGewQ-"},
		{"Google API key ending with hyphen in URL", "https://maps.googleapis.com/maps/api/js?key=AIza" + "SyDaGmWKa4JsXZ-HjGw7ISLn_3namBGewQ-&v=3"},
		{"Authorization Bearer", "Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.payload"},
		{"JSON Authorization Bearer", `{"Authorization": "Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.payload99"}`},
		{"Single-quoted Authorization Bearer", `{'Authorization': 'Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.payload99'}`},
		{"URL userinfo short pass", "curl https://user:pass@host/api"},
		{"URL userinfo proxy creds", "https://alice:s3cr3tPass@proxy.example.com:8443/v1"},
		{"Postgres URL creds", "postgres://dbadmin:p4ssw0rd!@db.local:5432/collie"},
		{"URL query api_key", "https://api.example.com/v1/items?api_key=live_9f8e7d6c5b4a3210"},
		{"URL query token", "https://api.example.com/hook?foo=1&token=tok_real_secret_value_8899"},
		{"URL query token wrapped in backticks", "check `https://api.example.com/v1?token=RealSecret123456` now"},
		{"URL query api_key wrapped in angle brackets", "see <https://api.example.com/v1?api_key=RealApiKey987654>"},
		{"URL query token followed by comma", "url https://api.example.com/v1?token=RealSecret123456, done"},
		{"URL query token followed by period", "url https://api.example.com/v1?token=RealSecret123456."},
		{"URL query access_token followed by CJK comma", "链接 https://api.example.com/v1?access_token=RealAccessTok9999，请查收"},
		{"URL query token inside JSON string", `{"url":"https://api.example.com/v1?token=RealSecret123456"}`},
		{"Adjacent placeholder then real sk key", "sk-xxxxxxxxxxxxxxxxxxxxxxxxxxxx sk-proj" + "-abc123DEF456ghi789JKL012"},
	}
	for _, tc := range mustBlock {
		label, leaked := detectOutboundSecretLeak(tc.text, sec, masterTok)
		if !leaked || label == "" {
			t.Errorf("%s: expected leak detection, got label=%q leaked=%v", tc.name, label, leaked)
		}
	}

	mustAllow := []struct {
		name string
		text string
	}{
		{"empty text", "   \n\t  "},
		{"normal prose", "构建已通过，PR #42 可以合并，耗时 12 秒。"},
		{"non-secret app_id", "Feishu App ID is " + nonSecAppID},
		{"UUID", "request_id=550e8400-e29b-41d4-a716-446655440000"},
		{"git commit sha", "commit 2912fbc1b2a1e8c703f1b78b1480e46e961f9678 merged cleanly"},
		{"short sk prefix", "region=sk-us-west-2 env=staging"},
		{"short bearer", "Authorization: Bearer short123"},
		{"placeholder sk repeated x", "example: sk-xxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
		{"placeholder ghp repeated 0", "example: ghp" + "_000000000000000000000000000000"},
		{"placeholder bearer repeated x", "Authorization: Bearer xxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
		{"placeholder angle brackets", "Authorization: Bearer <your-access-token-here>"},
		{"placeholder URL userinfo password", "https://user:password@proxy.example.com/docs"},
		{"placeholder URL userinfo redacted stars", "https://user:****@proxy.example.com/docs"},
		{"placeholder URL userinfo angle brackets", "https://alice:<password>@example.com"},
		{"placeholder URL query your_token", "https://api.example.com/v1?token=your_token_here"},
		{"placeholder URL query your_token in backticks", "use `https://api.example.com/v1?token=your_token_here`"},
		{"placeholder URL query your_token with period", "see https://api.example.com/v1?token=your_token_here."},
		{"placeholder URL query your_api_key", "https://api.example.com/v1?api_key=your_api_key_here"},
		{"placeholder URL query your_api_key in angle brackets", "see <https://api.example.com/v1?api_key=your_api_key_here>"},
		{"placeholder URL query repeated x", "https://api.example.com/v1?token=xxxxxxxxxxxx"},
		{"PGP public key block", "-----BEGIN PGP PUBLIC KEY BLOCK-----\nmQENBF..."},
		{"local hook key query param", "http://127.0.0.1:7788/hooks/ci?key=0123456789abcdef0123456789abcdef"},
		{"normal URL", "https://github.com/lihuanyu0w0/collie/pull/123"},
		{"file path", "/var/log/collie/worker-2026-12-31.log"},
	}
	for _, tc := range mustAllow {
		label, leaked := detectOutboundSecretLeak(tc.text, sec, masterTok)
		if leaked {
			t.Errorf("%s: unexpected false positive label=%q for %q", tc.name, label, tc.text)
		}
	}
}

type dlpStubOutboundAdapter struct {
	kind    string
	mu      sync.Mutex
	replies []*Entry
	notices [][]notice
}

func (a *dlpStubOutboundAdapter) Kind() string { return a.kind }
func (a *dlpStubOutboundAdapter) Run(ctx context.Context, _ IntegrationConfig, _ EventSink) error {
	<-ctx.Done()
	return nil
}
func (a *dlpStubOutboundAdapter) Health() IntegrationHealth {
	return IntegrationHealth{State: HealthConnected}
}
func (a *dlpStubOutboundAdapter) Test(_ context.Context, _ IntegrationConfig) TestResult {
	return TestResult{OK: true}
}
func (a *dlpStubOutboundAdapter) SendReply(_ context.Context, e *Entry, _ string) (OutboundReceipt, error) {
	a.mu.Lock()
	a.replies = append(a.replies, e)
	a.mu.Unlock()
	return OutboundReceipt{Kind: a.kind, ChatID: "chat-1", ExternalID: "ext-" + e.ID}, nil
}
func (a *dlpStubOutboundAdapter) SyncResolved(_ context.Context, _ OutboundReceipt, _ string) error {
	return nil
}
func (a *dlpStubOutboundAdapter) CanSendNotices() bool { return true }
func (a *dlpStubOutboundAdapter) SendNotices(_ context.Context, ns []notice, _ string) error {
	a.mu.Lock()
	a.notices = append(a.notices, append([]notice(nil), ns...))
	a.mu.Unlock()
	return nil
}

type dlpStubForgeProvider struct {
	mu       sync.Mutex
	comments []string
}

func (p *dlpStubForgeProvider) Name() string { return "dlpforge" }
func (p *dlpStubForgeProvider) Probe(_ context.Context, _ ForgeConfig) (ForgeIdentity, error) {
	return ForgeIdentity{User: "tester"}, nil
}
func (p *dlpStubForgeProvider) Poll(_ context.Context, _ ForgeConfig, cur ForgeCursor) ([]ForgeItem, ForgeCursor, time.Duration, error) {
	return nil, cur, time.Minute, nil
}
func (p *dlpStubForgeProvider) Sample(_ context.Context, _ ForgeConfig, _ int) ([]ForgeItem, error) {
	return nil, nil
}
func (p *dlpStubForgeProvider) PostComment(_ context.Context, _ ForgeConfig, target ForgeCommentTarget, body string) (ForgeCommentResult, error) {
	p.mu.Lock()
	p.comments = append(p.comments, body)
	p.mu.Unlock()
	return ForgeCommentResult{Provider: "dlpforge", Repo: target.Repo, Number: target.Number, CommentID: "c-1"}, nil
}

func TestOutboundDLPBusAllChannelsAndAuditRedaction(t *testing.T) {
	// Mutates package-level outboundDLPLogFn seam; do not run parallel.
	var logMu sync.Mutex
	var auditLogs []string
	origLogFn := outboundDLPLogFn
	outboundDLPLogFn = func(format string, args ...any) {
		logMu.Lock()
		auditLogs = append(auditLogs, fmt.Sprintf(format, args...))
		logMu.Unlock()
	}
	t.Cleanup(func() { outboundDLPLogFn = origLogFn })

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec, err := openSecretStore(dir)
	if err != nil {
		t.Fatalf("openSecretStore: %v", err)
	}

	const (
		leakedPAT    = "ghp" + "_RealLeakedTokenABCDEF0123456789xyz"
		leakedSecret = "stored_super_secret_value_889900"
		leakedMaster = "hub_master_token_secret_11223344"
	)
	if err := sec.Update("custom", map[string]string{"api_secret": leakedSecret}); err != nil {
		t.Fatalf("sec.Update: %v", err)
	}

	st := &State{Threads: map[string]*Thread{}, Workers: map[string]*Worker{}, Dismissed: map[string]bool{}}
	sp := &Super{
		db:      db,
		st:      st,
		secrets: sec,
		s:       &Server{token: leakedMaster},
		subs:    map[chan struct{}]bool{},
	}
	mgr := newIntegrationManager(sp, db, sec)
	sp.integrations = mgr

	stub := &dlpStubOutboundAdapter{kind: "stubchat"}
	mgr.Register(stub)
	mgr.mu.Lock()
	mgr.records["stubchat"] = IntegrationRecord{Kind: "stubchat", Enabled: true}
	mgr.mu.Unlock()

	ctx := context.Background()

	// 1. IntegrationManager.SendReply: leaks blocked, safe entry delivered.
	receipts := mgr.SendReply(ctx, &Entry{ID: "e_leak_1", Role: "collie", Text: "token=" + leakedPAT}, "")
	if len(receipts) != 0 {
		t.Fatalf("SendReply leaked PAT: receipts=%+v", receipts)
	}
	receipts = mgr.SendReply(ctx, &Entry{ID: "e_leak_2", Role: "collie", Text: "secret=" + leakedSecret}, "")
	if len(receipts) != 0 {
		t.Fatalf("SendReply leaked SecretStore value: receipts=%+v", receipts)
	}
	receipts = mgr.SendReply(ctx, &Entry{ID: "e_leak_3", Role: "collie", Text: "master=" + leakedMaster}, "")
	if len(receipts) != 0 {
		t.Fatalf("SendReply leaked masterToken: receipts=%+v", receipts)
	}
	receipts = mgr.SendReply(ctx, &Entry{ID: "e_safe_1", Role: "collie", Text: "构建成功，耗时 3s"}, "")
	if len(receipts) != 1 || len(stub.replies) != 1 || stub.replies[0].ID != "e_safe_1" {
		t.Fatalf("SendReply safe entry failed: receipts=%+v replies=%+v", receipts, stub.replies)
	}

	// 2. IntegrationManager.SendNotices: mixed batch drops secret notice, keeps safe notice.
	mgr.SendNotices(ctx, []notice{
		{entryID: "e_n_leak", text: "Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.payload99"},
		{entryID: "e_n_safe", text: "例行巡检通过"},
	}, "")
	if len(stub.notices) != 1 || len(stub.notices[0]) != 1 || stub.notices[0][0].entryID != "e_n_safe" {
		t.Fatalf("SendNotices mixed batch = %+v, want only e_n_safe", stub.notices)
	}
	// All-secret batch -> adapter not called at all.
	mgr.SendNotices(ctx, []notice{{entryID: "e_n_leak2", text: "-----BEGIN RSA PRIVATE KEY-----\nMIIE"}}, "")
	if len(stub.notices) != 1 {
		t.Fatalf("SendNotices all-secret batch should not invoke adapter, got %d calls", len(stub.notices))
	}

	// 3. GitForgeAdapter.PostComment: blocks secret, allows safe comment.
	forgeProv := &dlpStubForgeProvider{}
	ga := newGitForgeAdapter(sp, mgr, forgeProv)
	mgr.Register(ga)
	mgr.mu.Lock()
	mgr.records[ga.Kind()] = IntegrationRecord{Kind: ga.Kind(), Enabled: true, Config: []byte(`{"configured":true}`)}
	mgr.mu.Unlock()
	if _, err := ga.PostComment(ctx, ForgeCommentTarget{Repo: "owner/repo", Number: 7}, "leak "+leakedPAT); err == nil || !strings.Contains(err.Error(), "出站安全拦截") {
		t.Fatalf("PostComment should block secret leak, got err=%v", err)
	}
	if len(forgeProv.comments) != 0 {
		t.Fatalf("PostComment called provider despite secret leak")
	}
	if _, err := ga.PostComment(ctx, ForgeCommentTarget{Repo: "owner/repo", Number: 7}, "LGTM, all checks pass"); err != nil {
		t.Fatalf("PostComment safe comment failed: %v", err)
	}
	if len(forgeProv.comments) != 1 {
		t.Fatalf("PostComment safe comment count = %d, want 1", len(forgeProv.comments))
	}

	// 4. FeishuAdapter.ReplyFeedbackGroup: blocks secret BEFORE BeforeSend or HTTP call.
	var feishuHits int
	feishuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		feishuHits++
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"om_reply_1"}}`))
	}))
	t.Cleanup(feishuSrv.Close)
	fa := newFeishuAdapter(sp, mgr)
	fa.mu.Lock()
	fa.activeCfg = FeishuConfig{AppID: "cli_test", AllowOpenIDs: []string{"ou_owner"}, FeedbackChatIDs: []string{"oc_fb_1"}}
	fa.activeClient = larksdk.NewClient("cli_test", "sec", larksdk.WithOpenBaseUrl(feishuSrv.URL))
	fa.mu.Unlock()
	beforeSendCalled := false
	if _, err := fa.ReplyFeedbackGroup(ctx, "oc_fb_1", "om_user_1", "token="+leakedPAT, FeishuFeedbackReplyOptions{
		BeforeSend: func() error {
			beforeSendCalled = true
			return nil
		},
	}); err == nil || !strings.Contains(err.Error(), "出站安全拦截") {
		t.Fatalf("ReplyFeedbackGroup should block secret leak, got err=%v", err)
	}
	if beforeSendCalled || feishuHits != 0 {
		t.Fatalf("ReplyFeedbackGroup must block before BeforeSend/HTTP: beforeSend=%v hits=%d", beforeSendCalled, feishuHits)
	}

	// 5. larkSend & larkSendWithSecrets: blocks secret before spawning lark-cli.
	if err := larkSend([]notice{{entryID: "e_lark_1", text: "key=" + leakedPAT}}, ""); err == nil || !strings.Contains(err.Error(), "出站安全拦截") {
		t.Fatalf("larkSend should block pattern secret, got err=%v", err)
	}
	if err := larkSendWithSecrets([]notice{{entryID: "e_lark_2", text: "val=" + leakedSecret}}, "", sec, leakedMaster); err == nil || !strings.Contains(err.Error(), "出站安全拦截") {
		t.Fatalf("larkSendWithSecrets should block SecretStore value, got err=%v", err)
	}

	// 6. NotifyWebhook (sendWebhookNotices): drops secret notice and IM-targeted notice, delivers only safe unpinned notice.
	var webhookBodies []string
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		webhookBodies = append(webhookBodies, string(raw))
		w.WriteHeader(200)
	}))
	t.Cleanup(whSrv.Close)

	if err := sendWebhookNotices(ctx, whSrv.Client(), whSrv.URL, []notice{
		{entryID: "e_wh_leak", text: "AKIA" + "IOSFODNN7REALKEY"},
		{entryID: "e_wh_tg", text: "private telegram reply", targetChannel: telegramKind},
		{entryID: "e_wh_safe", text: "hub daily summary ok"},
	}, sec, leakedMaster); err != nil {
		t.Fatalf("sendWebhookNotices: %v", err)
	}
	if len(webhookBodies) != 1 {
		t.Fatalf("webhook requests = %d, want 1", len(webhookBodies))
	}
	if !strings.Contains(webhookBodies[0], "hub daily summary ok") ||
		strings.Contains(webhookBodies[0], "AKIA" + "IOSFODNN7REALKEY") ||
		strings.Contains(webhookBodies[0], "private telegram reply") {
		t.Fatalf("unexpected webhook payload: %s", webhookBodies[0])
	}
	// All-secret webhook batch makes zero HTTP calls.
	if err := sendWebhookNotices(ctx, whSrv.Client(), whSrv.URL, []notice{
		{entryID: "e_wh_leak2", text: "master=" + leakedMaster},
	}, sec, leakedMaster); err != nil {
		t.Fatalf("sendWebhookNotices all-secret: %v", err)
	}
	if len(webhookBodies) != 1 {
		t.Fatalf("all-secret webhook batch must not POST, got %d requests", len(webhookBodies))
	}

	// 7. Audit logs must be emitted and NEVER contain any plaintext secret.
	logMu.Lock()
	logsCopy := append([]string(nil), auditLogs...)
	logMu.Unlock()
	if len(logsCopy) < 8 {
		t.Fatalf("expected >= 8 audit log entries, got %d: %v", len(logsCopy), logsCopy)
	}
	joinedLogs := strings.Join(logsCopy, "\n")
	for _, secret := range []string{leakedPAT, leakedSecret, leakedMaster, "AKIA" + "IOSFODNN7REALKEY", "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9"} {
		if strings.Contains(joinedLogs, secret) {
			t.Fatalf("audit log leaked plaintext secret %q:\n%s", secret, joinedLogs)
		}
	}
}

func TestFeishuSyncResolvedDLPAndWebSummaryPreTruncation(t *testing.T) {
	// Mutates package-level outboundDLPLogFn seam; do not run parallel.
	var logMu sync.Mutex
	var auditLogs []string
	origLogFn := outboundDLPLogFn
	outboundDLPLogFn = func(format string, args ...any) {
		logMu.Lock()
		auditLogs = append(auditLogs, fmt.Sprintf(format, args...))
		logMu.Unlock()
	}
	t.Cleanup(func() { outboundDLPLogFn = origLogFn })

	var patchMu sync.Mutex
	var patchedBodies []string
	patchDone := make(chan struct{}, 4)
	feishuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "/open-apis/im/v1/messages/") {
			raw, _ := io.ReadAll(r.Body)
			patchMu.Lock()
			patchedBodies = append(patchedBodies, string(raw))
			patchMu.Unlock()
			select {
			case patchDone <- struct{}{}:
			default:
			}
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok"}`))
			return
		}
		if strings.Contains(r.URL.Path, "tenant_access_token") {
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"t_fake_token","expire":7200}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"msg":"ok"}`))
	}))
	t.Cleanup(feishuSrv.Close)

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec, err := openSecretStore(dir)
	if err != nil {
		t.Fatalf("openSecretStore: %v", err)
	}
	const (
		storedSec = "feishu_stored_secret_sync_998877"
		leakedPAT = "ghp" + "_RealTokenCrossingClipBoundary1234567890"
	)
	if err := sec.Update("custom", map[string]string{"token": storedSec}); err != nil {
		t.Fatalf("sec.Update: %v", err)
	}

	st := &State{
		Threads:   map[string]*Thread{mainThread: {ID: mainThread}},
		Workers:   map[string]*Worker{},
		Dismissed: map[string]bool{},
		Entries: []*Entry{
			{ID: "e_card_safe", Role: "collie", Thread: mainThread, Text: "请确认是否合并 PR #99", Options: []string{"合并", "暂缓"}},
			{ID: "e_card_leak_entry", Role: "collie", Thread: mainThread, Text: "原始条目意外含密钥 " + storedSec, Options: []string{"确认"}},
		},
	}
	sp := &Super{db: db, st: st, secrets: sec, s: &Server{token: "master_tok_sync_112233"}, subs: map[chan struct{}]bool{}}
	mgr := newIntegrationManager(sp, db, sec)
	sp.integrations = mgr
	fa := newFeishuAdapter(sp, mgr)
	fa.mu.Lock()
	fa.activeCfg = FeishuConfig{AppID: "cli_test", AllowOpenIDs: []string{"ou_owner"}}
	fa.activeClient = larksdk.NewClient("cli_test", "sec", larksdk.WithOpenBaseUrl(feishuSrv.URL))
	fa.mu.Unlock()
	mgr.Register(fa)
	mgr.mu.Lock()
	mgr.records[feishuKind] = IntegrationRecord{Kind: feishuKind, Enabled: true}
	mgr.mu.Unlock()

	for _, rec := range []IntegrationMessage{
		{EntryID: "e_card_safe", Kind: feishuKind, ChatID: "oc_owner", ExternalID: "om_card_safe", CreatedAt: time.Now().Unix()},
		{EntryID: "e_card_leak_entry", Kind: feishuKind, ChatID: "oc_owner", ExternalID: "om_card_leak_entry", CreatedAt: time.Now().Unix()},
	} {
		if err := saveIntegrationMessage(db, rec); err != nil {
			t.Fatalf("saveIntegrationMessage %s: %v", rec.EntryID, err)
		}
	}

	// 1. Direct FeishuAdapter.SyncResolved with secret in summary -> redacted before PATCH.
	if err := fa.SyncResolved(context.Background(), OutboundReceipt{Kind: feishuKind, ChatID: "oc_owner", ExternalID: "om_card_safe"}, "已在网页端回复：token="+leakedPAT); err != nil {
		t.Fatalf("fa.SyncResolved secret summary: %v", err)
	}

	// 2. Web reply crossing 40-rune clip boundary -> pre-truncation DLP catches full secret so partial prefix never leaks.
	rawWebReply := "这里是一段刚好三十个字符的前缀说明然后紧接着附带密钥 " + leakedPAT
	syncResolvedPendingCards(mgr, []PendingItem{{ID: "e_card_safe"}}, nil, nil, false, rawWebReply, nil)
	select {
	case <-patchDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for syncResolvedPendingCards PATCH")
	}
	// Drain first PATCH signal from direct call above if buffered.
	select {
	case <-patchDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for second PATCH")
	}

	// 3. Entry body itself contains registered secret -> SyncResolved drops entry body and sends safe notice card.
	if err := fa.SyncResolved(context.Background(), OutboundReceipt{Kind: feishuKind, ChatID: "oc_owner", ExternalID: "om_card_leak_entry"}, "已在网页端确认"); err != nil {
		t.Fatalf("fa.SyncResolved secret entry: %v", err)
	}

	patchMu.Lock()
	bodies := append([]string(nil), patchedBodies...)
	patchMu.Unlock()
	if len(bodies) < 3 {
		t.Fatalf("expected 3 PATCH requests, got %d", len(bodies))
	}
	for i, body := range bodies {
		for _, forbidden := range []string{leakedPAT, "ghp_RealToken", storedSec} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("PATCH #%d leaked %q to Feishu cloud:\n%s", i+1, forbidden, body)
			}
		}
	}
	if !strings.Contains(bodies[0], outboundDLPRedactedSummary) || !strings.Contains(bodies[1], outboundDLPRedactedSummary) {
		t.Fatalf("expected redacted summary in first two PATCH bodies: %v", bodies[:2])
	}

	logMu.Lock()
	joinedLogs := strings.Join(auditLogs, "\n")
	logMu.Unlock()
	if strings.Contains(joinedLogs, leakedPAT) || strings.Contains(joinedLogs, storedSec) {
		t.Fatalf("SyncResolved audit log leaked plaintext secret:\n%s", joinedLogs)
	}
}

func TestOutboundDLPBlockIsTerminalNoNotifyBufRequeue(t *testing.T) {
	// Mutates package-level outboundDLPLogFn seam; do not run parallel.
	var logMu sync.Mutex
	var auditCount int
	origLogFn := outboundDLPLogFn
	outboundDLPLogFn = func(format string, args ...any) {
		logMu.Lock()
		auditCount++
		logMu.Unlock()
	}
	t.Cleanup(func() { outboundDLPLogFn = origLogFn })

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec, err := openSecretStore(dir)
	if err != nil {
		t.Fatalf("openSecretStore: %v", err)
	}
	st := &State{
		Threads:   map[string]*Thread{mainThread: {ID: mainThread}},
		Workers:   map[string]*Worker{},
		Dismissed: map[string]bool{},
		Settings:  Settings{AlwaysNotify: true},
	}
	sp := &Super{
		db:      db,
		st:      st,
		secrets: sec,
		s:       &Server{token: "master_tok_norequeue_123456"},
		subs:    map[chan struct{}]bool{},
	}
	mgr := newIntegrationManager(sp, db, sec)
	sp.integrations = mgr
	stub := &dlpStubOutboundAdapter{kind: "stubchat"}
	mgr.Register(stub)
	mgr.mu.Lock()
	mgr.records["stubchat"] = IntegrationRecord{Kind: "stubchat", Enabled: true}
	mgr.mu.Unlock()

	leakEntry := &Entry{
		ID:   "e_dlp_term_1",
		Role: "collie",
		Text: "do not leak ghp" + "_RealLeakedTokenABCDEF0123456789xyz",
	}
	sp.mu.Lock()
	sp.notifyBuf = []notice{{entryID: leakEntry.ID, text: leakEntry.Text, instant: instantNoticeSending}}
	sp.notifyAt = time.Now().Add(-time.Minute)
	sp.mu.Unlock()

	// 1. Queued instant reply blocked by DLP must drop entry from notifyBuf and emit exactly 1 audit log.
	sp.sendInstantReply(leakEntry, "", true)
	sp.mu.Lock()
	bufLen := len(sp.notifyBuf)
	sp.mu.Unlock()
	if bufLen != 0 {
		t.Fatalf("notifyBuf still has %d entries after DLP terminal block, want 0", bufLen)
	}
	// Simulating the 20s outbox flush must NOT re-trigger DLP or deliver anything.
	sp.sendNotifications()
	if len(stub.replies) != 0 || len(stub.notices) != 0 {
		t.Fatalf("blocked entry leaked via replies=%d notices=%d", len(stub.replies), len(stub.notices))
	}
	logMu.Lock()
	gotCount := auditCount
	logMu.Unlock()
	if gotCount != 1 {
		t.Fatalf("expected exactly 1 DLP audit log (no retry spam), got %d", gotCount)
	}

	// 2. Unqueued (quiet-mode) instant reply blocked by DLP must NOT re-queue into notifyBuf either.
	leakEntry2 := &Entry{
		ID:   "e_dlp_term_2",
		Role: "collie",
		Text: "quiet leak AKIA" + "IOSFODNN7REALKEY",
	}
	sp.sendInstantReply(leakEntry2, "", false)
	sp.mu.Lock()
	bufLen2 := len(sp.notifyBuf)
	sp.mu.Unlock()
	if bufLen2 != 0 {
		t.Fatalf("quiet-mode DLP block re-queued into notifyBuf (%d entries), want 0", bufLen2)
	}
}

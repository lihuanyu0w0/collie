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
		{"peer clp token", "peer token clp_0123456789abcdef0123456789abcdef01234567"},
		{"GitHub ghp token", "export GH_TOKEN=ghp" + "_ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890"},
		{"GitHub fine-grained PAT", "github_pat" + "_11AAABBBCCC222333444555_abcdefGHIJKL"},
		{"GitLab PAT", "glpat" + "-AbCdEfGhIjKlMnOpQrSt1234"},
		{"Telegram bot token", "bot=123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghi"},
		{"OpenAI sk key", "OPENAI_API_KEY=sk-proj" + "-abc123DEF456ghi789JKL012"},
		{"AWS access key", "aws_access_key_id=AKIA" + "IOSFODNN7REALKEY"},
		{"Slack bot token", "xoxb" + "-123456789012-1234567890123-AbCdEfGhIjKlMnOp"},
		{"Google API key", "key=AIza" + "SyDaGmWKa4JsXZ-HjGw7ISLn_3namBGewQe"},
		{"Authorization Bearer", "Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.payload"},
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

package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIMCloudRelayNoticeRenderedAndSynced(t *testing.T) {
	t.Parallel()

	intJSBytes, err := os.ReadFile(filepath.Join("js", "07b-integrations.js"))
	if err != nil {
		t.Fatalf("read web/js/07b-integrations.js: %v", err)
	}
	cssBytes, err := os.ReadFile(filepath.Join("css", "04-integrations-peers.css"))
	if err != nil {
		t.Fatalf("read web/css/04-integrations-peers.css: %v", err)
	}
	i18nBytes, err := os.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	demoPanelsBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app-panels.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app-panels.js: %v", err)
	}
	demoCSSBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}

	intJS := string(intJSBytes)
	cssSrc := string(cssBytes)
	i18nJS := string(i18nBytes)
	demoPanels := string(demoPanelsBytes)
	demoCSS := string(demoCSSBytes)

	// 1. Neutral token-based styling (no danger/alert tokens).
	if !strings.Contains(cssSrc, ".int-cloud-note {") || !strings.Contains(demoCSS, ".int-cloud-note {") {
		t.Fatalf("missing .int-cloud-note in web/css/04-integrations-peers.css or docs/demo/app.css")
	}
	noteStart := strings.Index(cssSrc, ".int-cloud-note {")
	noteEnd := strings.Index(cssSrc[noteStart:], "\n\n")
	noteBlock := cssSrc[noteStart:]
	if noteEnd > 0 {
		noteBlock = cssSrc[noteStart : noteStart+noteEnd]
	}
	if strings.Contains(noteBlock, "--danger") || strings.Contains(noteBlock, "--warn") {
		t.Fatalf(".int-cloud-note must stay neutral (no danger/warn tokens): %s", noteBlock)
	}

	// 2. Helper and all 3 built-in cloud IM modals render the notice and stay synced with docs/demo.
	for _, needle := range []string{
		`renderCloudRelayNoticeHTML("feishu", { configured: false`,
		`renderCloudRelayNoticeHTML("feishu", { configured: true`,
		`renderCloudRelayNoticeHTML("telegram", { configured: isConfigured })`,
		`renderCloudRelayNoticeHTML("wechat", { configured: isBound })`,
	} {
		if !strings.Contains(intJS, needle) {
			t.Errorf("web/js/07b-integrations.js missing %q", needle)
		}
		if !strings.Contains(demoPanels, needle) {
			t.Errorf("docs/demo/app-panels.js out of sync: missing %q", needle)
		}
	}

	// 3. Official domains and non-E2E cloud relay facts present in both zh & en i18n.
	for _, k := range []string{
		"int.cloudRelayAria",
		"int.cloudRelayNoteHtml",
		"int.cloudDomainsFeishu",
		"int.cloudDomainsFeishuCn",
		"int.cloudDomainsFeishuIntl",
		"int.cloudDomainsTelegram",
		"int.cloudDomainsWechat",
	} {
		if n := strings.Count(i18nJS, `"`+k+`":`); n != 2 {
			t.Errorf("i18n key %q count = %d, want 2 (zh + en)", k, n)
		}
	}
	for _, dom := range []string{"open.feishu.cn", "open.larksuite.com", "api.telegram.org", "ilinkai.weixin.qq.com"} {
		if !strings.Contains(i18nJS, dom) {
			t.Errorf("web/i18n.js missing official cloud domain %q", dom)
		}
	}
}

func TestIntegrationsPolicyFrontendConsumptionAndDemoSync(t *testing.T) {
	t.Parallel()

	intJSBytes, err := os.ReadFile(filepath.Join("js", "07b-integrations.js"))
	if err != nil {
		t.Fatalf("read web/js/07b-integrations.js: %v", err)
	}
	handlersJSBytes, err := os.ReadFile(filepath.Join("js", "10-inbox-timers-settings.js"))
	if err != nil {
		t.Fatalf("read web/js/10-inbox-timers-settings.js: %v", err)
	}
	cssBytes, err := os.ReadFile(filepath.Join("css", "04-integrations-peers.css"))
	if err != nil {
		t.Fatalf("read web/css/04-integrations-peers.css: %v", err)
	}
	i18nBytes, err := os.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	demoPanelsBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app-panels.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app-panels.js: %v", err)
	}
	demoCSSBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	demoI18nBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "i18n.js"))
	if err != nil {
		t.Fatalf("read docs/demo/i18n.js: %v", err)
	}

	intJS := string(intJSBytes)
	handlersJS := string(handlersJSBytes)
	cssSrc := string(cssBytes)
	i18nJS := string(i18nBytes)
	demoPanels := string(demoPanelsBytes)
	demoCSS := string(demoCSSBytes)

	if string(demoI18nBytes) != i18nJS {
		t.Fatalf("docs/demo/i18n.js is out of sync with web/i18n.js")
	}

	for _, needle := range []string{
		`const policy = r?.policy || {};`,
		`const localOnly = policy.local_only === true;`,
		`data-policy-banner=`,
		`webhookPolicyDisabled`,
		`larkPolicyDisabled`,
		`is-policy-disabled`,
		`int-local-hook-url`,
	} {
		if !strings.Contains(intJS, needle) {
			t.Errorf("web/js/07b-integrations.js missing %q", needle)
		}
		if !strings.Contains(demoPanels, needle) {
			t.Errorf("docs/demo/app-panels.js out of sync: missing %q", needle)
		}
	}

	if !strings.Contains(handlersJS, `t.getAttribute("aria-disabled") === "true"`) {
		t.Errorf("web/js/10-inbox-timers-settings.js missing disabled guard on policy-restricted buttons")
	}
	if !strings.Contains(demoPanels, `t.getAttribute("aria-disabled") === "true"`) {
		t.Errorf("docs/demo/app-panels.js missing disabled guard on policy-restricted buttons")
	}

	for _, sel := range []string{".int-policy-note", ".adv-block.is-policy-disabled", ".adv-policy-tag"} {
		if !strings.Contains(cssSrc, sel) || !strings.Contains(demoCSS, sel) {
			t.Errorf("missing %q in web/css/04-integrations-peers.css or docs/demo/app.css", sel)
		}
	}

	for _, k := range []string{
		"int.policyBannerAria",
		"int.policyLocalOnlyHtml",
		"int.policyDisabledHtml",
		"int.policyDisabledTag",
		"int.advPolicyDisabled",
		"fs.pairingWaitCodeHtml",
		"fs.pairCodeStartedToast",
	} {
		if n := strings.Count(i18nJS, `"`+k+`":`); n != 2 {
			t.Errorf("i18n key %q count = %d, want 2 (zh + en)", k, n)
		}
	}

	// Feishu one-time pairing code banner & CSS stay synced with docs/demo.
	for _, needle := range []string{
		`const pairCode = String(d.pairing?.code || "").trim();`,
		`fs.pairingWaitCodeHtml`,
		`class="int-pair-code"`,
		`data-copy="${esc(pairCode)}"`,
		`d.pairing = { active: true, remaining_sec: 120, code };`,
		`fs.pairCodeStartedToast`,
	} {
		if !strings.Contains(intJS, needle) {
			t.Errorf("web/js/07b-integrations.js missing %q", needle)
		}
		if !strings.Contains(demoPanels, needle) {
			t.Errorf("docs/demo/app-panels.js out of sync: missing %q", needle)
		}
	}
	for _, sel := range []string{".int-pair-code {", ".int-pair-acts {"} {
		if !strings.Contains(cssSrc, sel) || !strings.Contains(demoCSS, sel) {
			t.Errorf("missing %q in web/css/04-integrations-peers.css or docs/demo/app.css", sel)
		}
	}
}

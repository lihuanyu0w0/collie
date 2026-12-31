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

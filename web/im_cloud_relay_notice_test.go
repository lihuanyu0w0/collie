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

	// Feishu one-time pairing code banner & direct modal copy handler stay synced with docs/demo.
	for _, needle := range []string{
		`const pairCode = String(d.pairing?.code || "").trim();`,
		`fs.pairingWaitCodeHtml`,
		`class="int-pair-code"`,
		`id="fs-pair-copy"`,
		`$("#fs-pair-copy")?.addEventListener("click"`,
		`flashCopyButtonOk(btn, 1500)`,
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
	if strings.Contains(intJS, `data-copy="${esc(pairCode)}"`) || strings.Contains(demoPanels, `data-copy="${esc(pairCode)}"`) {
		t.Errorf("pairBanner copy button must use dedicated #fs-pair-copy listener, not data-copy")
	}
	for _, sel := range []string{".int-pair-code {", ".int-pair-acts {"} {
		if !strings.Contains(cssSrc, sel) || !strings.Contains(demoCSS, sel) {
			t.Errorf("missing %q in web/css/04-integrations-peers.css or docs/demo/app.css", sel)
		}
	}
}

func TestFeishuPairCopyButtonClickExecutesCopyHandler(t *testing.T) {
	t.Parallel()

	intJSBytes, err := os.ReadFile(filepath.Join("js", "07b-integrations.js"))
	if err != nil {
		t.Fatalf("read web/js/07b-integrations.js: %v", err)
	}
	demoPanelsBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app-panels.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app-panels.js: %v", err)
	}
	intJS := string(intJSBytes)
	demoPanels := string(demoPanelsBytes)

	startMarker := `$("#fs-pair-copy")?.addEventListener("click"`
	endMarker := `$("#fs-pair-cancel")?.addEventListener("click"`
	sIdx := strings.Index(intJS, startMarker)
	eIdx := strings.Index(intJS, endMarker)
	if sIdx < 0 || eIdx <= sIdx {
		t.Fatalf("could not locate #fs-pair-copy click handler block in web/js/07b-integrations.js")
	}
	handlerBlock := strings.TrimSpace(intJS[sIdx:eIdx])
	if !strings.Contains(demoPanels, handlerBlock) {
		t.Fatalf("docs/demo/app-panels.js is out of sync with #fs-pair-copy handler block")
	}

	script := `
const assert = require("node:assert/strict");
const handlerSrc = process.argv[1];
(async () => {
  const listeners = new Map();
  const btn = {
    id: "fs-pair-copy",
    addEventListener(ev, fn) { listeners.set(ev, fn); },
  };
  const $ = (sel) => (sel === "#fs-pair-copy" ? btn : null);
  const d = { pairing: { active: true, code: "AB34XY" } };
  const copied = [];
  const flashed = [];
  const toasts = [];
  let nextCopyOk = true;
  const copyText = async (txt) => { copied.push(txt); return nextCopyOk; };
  const flashCopyButtonOk = (el, ms) => { flashed.push({ el, ms }); };
  const toast = (msg, tone) => { toasts.push({ msg, tone: tone || "" }); };
  const tx = (_k, fallback) => fallback;

  const bind = new Function("$", "d", "copyText", "flashCopyButtonOk", "toast", "tx", handlerSrc);
  bind($, d, copyText, flashCopyButtonOk, toast, tx);

  const clickFn = listeners.get("click");
  assert.equal(typeof clickFn, "function", "#fs-pair-copy click listener must be registered");

  // 1. Success path: copies code, flashes button, shows copied toast.
  await clickFn({ currentTarget: btn });
  assert.deepEqual(copied, ["AB34XY"]);
  assert.equal(flashed.length, 1);
  assert.equal(flashed[0].el, btn);
  assert.equal(flashed[0].ms, 1500);
  assert.deepEqual(toasts, [{ msg: "已复制", tone: "" }]);

  // 2. Failure path: does not flash button, shows failure toast with attn tone.
  nextCopyOk = false;
  await clickFn({ currentTarget: btn });
  assert.deepEqual(copied, ["AB34XY", "AB34XY"]);
  assert.equal(flashed.length, 1);
  assert.deepEqual(toasts, [
    { msg: "已复制", tone: "" },
    { msg: "复制失败", tone: "attn" },
  ]);
})().catch((err) => { console.error(err); process.exit(1); });
`
	if out, err := runNodeScript(t, ".", script, handlerBlock); err != nil {
		t.Fatalf("node #fs-pair-copy click test failed: %v\n%s", err, string(out))
	}
}

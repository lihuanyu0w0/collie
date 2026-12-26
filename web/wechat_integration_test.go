package web

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestWeChatIntegrationUIContractsAndI18nCompleteness(t *testing.T) {
	t.Parallel()

	js := string(AppPanelsJS())
	core := string(AppJS())
	rawI18n, err := os.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read i18n.js: %v", err)
	}
	i18n := string(rawI18n)

	// 1. Core icon, modal hooks, and default sync_hub_messages=false exist.
	if !strings.Contains(core, "wechat:") {
		t.Fatal("AppJS missing INT_ICONS wechat entry")
	}
	for _, want := range []string{
		"function renderWeChatIntModal(",
		"wx-bidir-sw",
		"wx-sync-hub-sw",
		"wx-ack-sw",
		"sync_hub_messages: cfg.sync_hub_messages === true",
		"sync_hub_messages: false",
		"/api/super/integrations/wechat/onboard",
		"/api/super/integrations/wechat/test",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("AppPanelsJS missing expected WeChat symbol/contract %q", want)
		}
	}

	// 2. No third-party OpenClaw references in JS or i18n.
	if strings.Contains(strings.ToLower(js), "openclaw") || strings.Contains(strings.ToLower(i18n), "openclaw") {
		t.Fatal("WeChat UI/i18n must not contain third-party OpenClaw references")
	}

	// 3. Every tx("wx.*") key referenced in 07b-integrations.js must exist in BOTH zh and en dictionaries.
	intJS := string(mustReadWeChatWebFile(t, "js/07b-integrations.js"))
	keyRe := regexp.MustCompile(`tx\(\s*"(wx\.[A-Za-z0-9_]+)"`)
	matches := keyRe.FindAllStringSubmatch(intJS, -1)
	if len(matches) == 0 {
		t.Fatal("no wx.* i18n keys found in js/07b-integrations.js")
	}
	seen := map[string]bool{"src.wechat": true}
	for _, m := range matches {
		seen[m[1]] = true
	}

	var argBuf strings.Builder
	argBuf.WriteByte('[')
	first := true
	for k := range seen {
		if !first {
			argBuf.WriteByte(',')
		}
		first = false
		argBuf.WriteByte('"')
		argBuf.WriteString(k)
		argBuf.WriteByte('"')
	}
	argBuf.WriteByte(']')

	script := `
const fs = require("fs");
const vm = require("vm");
const i18nSrc = fs.readFileSync("i18n.js", "utf8");
const ctx = { window: {}, globalThis: {}, localStorage: { getItem: () => null, setItem: () => {} }, navigator: { language: "en-US" } };
ctx.window = ctx;
ctx.globalThis = ctx;
vm.runInNewContext(i18nSrc, ctx);
const api = ctx.CollieI18n;
const keys = JSON.parse(process.argv[1]);
const missingZh = keys.filter((k) => !Object.prototype.hasOwnProperty.call(api.D.zh, k));
const missingEn = keys.filter((k) => !Object.prototype.hasOwnProperty.call(api.D.en, k));
if (missingZh.length || missingEn.length) {
  throw new Error("missing keys zh=" + JSON.stringify(missingZh) + " en=" + JSON.stringify(missingEn));
}
if (api.localizeIntegrationField("微信 ClawBot", "en") !== "WeChat ClawBot") {
  throw new Error("WeChat meta localization failed");
}
if (api.localizeIntegrationField("双向对话就绪 · 24h 会话窗口剩余约 18 小时", "en") !== "Two-way chat ready · ~18h left in 24h window") {
  throw new Error("WeChat dynamic detail localization failed: " + api.localizeIntegrationField("双向对话就绪 · 24h 会话窗口剩余约 18 小时", "en"));
}
process.stdout.write("OK");
`
	out, err := runNodeScriptOutput(t, "", script, argBuf.String())
	if err != nil || string(out) != "OK" {
		t.Fatalf("node verification failed: out=%q err=%v", string(out), err)
	}

	// 4. Verify docs/demo/i18n.js stays byte-identical to web/i18n.js.
	if demoI18n, err := os.ReadFile("../docs/demo/i18n.js"); err != nil {
		t.Fatalf("read ../docs/demo/i18n.js: %v", err)
	} else if !bytes.Equal(demoI18n, rawI18n) {
		t.Fatal("docs/demo/i18n.js is out of sync with web/i18n.js")
	}
}

func mustReadWeChatWebFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := FS.ReadFile(name)
	if err != nil {
		t.Fatalf("FS.ReadFile(%q): %v", name, err)
	}
	return b
}

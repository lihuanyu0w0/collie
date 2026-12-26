package web

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestTelegramIntegrationUIContractsAndI18nCompleteness(t *testing.T) {
	t.Parallel()

	js := string(AppPanelsJS())
	core := string(AppJS())
	i18nBytes := mustReadWebFile(t, "i18n.js")
	i18n := string(i18nBytes)

	// 1. Core icon and modal hooks exist.
	if !strings.Contains(core, "telegram:") {
		t.Fatal("AppJS missing INT_ICONS telegram entry")
	}
	for _, want := range []string{
		"function renderTelegramIntModal(",
		"function splitProxyForSave(",
		"function parseAllowedUserIDsInput(",
		"tg-bot-token",
		"tg-chat-id",
		"tg-allowed-users",
		"tg-thread-id",
		"tg-proxy-url",
		"tg-bidir-sw",
		"tg-sync-hub-sw",
		"tg-silent-sw",
		"tg-preview-sw",
		"sync_hub_messages: cfg.sync_hub_messages === true",
		"sync_hub_messages: false",
		"/api/super/integrations/telegram/test",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("AppPanelsJS missing expected Telegram symbol/contract %q", want)
		}
	}

	// 2. Every tx("tg.*") key referenced in 07b-integrations.js must exist in BOTH zh and en dictionaries.
	intJS := string(mustReadWebFile(t, "js/07b-integrations.js"))
	keyRe := regexp.MustCompile(`tx\(\s*"(tg\.[A-Za-z0-9_]+)"`)
	matches := keyRe.FindAllStringSubmatch(intJS, -1)
	if len(matches) == 0 {
		t.Fatal("no tg.* i18n keys found in js/07b-integrations.js")
	}
	seen := map[string]bool{}
	for _, m := range matches {
		seen[m[1]] = true
	}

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
// Verify English localization of dynamic Telegram health detail & meta.
if (api.localizeIntegrationField("Telegram 机器人", "en") !== "Telegram Bot") {
  throw new Error("meta name localization failed");
}
if (api.localizeIntegrationField("已连通 @collie_demo_bot · 双向对话就绪", "en") !== "Connected @collie_demo_bot · Two-way chat ready") {
  throw new Error("dynamic health detail localization failed: " + api.localizeIntegrationField("已连通 @collie_demo_bot · 双向对话就绪", "en"));
}

// Verify splitProxyForSave & parseAllowedUserIDsInput helpers.
const src = fs.readFileSync("js/07b-integrations.js", "utf8");
const mProxy = src.match(/function splitProxyForSave\([\s\S]*?\n  \}/);
const mAllow = src.match(/function parseAllowedUserIDsInput\([\s\S]*?\n  \}/);
if (!mProxy || !mAllow) throw new Error("helper functions not found");
const helpers = new Function(mProxy[0] + "\n" + mAllow[0] + "; return { splitProxyForSave, parseAllowedUserIDsInput };")();

const p = helpers.splitProxyForSave("socks5://alice:s3cr3t@127.0.0.1:1080");
if (p.configProxy !== "socks5://127.0.0.1:1080" || p.secretProxy !== "socks5://alice:s3cr3t@127.0.0.1:1080") {
  throw new Error("splitProxyForSave mismatch: " + JSON.stringify(p));
}
const aOk = helpers.parseAllowedUserIDsInput("12345, 67890, 12345");
if (aOk.invalid || aOk.ids.length !== 2 || aOk.ids[0] !== 12345 || aOk.ids[1] !== 67890) {
  throw new Error("parseAllowedUserIDsInput valid failed: " + JSON.stringify(aOk));
}
const aBad = helpers.parseAllowedUserIDsInput("12345, -100");
if (!aBad.invalid) {
  throw new Error("parseAllowedUserIDsInput should reject negative IDs");
}
process.stdout.write("OK");
`
	var keyList []string
	for k := range seen {
		keyList = append(keyList, k)
	}
	var argBuf strings.Builder
	argBuf.WriteByte('[')
	for i, k := range keyList {
		if i > 0 {
			argBuf.WriteByte(',')
		}
		argBuf.WriteByte('"')
		argBuf.WriteString(k)
		argBuf.WriteByte('"')
	}
	argBuf.WriteByte(']')

	out, err := runNodeScriptOutput(t, "", script, argBuf.String())
	if err != nil || string(out) != "OK" {
		t.Fatalf("node verification failed: out=%q err=%v", string(out), err)
	}

	// 3. Verify docs/demo/i18n.js stays byte-identical to web/i18n.js.
	rawI18n, err := os.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read i18n.js: %v", err)
	}
	if demoI18n, err := os.ReadFile("../docs/demo/i18n.js"); err != nil {
		t.Fatalf("read ../docs/demo/i18n.js: %v", err)
	} else if !bytes.Equal(demoI18n, rawI18n) {
		t.Fatal("docs/demo/i18n.js is out of sync with web/i18n.js")
	}
	_ = i18n
}

func mustReadWebFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := FS.ReadFile(name)
	if err != nil {
		t.Fatalf("FS.ReadFile(%q): %v", name, err)
	}
	return b
}

package web

import (
	"strings"
	"testing"
)

func TestTelegramAndWeChatIntegrationsUIContracts(t *testing.T) {
	t.Parallel()

	js := string(AppPanelsJS())
	core := string(AppJS())
	i18n := string(mustReadWebFile(t, "i18n.js"))

	// 1. Icons and modal entry points exist in the assembled bundles.
	for _, want := range []string{"telegram:", "wechat:"} {
		if !strings.Contains(core, want) {
			t.Fatalf("AppJS missing INT_ICONS entry %q", want)
		}
	}
	for _, want := range []string{
		"function renderTelegramIntModal(",
		"function renderWeChatIntModal(",
		"function splitProxyForSave(",
		"tg-bot-token",
		"tg-chat-id",
		"tg-thread-id",
		"tg-proxy-url",
		"tg-bidir-sw",
		"tg-sync-hub-sw",
		"tg-silent-sw",
		"tg-preview-sw",
		"wx-bidir-sw",
		"wx-sync-hub-sw",
		"wx-ack-sw",
		"sync_hub_messages",
		"/api/super/integrations/telegram/test",
		"/api/super/integrations/wechat/onboard",
		"/api/super/integrations/wechat/test",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("AppPanelsJS missing expected symbol/endpoint %q", want)
		}
	}
	for _, forbidden := range []string{
		"tg.policyHint",
		"wx.policyHint",
		"tg.proxyHelp",
		"tg.silentDesc",
		"tg.previewDesc",
		"0600 权限单独落盘",
		"界面与日志永不回显",
		"OpenClaw",
		"iLink 协议",
	} {
		if strings.Contains(js, forbidden) {
			t.Fatalf("AppPanelsJS should not contain trimmed verbose copy %q", forbidden)
		}
	}
	for _, want := range []string{
		`"Telegram 机器人"`,
		`"微信 ClawBot"`,
		`"src.wechat"`,
		`"从 <code>@BotFather</code> 获取"`,
		`"Get from <code>@BotFather</code>"`,
		`"先发 /start 可自动识别"`,
		`"Send /start first to auto-detect"`,
		`"在电报直接派活并回复"`,
		`"主程序消息同步到电报"`,
		`"关闭后仅回复电报发来的消息"`,
		`"Sync Hub messages to Telegram"`,
		`"When off, reply only to Telegram messages"`,
		`"绑定后发任意消息激活，24h 无互动重发续期"`,
		`"在微信直接派活并回复"`,
		`"主程序消息同步到微信"`,
		`"关闭后仅回复微信发来的消息"`,
		`"Sync Hub messages to WeChat"`,
		`"When off, reply only to WeChat messages"`,
		`"关闭双向对话时生效，激活/续期回简短确认"`,
	} {
		if !strings.Contains(i18n, want) {
			t.Fatalf("i18n.js missing expected localization entry %q", want)
		}
	}

	// 2. Verify splitProxyForSave behavior in Node so proxy credentials never land in SQLite config.
	script := `
const fs = require("fs");
const src = fs.readFileSync("js/07b-integrations.js", "utf8");
const m = src.match(/function splitProxyForSave\([\s\S]*?\n  \}/);
if (!m) throw new Error("splitProxyForSave not found");
const fn = new Function(m[0] + "; return splitProxyForSave;")();

const cases = [
  { in: "", cfg: "", sec: "" },
  { in: "http://127.0.0.1:7890", cfg: "http://127.0.0.1:7890", sec: "" },
  { in: "socks5://alice:s3cr3t@127.0.0.1:1080", cfg: "socks5://127.0.0.1:1080", sec: "socks5://alice:s3cr3t@127.0.0.1:1080" },
  { in: "http://user:pass@proxy.local:8080/", cfg: "http://proxy.local:8080", sec: "http://user:pass@proxy.local:8080/" },
];
for (const tc of cases) {
  const got = fn(tc.in);
  if (got.configProxy !== tc.cfg || got.secretProxy !== tc.sec) {
    throw new Error("mismatch for " + tc.in + ": " + JSON.stringify(got));
  }
}
process.stdout.write("OK");
`
	out, err := runNodeScriptOutput(t, "", script)
	if err != nil || string(out) != "OK" {
		t.Fatalf("splitProxyForSave node check failed: out=%q err=%v", string(out), err)
	}
}

func mustReadWebFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := FS.ReadFile(name)
	if err != nil {
		t.Fatalf("FS.ReadFile(%q): %v", name, err)
	}
	return b
}

package collie

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ---------------------------------------------------------------- Cursor collector

func (qm *quotaManager) collectCursor(ctx context.Context) AgentQuota {
	nowStr := qm.now().UTC().Format(time.RFC3339)
	spec := qm.resolveQuotaCommand("cursor")
	if spec.bin == "" {
		if spec.overridden {
			return AgentQuota{
				Kind: "cursor", Name: "Cursor", Status: "error", Source: "cli",
				UpdatedAt: nowStr, Note: fmt.Sprintf("找不到 Cursor 覆盖命令（%s）", spec.rawCommand),
			}
		}
		return AgentQuota{}
	}
	cctx, cancel := context.WithTimeout(ctx, quotaCursorTimeout)
	defer cancel()
	cmdArgs := make([]string, 0, len(spec.args)+1)
	cmdArgs = append(cmdArgs, spec.args...)
	cmdArgs = append(cmdArgs, "status")
	cmd := exec.CommandContext(cctx, spec.bin, cmdArgs...)
	if d := darwinSafeSubprocessDir(qm.home); d != "" {
		cmd.Dir = d
	}
	baseEnv := sanitizePluginBaseEnv(os.Environ())
	if len(spec.env) > 0 {
		baseEnv = mergePluginEnv(baseEnv, spec.env)
	}
	cmd.Env = append(cursorEnv(baseEnv), "NO_COLOR=1")
	cmd.WaitDelay = 500 * time.Millisecond
	out, err := cmd.CombinedOutput()
	return parseCursorStatusOutput(string(out), err == nil, nowStr)
}

func parseCursorStatusOutput(raw string, ok bool, updatedAt string) AgentQuota {
	clean := strings.ToLower(stripANSI(raw))
	plan := "CLI 已安装"
	switch {
	case strings.Contains(clean, "not logged in") || strings.Contains(clean, "logged out") || strings.Contains(clean, "please login"):
		plan = "未登录"
	case ok && (strings.Contains(clean, "logged in") || strings.Contains(clean, "authenticated") || strings.Contains(clean, "active")):
		plan = "CLI 已登录"
	}
	return AgentQuota{
		Kind:      "cursor",
		Name:      "Cursor",
		Plan:      plan,
		Status:    "external",
		Source:    "status",
		UpdatedAt: updatedAt,
		Note:      "CLI 未开放实时额度接口",
		LinkText:  "控制台 ↗",
		LinkURL:   quotaCursorConsoleURL,
	}
}

package collie

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
)

func parsePeerPair(args []string) (inviteCode, name, mode string, err error) {
	fs := newCLIFlagSet("peer pair", os.Stdout, os.Stderr, "")
	nameFlag := fs.String("name", "", "display name for this peer")
	modeFlag := fs.String("mode", "", "handling mode: advise | notify | propose")
	reordered := reorderFlagsFirst(args, map[string]bool{"name": true, "mode": true})
	if err := fs.Parse(reordered); err != nil {
		return "", "", "", err
	}
	if fs.NArg() != 1 {
		return "", "", "", fmt.Errorf("usage: collie peer pair <link-or-code> [--name \"...\"] [--mode advise|notify|propose]")
	}
	return strings.TrimSpace(fs.Arg(0)), strings.TrimSpace(*nameFlag), strings.TrimSpace(*modeFlag), nil
}

func parsePeerRevoke(args []string) (peerID string, block bool, err error) {
	fs := newCLIFlagSet("peer revoke", os.Stdout, os.Stderr, "")
	blockFlag := fs.Bool("block", false, "also add peer hub_id to blocklist")
	reordered := reorderFlagsFirst(args, map[string]bool{})
	if err := fs.Parse(reordered); err != nil {
		return "", false, err
	}
	if fs.NArg() != 1 {
		return "", false, fmt.Errorf("usage: collie peer revoke <peer_id> [--block]")
	}
	return strings.TrimSpace(fs.Arg(0)), *blockFlag, nil
}

func parsePeerConfig(args []string) (payload map[string]any, hasUpdate bool, err error) {
	fs := newCLIFlagSet("peer config", os.Stdout, os.Stderr, "usage: collie peer config [--enable|--disable] [--name \"...\"] [--mode advise|notify|propose] [--bio \"...\"]")
	enableFlag := fs.Bool("enable", false, "enable global Collie's Pals inbox")
	disableFlag := fs.Bool("disable", false, "pause global Collie's Pals inbox")
	nameFlag := fs.String("name", "", "display name shown on this hub's business card")
	modeFlag := fs.String("mode", "", "default inbound handling mode: advise | notify | propose")
	bioFlag := fs.String("bio", "", "one-line self intro on this hub's business card (max 80 runes; empty clears)")
	reordered := reorderFlagsFirst(args, map[string]bool{"name": true, "mode": true, "bio": true})
	if err := fs.Parse(reordered); err != nil {
		return nil, false, err
	}
	if fs.NArg() > 0 {
		return nil, false, fmt.Errorf("usage: collie peer config [--enable|--disable] [--name \"...\"] [--mode advise|notify|propose] [--bio \"...\"]")
	}
	seen := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { seen[f.Name] = true })
	if len(seen) == 0 {
		return nil, false, nil
	}
	if seen["enable"] && seen["disable"] {
		return nil, false, fmt.Errorf("--enable and --disable cannot be used together")
	}
	payload = map[string]any{}
	if seen["enable"] {
		payload["enabled"] = *enableFlag
	}
	if seen["disable"] {
		payload["enabled"] = !*disableFlag
	}
	if seen["name"] {
		n := strings.TrimSpace(*nameFlag)
		if n == "" {
			return nil, false, fmt.Errorf("--name must not be empty")
		}
		if r := []rune(n); len(r) > peerHubNameMaxRunes {
			return nil, false, fmt.Errorf("--name 最长 %d 个字符（当前 %d 个 rune），请缩短名片昵称后重试（网页名片输入框上限同为 %d）", peerHubNameMaxRunes, len(r), peerHubNameMaxRunes)
		}
		payload["hub_name"] = n
	}
	if seen["mode"] {
		raw := strings.TrimSpace(*modeFlag)
		if raw == "" {
			return nil, false, fmt.Errorf("invalid --mode %q (supported: advise, notify, propose)", *modeFlag)
		}
		norm, ok := normalizePeerMode(raw)
		if !ok {
			return nil, false, fmt.Errorf("invalid --mode %q (supported: advise, notify, propose)", *modeFlag)
		}
		payload["default_mode"] = norm
	}
	if seen["bio"] {
		bio := strings.TrimSpace(*bioFlag)
		if r := []rune(bio); len(r) > peerBioMaxRunes {
			return nil, false, fmt.Errorf("--bio 最长 %d 个字符（当前 %d 个 rune），请缩短一句话简介后重试（网页名片输入框上限同为 %d）", peerBioMaxRunes, len(r), peerBioMaxRunes)
		}
		// An empty --bio is an explicit clear; the server normalizes and persists "".
		payload["bio"] = bio
	}
	return payload, true, nil
}

// parsePeerNote parses `collie peer note <peer_id> "<note>"` — the local
// one-line remark for a pal. Like rename, the note is a positional argument so
// text beginning with "-" survives when quoted. An empty note clears the remark.
func parsePeerNote(args []string) (pid, note string, err error) {
	fs := newCLIFlagSet("peer note", os.Stdout, os.Stderr, "usage: collie peer note <peer_id> \"<note>\"")
	if err := fs.Parse(args); err != nil {
		return "", "", err
	}
	if fs.NArg() != 2 {
		return "", "", fmt.Errorf("usage: collie peer note <peer_id> \"<note>\"")
	}
	pid = strings.TrimSpace(fs.Arg(0))
	note = strings.TrimSpace(fs.Arg(1))
	if pid == "" {
		return "", "", fmt.Errorf("peer_id must not be empty")
	}
	if r := []rune(note); len(r) > peerNoteMaxRunes {
		return "", "", fmt.Errorf("备注最长 %d 个字符（当前 %d 个 rune），请缩短后重试（网页内联编辑上限同为 %d）", peerNoteMaxRunes, len(r), peerNoteMaxRunes)
	}
	return pid, note, nil
}

// parsePeerAddr parses `collie peer addr [--json] <peer_id> <url> [url...]` —
// replacing a pal's stored reachable base URLs (e.g. after the pal migrates
// their Hub to a new machine while keeping the same hub_id and tokens).
func parsePeerAddr(args []string) (pid string, addrs []string, asJSON bool, err error) {
	fs := newCLIFlagSet("peer addr", os.Stdout, os.Stderr, "usage: collie peer addr [--json] <peer_id> <url> [url...]")
	jsonFlag := fs.Bool("json", false, "output raw JSON response")
	reordered := reorderFlagsFirst(args, map[string]bool{})
	if err := fs.Parse(reordered); err != nil {
		return "", nil, false, err
	}
	if fs.NArg() < 2 {
		return "", nil, false, fmt.Errorf("usage: collie peer addr [--json] <peer_id> <url> [url...]")
	}
	pid = strings.TrimSpace(fs.Arg(0))
	if pid == "" {
		return "", nil, false, fmt.Errorf("peer_id must not be empty")
	}
	addrs, err = validatePeerAddrs(fs.Args()[1:])
	if err != nil {
		return "", nil, false, err
	}
	return pid, addrs, *jsonFlag, nil
}

func parsePeerToggle(cmd string, args []string) error {
	fs := newCLIFlagSet("peer "+cmd, os.Stdout, os.Stderr, fmt.Sprintf("usage: collie peer %s", cmd))
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: collie peer %s", cmd)
	}
	return nil
}

type peerConfigView struct {
	HubID        string       `json:"hub_id"`
	HubName      string       `json:"hub_name"`
	HubBio       string       `json:"hub_bio"`
	Enabled      bool         `json:"enabled"`
	DefaultMode  string       `json:"default_mode"`
	Addrs        []string     `json:"addrs"`
	BlockedCount int          `json:"blocked_count"`
	Summary      PeersSummary `json:"summary"`
}

func formatPeerConfig(v peerConfigView, updated bool) string {
	var sb strings.Builder
	if updated {
		sb.WriteString("Updated Collie's Pals config:\n")
	}
	hub := v.HubName
	if v.HubID != "" {
		if hub != "" {
			hub += " (" + v.HubID + ")"
		} else {
			hub = v.HubID
		}
	}
	state := "enabled"
	if !v.Enabled {
		state = "paused"
	}
	mode := orStr(v.DefaultMode, "advise")
	fmt.Fprintf(&sb, "Hub:          %s\n", hub)
	fmt.Fprintf(&sb, "Bio:          %s\n", orStr(v.HubBio, "(none)"))
	fmt.Fprintf(&sb, "Inbox:        %s\n", state)
	fmt.Fprintf(&sb, "Default mode: %s (%s)\n", mode, peerModeLabel(mode))
	if !updated {
		fmt.Fprintf(&sb, "Peers:        total=%d active=%d paused=%d pending_in=%d pending_out=%d blocked=%d\n",
			v.Summary.Total, v.Summary.Active, v.Summary.Paused,
			v.Summary.PendingIncoming, v.Summary.PendingOutgoing, v.BlockedCount)
		if len(v.Addrs) > 0 {
			fmt.Fprintf(&sb, "Addrs:        %s\n", strings.Join(v.Addrs, ", "))
		} else {
			sb.WriteString("Addrs:        (none)\n")
		}
	}
	return sb.String()
}

func formatPeerToggle(v peerConfigView) string {
	state := "enabled"
	if !v.Enabled {
		state = "paused"
	}
	mode := orStr(v.DefaultMode, "advise")
	if v.HubName != "" {
		return fmt.Sprintf("Collie's Pals inbox %s (hub: %s, default mode: %s).\n", state, v.HubName, mode)
	}
	return fmt.Sprintf("Collie's Pals inbox %s (default mode: %s).\n", state, mode)
}

func cliPeerList(args []string) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Println("usage: collie peer ls")
		return nil
	}
	if len(args) > 0 {
		return fmt.Errorf("usage: collie peer ls")
	}
	b, err := cliCall("GET", "/api/super/peers", nil)
	if err != nil {
		return err
	}
	var r struct {
		HubID   string     `json:"hub_id"`
		HubName string     `json:"hub_name"`
		Enabled bool       `json:"enabled"`
		Peers   []PeerView `json:"peers"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		os.Stdout.Write(b)
		return nil
	}
	state := "enabled"
	if !r.Enabled {
		state = "paused"
	}
	fmt.Printf("Hub: %s (%s) · inbox %s\n", r.HubName, r.HubID, state)
	if len(r.Peers) == 0 {
		fmt.Println("No paired peer hubs yet. Run `collie peer invite` or `collie peer pair <link-or-code>`.")
		return nil
	}
	for _, p := range r.Peers {
		addrCol := p.PrimaryAddr
		if addrCol == "" {
			addrCol = "-"
		}
		line := fmt.Sprintf("%-16s %-18s %-16s %-8s %-28s today=%d", p.ID, p.Name, p.Status, p.Mode, addrCol, p.TodayCount)
		if p.AutoApproveSend {
			line += "  auto_approve=on"
		}
		if p.OutboxPending > 0 {
			line += fmt.Sprintf("  queued=%d", p.OutboxPending)
		}
		if p.RevokedReason != "" {
			line += "  reason=" + p.RevokedReason
		}
		if p.LastError != "" && (p.Status == "auth_failed" || p.Status == "revoked_by_peer") {
			line += "  err=" + clip(oneLine(p.LastError), 80)
		}
		if p.Note != "" {
			line += "  note: " + p.Note
		}
		fmt.Println(line)
	}
	return nil
}

func cliPeerToggle(cmd string, args []string) error {
	if err := parsePeerToggle(cmd, args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	wantEnabled := cmd == "enable"
	b, err := cliCall("POST", "/api/super/peers/settings", map[string]any{"enabled": wantEnabled})
	if err != nil {
		return err
	}
	var r peerConfigView
	if err := json.Unmarshal(b, &r); err != nil {
		os.Stdout.Write(b)
		return nil
	}
	fmt.Print(formatPeerToggle(r))
	return nil
}

func cliPeerConfig(args []string) error {
	payload, hasUpdate, err := parsePeerConfig(args)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	var b []byte
	if hasUpdate {
		b, err = cliCall("POST", "/api/super/peers/settings", payload)
	} else {
		b, err = cliCall("GET", "/api/super/peers", nil)
	}
	if err != nil {
		return err
	}
	var r peerConfigView
	if err := json.Unmarshal(b, &r); err != nil {
		os.Stdout.Write(b)
		return nil
	}
	fmt.Print(formatPeerConfig(r, hasUpdate))
	return nil
}

func cliPeerInvite(args []string) error {
	fs := newCLIFlagSet("peer invite", os.Stdout, os.Stderr, "")
	mode := fs.String("mode", "", "default inbound handling mode: advise | notify | propose")
	reset := fs.Bool("reset", false, "rotate personal business card secret (invalidates old links/QRs)")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	reqBody := map[string]any{"reset": *reset}
	if *mode != "" {
		reqBody["mode"] = *mode
	}
	b, err := cliCall("POST", "/api/super/peers/invite", reqBody)
	if err != nil {
		return err
	}
	var r PeerInviteResult
	if err := json.Unmarshal(b, &r); err != nil {
		os.Stdout.Write(b)
		return nil
	}
	qrTarget := orStr(r.JoinURL, r.InviteCode)
	fmt.Printf("\n  Collie 名片（长期有效 · 需对方申请并经你通过后接通，默认模式：%s）：\n\n", peerModeLabel(r.Mode))
	printQR(os.Stdout, qrTarget)
	if r.JoinURL != "" {
		fmt.Printf("\n  分享链接：%s\n", r.JoinURL)
	}
	fmt.Printf("  原始邀请码：%s\n\n  地址：%s\n\n", r.InviteCode, strings.Join(r.Addrs, "  "))
	return nil
}

func cliPeerPair(args []string) error {
	inv, name, mode, err := parsePeerPair(args)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := cliCall("POST", "/api/super/peers/pair", map[string]any{
		"invite_code": inv,
		"name":        name,
		"mode":        mode,
	})
	if err == nil {
		printResult(b)
	}
	return err
}

func cliPeerApprove(args []string) error {
	fs := newCLIFlagSet("peer approve", os.Stdout, os.Stderr, "")
	nameFlag := fs.String("name", "", "display name override")
	modeFlag := fs.String("mode", "", "handling mode override: advise | notify | propose")
	noteFlag := fs.String("note", "", "local one-line note for the approved pal (empty clears)")
	reordered := reorderFlagsFirst(args, map[string]bool{"name": true, "mode": true, "note": true})
	if err := fs.Parse(reordered); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: collie peer approve <peer_id> [--name \"...\"] [--mode advise|notify|propose] [--note \"...\"]")
	}
	noteSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "note" {
			noteSet = true
		}
	})
	if noteSet {
		if err := validatePeerNoteLength(*noteFlag); err != nil {
			return err
		}
	}
	body := map[string]any{}
	if strings.TrimSpace(*nameFlag) != "" {
		body["name"] = strings.TrimSpace(*nameFlag)
	}
	if strings.TrimSpace(*modeFlag) != "" {
		body["mode"] = strings.TrimSpace(*modeFlag)
	}
	if noteSet {
		// Always send the key when the flag was seen, so `--note ""` clears.
		body["note"] = strings.TrimSpace(*noteFlag)
	}
	b, err := cliCall("POST", "/api/super/peers/"+url.PathEscape(strings.TrimSpace(fs.Arg(0)))+"/approve", body)
	if err == nil {
		printResult(b)
	}
	return err
}

func cliPeerReject(args []string) error {
	pid, block, err := parsePeerRevoke(args)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return fmt.Errorf("usage: collie peer reject <peer_id> [--block]")
	}
	b, err := cliCall("POST", "/api/super/peers/"+url.PathEscape(pid)+"/reject", map[string]any{"block": block})
	if err == nil {
		printResult(b)
	}
	return err
}

func cliPeerNote(args []string) error {
	pid, note, err := parsePeerNote(args)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := cliCall("PATCH", "/api/super/peers/"+url.PathEscape(pid), map[string]any{"note": note})
	if err != nil {
		return err
	}
	var nr struct {
		Peer PeerView `json:"peer"`
	}
	if json.Unmarshal(b, &nr) == nil && nr.Peer.ID != "" {
		if nr.Peer.Note != "" {
			fmt.Printf("已更新狗友一句话备注：%s（%s · %s）· %s\n", nr.Peer.Name, nr.Peer.ID, nr.Peer.Status, nr.Peer.Note)
		} else {
			fmt.Printf("已清除狗友一句话备注：%s（%s · %s）\n", nr.Peer.Name, nr.Peer.ID, nr.Peer.Status)
		}
		return nil
	}
	os.Stdout.Write(b)
	return nil
}

func cliPeerAddr(args []string) error {
	pid, addrs, asJSON, err := parsePeerAddr(args)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := cliCall("PATCH", "/api/super/peers/"+url.PathEscape(pid), map[string]any{"addrs": addrs})
	if err != nil {
		return err
	}
	if asJSON {
		return writeCLIJSONLine(os.Stdout, b)
	}
	var ar struct {
		Peer PeerView `json:"peer"`
	}
	if json.Unmarshal(b, &ar) == nil && ar.Peer.ID != "" {
		fmt.Printf("已更新狗友地址：%s（%s · %s）· %s\n", ar.Peer.Name, ar.Peer.ID, ar.Peer.Status, strings.Join(ar.Peer.Addrs, ", "))
		return nil
	}
	os.Stdout.Write(b)
	return nil
}

func cliPeerMigrate(args []string) error {
	opts, err := parsePeerMigrateOpts(args, os.Stdout)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	body := map[string]any{}
	if opts.Retry {
		body["retry"] = true
	}
	if opts.DryRun {
		body["dry_run"] = true
	}
	if len(opts.Addrs) > 0 {
		body["addrs"] = opts.Addrs
	}
	b, err := cliCall("POST", "/api/super/peers/migrate", body)
	if err != nil {
		return err
	}
	if opts.AsJSON {
		return writeCLIJSONLine(os.Stdout, b)
	}
	var mr PeerMigrateResult
	if json.Unmarshal(b, &mr) == nil && mr.OK {
		fmt.Print(formatPeerMigrateCLI(mr))
		return nil
	}
	os.Stdout.Write(b)
	return nil
}

func cliPeerPing(args []string) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Println("usage: collie peer ping <peer_id>")
		return nil
	}
	if len(args) != 1 {
		return fmt.Errorf("usage: collie peer ping <peer_id>")
	}
	b, err := cliCall("POST", "/api/super/peers/"+url.PathEscape(args[0])+"/ping", nil)
	if err == nil {
		printResult(b)
	}
	return err
}

func cliPeerRevoke(args []string) error {
	pid, block, err := parsePeerRevoke(args)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	q := ""
	if block {
		q = "?block=1"
	}
	b, err := cliCall("DELETE", "/api/super/peers/"+url.PathEscape(pid)+q, nil)
	if err == nil {
		printResult(b)
	}
	return err
}

package collie

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	approvalTokenPrefix = "apv_"

	approvalStatusPending  = "pending"
	approvalStatusActive   = "active"
	approvalStatusInFlight = "in_flight"
	approvalStatusUsed     = "used"
	approvalStatusRevoked  = "revoked"

	approvalActionAny           = ""
	approvalActionFeishuReply   = "feishu_reply"
	approvalActionForgeComment  = "forge_comment"
	approvalActionPeerSend      = "peer_send"
	approvalActionPeerBroadcast = "peer_broadcast"

	// Opt-in server-side unattended external-send allowlists. Read solely from
	// Hub startup environment variables; empty by default (strict interactive
	// one-time approval tokens for every external send).
	autoApproveFeishuChatsEnv = "COLLIE_AUTO_APPROVE_FEISHU_CHATS"
	autoApprovePeersEnv       = "COLLIE_AUTO_APPROVE_PEERS"

	approvalPendingTTL   = 24 * time.Hour
	approvalActiveTTL    = 2 * time.Hour
	approvalRetainWindow = 7 * 24 * time.Hour

	headerCollieSessionID = "X-Collie-Session-ID"
	headerColliePaneID    = "X-Collie-Pane-ID"

	answeredDialogReplayTTL = 10 * time.Minute
	answeredDialogMaxKeep   = 256
)

type approvalToken struct {
	Token           string    `json:"token"`
	EntryID         string    `json:"entry_id"`
	Thread          string    `json:"thread,omitempty"`
	Action          string    `json:"action,omitempty"`
	Target          string    `json:"target,omitempty"`
	PayloadSHA256   string    `json:"payload_sha256,omitempty"`
	SessionID       string    `json:"session_id,omitempty"`
	PaneID          string    `json:"pane_id,omitempty"`
	ExplicitSession bool      `json:"explicit_session,omitempty"`
	Options         []string  `json:"options,omitempty"`
	ApproveOpts     []string  `json:"approve_opts,omitempty"`
	Status          string    `json:"status"`
	PickedOption    string    `json:"picked_option,omitempty"`
	TriggerID       string    `json:"trigger_id,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	ActivatedAt     time.Time `json:"activated_at,omitempty"`
	ExpiresAt       time.Time `json:"expires_at"`
	UsedAt          time.Time `json:"used_at,omitempty"`
	UsedAction      string    `json:"used_action,omitempty"`
	UsedTarget      string    `json:"used_target,omitempty"`
	UsedTargets     []string  `json:"used_targets,omitempty"`
	InFlightTargets []string  `json:"in_flight_targets,omitempty"`
}

// approvalContext carries caller session, pane, and thread identity used to
// bind approval tokens strictly to their originating session/context and block
// cross-session replay or token theft.
type approvalContext struct {
	SessionID string
	PaneID    string
	Thread    string
}

func (s *Server) extractApprovalContext(r *http.Request, sessionID, paneID, thread string) approvalContext {
	sess := strings.TrimSpace(sessionID)
	pane := strings.TrimSpace(paneID)
	if r != nil {
		if sess == "" {
			sess = strings.TrimSpace(r.Header.Get(headerCollieSessionID))
		}
		if hdrPane := strings.TrimSpace(r.Header.Get(headerColliePaneID)); hdrPane != "" {
			// Preserve an explicit caller pane header even if the JSON body
			// tries to substitute a different pane_id.
			pane = hdrPane
		}
	}
	if s != nil && r != nil && pane != "" {
		if _, d := s.identity(r); d != nil && d.Kind == "machine" {
			machineID := strings.TrimSpace(d.ID)
			if machineID == "" {
				machineID = "remote"
			}
			local, _ := split(pane)
			if local != "" {
				pane = join(local, machineID)
			} else {
				pane = "@" + machineID
			}
		}
	}
	return approvalContext{
		SessionID: sess,
		PaneID:    pane,
		Thread:    strings.TrimSpace(thread),
	}
}

type approvalConsumeRequest struct {
	Token         string `json:"token"`
	Action        string `json:"action"`
	Target        string `json:"target,omitempty"`
	PayloadSHA256 string `json:"payload_sha256,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
	PaneID        string `json:"pane_id,omitempty"`
	Thread        string `json:"thread,omitempty"`
}

// approvalConsumeResult carries the verified, atomically consumed approval
// token metadata returned by POST /api/super/approvals/consume.
type approvalConsumeResult struct {
	Token         string    `json:"token"`
	Action        string    `json:"action"`
	Target        string    `json:"target"`
	PayloadSHA256 string    `json:"payload_sha256"`
	SessionID     string    `json:"session_id,omitempty"`
	PaneID        string    `json:"pane_id,omitempty"`
	ConsumedAt    time.Time `json:"consumed_at"`
}

// ApprovalError carries a structured HTTP status and machine-readable code for
// deferred external-send approval token validation failures.
type ApprovalError struct {
	Code    string
	Status  int
	Message string
}

func (e *ApprovalError) Error() string { return e.Message }

func approvalHTTPStatus(err error) int {
	var ae *ApprovalError
	if errors.As(err, &ae) && ae.Status >= 400 {
		return ae.Status
	}
	return http.StatusForbidden
}

func approvalErrCode(err error) string {
	var ae *ApprovalError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

// confirmParam decodes JSON "confirm" as either a legacy boolean (true/false)
// or a direct approval token string ("apv_..."), preserving backward
// compatibility while allowing compact single-field payloads.
type confirmParam struct {
	Confirmed bool
	Token     string
}

func (c *confirmParam) UnmarshalJSON(b []byte) error {
	raw := strings.TrimSpace(string(b))
	if raw == "" || raw == "null" {
		*c = confirmParam{}
		return nil
	}
	var bv bool
	if err := json.Unmarshal(b, &bv); err == nil {
		c.Confirmed = bv
		c.Token = ""
		return nil
	}
	var sv string
	if err := json.Unmarshal(b, &sv); err == nil {
		s := strings.TrimSpace(sv)
		switch strings.ToLower(s) {
		case "", "false", "0", "no":
			c.Confirmed = false
			c.Token = ""
		case "true", "1", "yes":
			c.Confirmed = true
			c.Token = ""
		default:
			c.Confirmed = true
			c.Token = s
		}
		return nil
	}
	return fmt.Errorf("confirm must be boolean or approval token string")
}

func resolveConfirmToken(c confirmParam, explicitToken string) (confirmed bool, token string) {
	tok := strings.TrimSpace(explicitToken)
	if tok == "" {
		tok = strings.TrimSpace(c.Token)
	}
	return c.Confirmed || tok != "", tok
}

// confirmFlag implements flag.Value with IsBoolFlag() so CLI subcommands accept
// both legacy `--confirm <text>` (without consuming `<text>`) and upgraded
// `--confirm=<approval_token> <text>`.
type confirmFlag struct {
	confirmed bool
	token     string
}

func (f *confirmFlag) IsBoolFlag() bool { return true }

func (f *confirmFlag) String() string {
	if f.token != "" {
		return f.token
	}
	return strconv.FormatBool(f.confirmed)
}

func (f *confirmFlag) Set(v string) error {
	s := strings.TrimSpace(v)
	switch strings.ToLower(s) {
	case "", "true", "1", "yes":
		f.confirmed = true
	case "false", "0", "no":
		f.confirmed = false
		f.token = ""
	default:
		f.confirmed = true
		f.token = s
	}
	return nil
}

const (
	approvalTokenSelectCols = `token, entry_id, thread, action, target, payload_sha256, session_id, pane_id, explicit_session, options_json, approve_opts, status, picked_option, trigger_id, created_at, activated_at, expires_at, used_at, used_action, used_target, used_targets, in_flight_targets`

	supportedApprovalActionsDesc = "feishu_reply | forge_comment | peer_send | peer_broadcast | plugin:<id>:<verb>"
)

var approvalPluginActionRe = regexp.MustCompile(`^plugin:[a-z0-9][a-z0-9_-]{0,31}:[a-z0-9][a-z0-9_-]{0,31}$`)

func isValidApprovalPayloadSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func sha256HexString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func normalizeApprovalPayloadSHA256(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", true
	}
	if !isValidApprovalPayloadSHA256(s) {
		return "", false
	}
	return s, true
}

func normalizeApprovalAction(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "":
		return approvalActionAny, true
	case "feishu", "feishu_reply", "feishu-reply":
		return approvalActionFeishuReply, true
	case "forge", "forge_comment", "forge-comment":
		return approvalActionForgeComment, true
	case "peer", "peer_send", "peer-send":
		return approvalActionPeerSend, true
	case "peer_broadcast", "peer-broadcast":
		return approvalActionPeerBroadcast, true
	default:
		if approvalPluginActionRe.MatchString(s) {
			return s, true
		}
		return "", false
	}
}

func newApprovalTokenString() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return approvalTokenPrefix + hex.EncodeToString(b[:])
}

func (sp *Super) ensureApprovalTokensLoadedLocked() {
	if sp.approvalTokens == nil {
		sp.approvalTokens = map[string]*approvalToken{}
	}
	if sp.approvalLegacyCutoff.IsZero() {
		sp.approvalLegacyCutoffLocked(sp.now())
	}
	if sp.approvalLoaded || sp.readDB() == nil {
		sp.approvalLoaded = true
		return
	}
	sp.approvalLoaded = true
	cutoff := sp.now().Add(-approvalRetainWindow).Unix()
	rows, err := sp.readDB().Query(`SELECT `+approvalTokenSelectCols+` FROM approval_tokens WHERE created_at >= ?`, cutoff)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		rec := scanApprovalTokenRow(rows)
		if rec != nil && rec.Token != "" {
			sp.approvalTokens[rec.Token] = rec
		}
	}
}

func cloneApprovalToken(rec *approvalToken) *approvalToken {
	if rec == nil {
		return nil
	}
	cp := *rec
	cp.Options = slices.Clone(rec.Options)
	cp.ApproveOpts = slices.Clone(rec.ApproveOpts)
	cp.UsedTargets = slices.Clone(rec.UsedTargets)
	cp.InFlightTargets = slices.Clone(rec.InFlightTargets)
	return &cp
}

func loadApprovalTokenByToken(db *sql.DB, tok string) *approvalToken {
	if db == nil || strings.TrimSpace(tok) == "" {
		return nil
	}
	row := db.QueryRow(`SELECT `+approvalTokenSelectCols+` FROM approval_tokens WHERE token = ?`, strings.TrimSpace(tok))
	return scanApprovalTokenRow(row)
}

func loadLatestApprovalTokenByEntry(db *sql.DB, entryID string) *approvalToken {
	if db == nil || strings.TrimSpace(entryID) == "" {
		return nil
	}
	row := db.QueryRow(`SELECT `+approvalTokenSelectCols+` FROM approval_tokens WHERE entry_id = ? ORDER BY created_at DESC LIMIT 1`, strings.TrimSpace(entryID))
	return scanApprovalTokenRow(row)
}

func formatApprovalScopeSummary(action, target, payloadSHA string) string {
	var parts []string
	if a := strings.TrimSpace(action); a != "" {
		parts = append(parts, "action="+a)
	}
	if tgt := strings.TrimSpace(target); tgt != "" {
		parts = append(parts, "target="+tgt)
	}
	if sha := strings.TrimSpace(payloadSHA); sha != "" {
		parts = append(parts, "payload_sha256="+sha)
	}
	return strings.Join(parts, " ")
}

func setApprovalMetaOnTrigger(t *Trigger, action, target, payloadSHA string) {
	if t == nil {
		return
	}
	a := strings.TrimSpace(action)
	tgt := strings.TrimSpace(target)
	sha := strings.TrimSpace(payloadSHA)
	if a == "" && tgt == "" && sha == "" {
		return
	}
	if t.Meta == nil {
		t.Meta = map[string]string{}
	}
	if a != "" {
		t.Meta[triggerMetaApprovalAction] = a
	}
	if tgt != "" {
		t.Meta[triggerMetaApprovalTarget] = tgt
	}
	if sha != "" {
		t.Meta[triggerMetaApprovalPayload] = sha
	}
}

func (sp *Super) attachActivatedApprovalToTriggerLocked(t *Trigger, tok string) {
	if t == nil || strings.TrimSpace(tok) == "" {
		return
	}
	t.ApprovalToken = strings.TrimSpace(tok)
	if sp == nil {
		return
	}
	if rec := sp.lookupApprovalTokenLocked(t.ApprovalToken); rec != nil {
		setApprovalMetaOnTrigger(t, rec.Action, rec.Target, rec.PayloadSHA256)
	}
}

func (sp *Super) findApprovalByEntryInMemLocked(entryID string) *approvalToken {
	if sp == nil || entryID == "" {
		return nil
	}
	var best *approvalToken
	for _, rec := range sp.approvalTokens {
		if rec != nil && rec.EntryID == entryID {
			if best == nil || rec.CreatedAt.After(best.CreatedAt) {
				best = rec
			}
		}
	}
	return best
}

func (sp *Super) approvalLegacyCutoffLocked(now time.Time) time.Time {
	if sp == nil {
		return now
	}
	if sp.approvalLegacyCutoff.IsZero() {
		if !sp.hubStartAt.IsZero() {
			sp.approvalLegacyCutoff = sp.hubStartAt
		} else {
			sp.approvalLegacyCutoff = now
		}
	}
	return sp.approvalLegacyCutoff
}

// allowLegacyEmptyActionApprovalLocked permits only pre-upgrade active
// empty-action tokens still within the <=2h active TTL transition window.
// New cards never mint or activate empty-action tokens.
func (sp *Super) allowLegacyEmptyActionApprovalLocked(rec *approvalToken, now time.Time) bool {
	if sp == nil || rec == nil || strings.TrimSpace(rec.Action) != "" || rec.Status != approvalStatusActive {
		return false
	}
	if rec.ExpiresAt.IsZero() || now.After(rec.ExpiresAt) {
		return false
	}
	if rec.ExpiresAt.Sub(now) > approvalActiveTTL {
		return false
	}
	if rec.ActivatedAt.IsZero() || rec.ExpiresAt.Sub(rec.ActivatedAt) > approvalActiveTTL {
		return false
	}
	cutoff := sp.approvalLegacyCutoffLocked(now)
	if now.After(cutoff.Add(approvalActiveTTL)) {
		return false
	}
	return rec.ActivatedAt.Before(cutoff)
}

type approvalScanner interface {
	Scan(dest ...any) error
}

func scanApprovalTokenRowErr(s approvalScanner) (*approvalToken, error) {
	var (
		rec                    approvalToken
		explicitSession        int
		optsJSON, approveJSON  string
		usedTargetsJSON        string
		inFlightTargetsJSON    string
		createdAt, activatedAt int64
		expiresAt, usedAt      int64
	)
	if err := s.Scan(
		&rec.Token, &rec.EntryID, &rec.Thread, &rec.Action, &rec.Target, &rec.PayloadSHA256,
		&rec.SessionID, &rec.PaneID, &explicitSession,
		&optsJSON, &approveJSON, &rec.Status, &rec.PickedOption, &rec.TriggerID,
		&createdAt, &activatedAt, &expiresAt, &usedAt, &rec.UsedAction, &rec.UsedTarget, &usedTargetsJSON, &inFlightTargetsJSON,
	); err != nil {
		return nil, err
	}
	rec.ExplicitSession = explicitSession != 0
	_ = json.Unmarshal([]byte(optsJSON), &rec.Options)
	_ = json.Unmarshal([]byte(approveJSON), &rec.ApproveOpts)
	if strings.TrimSpace(usedTargetsJSON) != "" {
		_ = json.Unmarshal([]byte(usedTargetsJSON), &rec.UsedTargets)
	}
	if strings.TrimSpace(inFlightTargetsJSON) != "" {
		_ = json.Unmarshal([]byte(inFlightTargetsJSON), &rec.InFlightTargets)
	}
	if createdAt > 0 {
		rec.CreatedAt = time.Unix(createdAt, 0)
	}
	if activatedAt > 0 {
		rec.ActivatedAt = time.Unix(activatedAt, 0)
	}
	if expiresAt > 0 {
		rec.ExpiresAt = time.Unix(expiresAt, 0)
	}
	if usedAt > 0 {
		rec.UsedAt = time.Unix(usedAt, 0)
	}
	return &rec, nil
}

func scanApprovalTokenRow(s approvalScanner) *approvalToken {
	rec, _ := scanApprovalTokenRowErr(s)
	return rec
}

func (sp *Super) queueApprovalTokenWriteLocked(rec *approvalToken) {
	if sp == nil || rec == nil || rec.Token == "" {
		return
	}
	if sp.humanWrite != nil {
		sp.humanWrite.approvals[rec.Token] = rec
		return
	}
	if sp.st == nil || sp.db == nil {
		return
	}
	if sp.st.pendingApprovalWrites == nil {
		sp.st.pendingApprovalWrites = make(map[string]*approvalToken)
	}
	sp.st.pendingApprovalWrites[rec.Token] = cloneApprovalToken(rec)
	sp.markDirtyLocked()
}

func (sp *Super) persistApprovalTokenLocked(rec *approvalToken) error {
	if sp.humanWrite != nil {
		sp.humanWrite.approvals[rec.Token] = rec
		return nil
	}
	if sp.db == nil || rec == nil || rec.Token == "" {
		return nil
	}
	return writeApprovalToken(sp.db, rec)
}

func marshalApprovalUsedTargets(used []string) string {
	if len(used) == 0 {
		return "[]"
	}
	b, err := json.Marshal(used)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func writeApprovalToken(tx sqlExecer, rec *approvalToken) error {
	optsJSON, _ := json.Marshal(rec.Options)
	approveJSON, _ := json.Marshal(rec.ApproveOpts)
	usedTargetsJSON := marshalApprovalUsedTargets(rec.UsedTargets)
	inFlightTargetsJSON := marshalApprovalUsedTargets(rec.InFlightTargets)
	var activatedUnix, usedUnix int64
	if !rec.ActivatedAt.IsZero() {
		activatedUnix = rec.ActivatedAt.Unix()
	}
	if !rec.UsedAt.IsZero() {
		usedUnix = rec.UsedAt.Unix()
	}
	explicitSessionInt := 0
	if rec.ExplicitSession {
		explicitSessionInt = 1
	}
	_, err := tx.Exec(`
		INSERT INTO approval_tokens(
			token, entry_id, thread, action, target, payload_sha256, session_id, pane_id, explicit_session, options_json, approve_opts,
			status, picked_option, trigger_id, created_at, activated_at, expires_at,
			used_at, used_action, used_target, used_targets, in_flight_targets
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(token) DO UPDATE SET
			entry_id=excluded.entry_id,
			thread=excluded.thread,
			action=excluded.action,
			target=excluded.target,
			payload_sha256=excluded.payload_sha256,
			session_id=excluded.session_id,
			pane_id=excluded.pane_id,
			explicit_session=excluded.explicit_session,
			options_json=excluded.options_json,
			approve_opts=excluded.approve_opts,
			status=excluded.status,
			picked_option=excluded.picked_option,
			trigger_id=excluded.trigger_id,
			activated_at=excluded.activated_at,
			expires_at=excluded.expires_at,
			used_at=excluded.used_at,
			used_action=excluded.used_action,
			used_target=excluded.used_target,
			used_targets=excluded.used_targets,
			in_flight_targets=excluded.in_flight_targets
	`, rec.Token, rec.EntryID, rec.Thread, rec.Action, rec.Target, rec.PayloadSHA256, rec.SessionID, rec.PaneID, explicitSessionInt, string(optsJSON), string(approveJSON),
		rec.Status, rec.PickedOption, rec.TriggerID, rec.CreatedAt.Unix(), activatedUnix, rec.ExpiresAt.Unix(),
		usedUnix, rec.UsedAction, rec.UsedTarget, usedTargetsJSON, inFlightTargetsJSON)
	return err
}

func (sp *Super) pruneApprovalTokensLocked(now time.Time) {
	cutoff := now.Add(-approvalRetainWindow)
	for tok, rec := range sp.approvalTokens {
		if rec == nil || (rec.Status != approvalStatusPending && rec.Status != approvalStatusActive && rec.Status != approvalStatusInFlight && rec.CreatedAt.Before(cutoff)) {
			delete(sp.approvalTokens, tok)
		}
	}
	if sp.st != nil && sp.db != nil {
		cutoffUnix := cutoff.Unix()
		if cutoffUnix > sp.st.approvalPruneBefore {
			sp.st.approvalPruneBefore = cutoffUnix
			sp.markDirtyLocked()
		}
	}
}

func (sp *Super) lookupApprovalTokenLocked(token string) *approvalToken {
	sp.ensureApprovalTokensLoadedLocked()
	if rec, ok := sp.approvalTokens[token]; ok && rec != nil {
		return rec
	}
	rdb := sp.readDB()
	if rdb == nil {
		return nil
	}
	row := rdb.QueryRow(`SELECT `+approvalTokenSelectCols+` FROM approval_tokens WHERE token = ?`, token)
	rec := scanApprovalTokenRow(row)
	if rec != nil {
		sp.approvalTokens[rec.Token] = rec
	}
	return rec
}

func (sp *Super) findApprovalByEntryLocked(entryID string) *approvalToken {
	if entryID == "" {
		return nil
	}
	sp.ensureApprovalTokensLoadedLocked()
	var best *approvalToken
	for _, rec := range sp.approvalTokens {
		if rec != nil && rec.EntryID == entryID {
			if best == nil || rec.CreatedAt.After(best.CreatedAt) {
				best = rec
			}
		}
	}
	rdb := sp.readDB()
	if best != nil || rdb == nil {
		return best
	}
	row := rdb.QueryRow(`SELECT `+approvalTokenSelectCols+` FROM approval_tokens WHERE entry_id = ? ORDER BY created_at DESC LIMIT 1`, entryID)
	rec := scanApprovalTokenRow(row)
	if rec != nil {
		sp.approvalTokens[rec.Token] = rec
	}
	return rec
}

type approvalScope struct {
	action, target, payloadSHA256 string
	sessionID, paneID             string
	explicitSession               bool
	approveOpts                   []string
	label                         string
}

// normalizeForgeCommentTargetKey parses and canonicalizes one explicit forge
// thread identifier into "<provider>:<owner>/<repo>#<number>". Wildcards and
// malformed identifiers fail closed.
func normalizeForgeCommentTargetKey(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "*?;\r\n") {
		return "", false
	}
	prov, repo, num, ok := parseForgeThread(s)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("%s:%s#%d", prov, strings.ToLower(repo), num), true
}

// normalizeForgeCommentApprovalTargets validates and normalizes explicit
// forge_comment targets provided via repeatable --approval-target, ";"-separated
// approval_target, or approval_targets. Wildcards are always rejected. Any
// multi-target declaration or forge-thread-shaped single target is strictly
// verified through parseForgeThread (fail-closed on any invalid or empty item).
func normalizeForgeCommentApprovalTargets(target string, extraTargets []string) (string, []string, error) {
	if target != "" && strings.TrimSpace(target) == "" {
		return "", nil, errors.New("forge_comment approval_target cannot be empty")
	}
	var rawInputs []string
	if target != "" {
		rawInputs = append(rawInputs, target)
	}
	for _, t := range extraTargets {
		if strings.TrimSpace(t) == "" {
			return "", nil, errors.New("forge_comment approval_target contains an empty target entry")
		}
		rawInputs = append(rawInputs, t)
	}
	if len(rawInputs) == 0 {
		return "", nil, nil
	}
	isMultiInput := len(rawInputs) > 1
	for _, r := range rawInputs {
		if strings.Contains(r, ";") {
			isMultiInput = true
			break
		}
	}
	if !isMultiInput {
		s := strings.TrimSpace(rawInputs[0])
		if s == "" {
			return "", nil, errors.New("forge_comment approval_target cannot be empty")
		}
		if strings.ContainsAny(s, "*?") {
			return "", nil, fmt.Errorf("forge_comment approval_target %q does not allow wildcards", s)
		}
		if canon, ok := normalizeForgeCommentTargetKey(s); ok {
			return canon, []string{canon}, nil
		}
		// Reject malformed forge-thread-shaped inputs (containing '/', '#', or '!')
		// fail-closed while preserving backward compatibility for synthetic single
		// targets used in pre-existing unit tests (e.g. "pr:42").
		if strings.ContainsAny(s, "/#!") {
			return "", nil, fmt.Errorf("invalid forge_comment approval_target %q: must be <provider>:<owner>/<repo>#<number>", s)
		}
		return s, nil, nil
	}
	var out []string
	seen := make(map[string]struct{}, len(rawInputs))
	for _, item := range rawInputs {
		for _, part := range strings.Split(item, ";") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				return "", nil, errors.New("forge_comment approval_target contains an empty target entry")
			}
			if strings.ContainsAny(trimmed, "*?") {
				return "", nil, fmt.Errorf("forge_comment approval_target %q does not allow wildcards", trimmed)
			}
			canon, ok := normalizeForgeCommentTargetKey(trimmed)
			if !ok {
				return "", nil, fmt.Errorf("invalid forge_comment approval_target %q: must be <provider>:<owner>/<repo>#<number>", trimmed)
			}
			if _, dup := seen[canon]; dup {
				continue
			}
			seen[canon] = struct{}{}
			out = append(out, canon)
		}
	}
	if len(out) == 0 {
		return "", nil, errors.New("forge_comment approval_target cannot be empty")
	}
	return strings.Join(out, ";"), out, nil
}

// approvalForgeCommentTargetSet parses a persisted multi-target forge_comment
// allowlist (stored as ";"-separated canonical threads in rec.Target). Returns
// (targets, true) for multi-target tokens; if rec.Target contains ";" with any
// invalid or wildcard entry, returns (nil, true) so callers fail closed.
func approvalForgeCommentTargetSet(rec *approvalToken) (targets []string, isMulti bool) {
	if rec == nil || rec.Action != approvalActionForgeComment || !strings.Contains(rec.Target, ";") {
		return nil, false
	}
	parts := strings.Split(rec.Target, ";")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		canon, ok := normalizeForgeCommentTargetKey(part)
		if !ok {
			return nil, true
		}
		if _, dup := seen[canon]; dup {
			continue
		}
		seen[canon] = struct{}{}
		out = append(out, canon)
	}
	if len(out) < 2 {
		return nil, true
	}
	return out, true
}

func appendUniqueApprovalTarget(list []string, target string) []string {
	out := slices.Clone(list)
	if !slices.Contains(out, target) {
		out = append(out, target)
	}
	return out
}

func removeApprovalTarget(list []string, target string) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if item != target {
			out = append(out, item)
		}
	}
	return out
}

func normalizeApprovalScope(action, target, payloadSHA256 string, approveOpts, options []string) (approvalScope, error) {
	return normalizeApprovalScopeWithTargets(action, target, nil, payloadSHA256, approveOpts, options)
}

func normalizeApprovalScopeWithTargets(action, target string, extraTargets []string, payloadSHA256 string, approveOpts, options []string) (approvalScope, error) {
	normAction, ok := normalizeApprovalAction(action)
	if !ok {
		return approvalScope{}, fmt.Errorf("invalid approval_action %q (supported: %s)", action, supportedApprovalActionsDesc)
	}
	normPayload, ok := normalizeApprovalPayloadSHA256(payloadSHA256)
	if !ok {
		return approvalScope{}, errors.New("invalid approval_payload_sha256: must be 64 lowercase hex characters")
	}
	hasExtraTargets := len(extraTargets) > 0
	scope := approvalScope{action: normAction, target: strings.TrimSpace(target), payloadSHA256: normPayload, label: normAction}
	if scope.action == "" {
		if target != "" || hasExtraTargets || scope.payloadSHA256 != "" || len(approveOpts) > 0 {
			return approvalScope{}, fmt.Errorf("approval scope parameters (--approval-target / --approval-payload-sha256 / --approve-opt) require an explicit --approval-action (supported: %s)", supportedApprovalActionsDesc)
		}
		return approvalScope{}, nil
	}
	if target != "" && strings.TrimSpace(target) == "" {
		return approvalScope{}, errors.New("approval_target cannot be empty")
	}
	if scope.action == approvalActionForgeComment {
		normTarget, _, err := normalizeForgeCommentApprovalTargets(target, extraTargets)
		if err != nil {
			return approvalScope{}, err
		}
		scope.target = normTarget
	} else if hasExtraTargets {
		if scope.target != "" || len(extraTargets) > 1 {
			return approvalScope{}, fmt.Errorf("multiple approval targets are only supported for %s", approvalActionForgeComment)
		}
		trimmed := strings.TrimSpace(extraTargets[0])
		if trimmed == "" {
			return approvalScope{}, errors.New("approval_target cannot be empty")
		}
		scope.target = trimmed
	}
	if scope.action == approvalActionPeerBroadcast {
		if !strings.HasPrefix(scope.target, "circle:") || strings.TrimSpace(strings.TrimPrefix(scope.target, "circle:")) == "" {
			return approvalScope{}, errors.New("peer_broadcast approval scope requires --approval-target circle:<circle_id>")
		}
		if scope.payloadSHA256 == "" {
			return approvalScope{}, errors.New("peer_broadcast approval scope requires --approval-payload-sha256")
		}
	}
	if len(options) == 0 {
		return approvalScope{}, errors.New("approval scope requires reply options")
	}
	if len(options) > 2 && len(approveOpts) == 0 {
		return approvalScope{}, errors.New("approval scope with more than 2 options requires --approve-opt")
	}
	if len(options) <= 2 && len(approveOpts) == 0 && isDeclineApprovalOption(options[0]) {
		return approvalScope{}, errors.New("approval scope with non-approving first option requires --approve-opt")
	}
	for _, raw := range approveOpts {
		label := strings.TrimSpace(raw)
		if idx, err := strconv.Atoi(label); err == nil && idx >= 1 && idx <= len(options) {
			label = options[idx-1]
		}
		matched, ok := matchApprovalOption(options, label)
		if !ok {
			return approvalScope{}, fmt.Errorf("approval option %q does not match a reply option", raw)
		}
		scope.approveOpts = append(scope.approveOpts, matched)
	}
	return scope, nil
}

func (sp *Super) buildPendingApprovalTokenLocked(e *Entry, scope approvalScope, now time.Time) *approvalToken {
	sp.ensureApprovalTokensLoadedLocked()
	sessionID := strings.TrimSpace(scope.sessionID)
	paneID := strings.TrimSpace(scope.paneID)
	explicitSession := scope.explicitSession && sessionID != ""
	if canon := sp.routerCanonicalLocked(); canon != nil {
		if paneID == "" && canon.PaneID != "" && (sessionID == "" || canon.Session == "" || canon.Session == sessionID) {
			paneID = strings.TrimSpace(canon.PaneID)
		}
		if sessionID == "" && canon.Session != "" && (paneID == "" || canon.PaneID == "" || canon.PaneID == paneID) {
			sessionID = strings.TrimSpace(canon.Session)
		}
	}
	if sessionID == "" && paneID != "" {
		sessionID = sp.resolveCallerSessionForPaneLocked(paneID)
	}
	return &approvalToken{
		Token:           newApprovalTokenString(),
		EntryID:         e.ID,
		Thread:          normalizeThreadID(e.Thread),
		Action:          scope.action,
		Target:          scope.target,
		PayloadSHA256:   scope.payloadSHA256,
		SessionID:       sessionID,
		PaneID:          paneID,
		ExplicitSession: explicitSession,
		Options:         slices.Clone(e.Options),
		ApproveOpts:     scope.approveOpts,
		Status:          approvalStatusPending,
		CreatedAt:       now,
		ExpiresAt:       now.Add(approvalPendingTTL),
	}
}

func (sp *Super) recordIssuedApprovalTokenLocked(rec *approvalToken, now time.Time) {
	if sp == nil || rec == nil || rec.Token == "" {
		return
	}
	sp.approvalTokens[rec.Token] = rec
	if len(sp.approvalTokens) > 512 {
		sp.pruneApprovalTokensLocked(now)
	}
}

// issueApprovalTokenLocked saves the entire pending scope (including current
// session/pane binding when present) before its card can be published.
// Caller holds sp.mu.
func (sp *Super) issueApprovalTokenLocked(e *Entry, scope approvalScope, now time.Time) error {
	rec := sp.buildPendingApprovalTokenLocked(e, scope, now)
	if err := sp.persistApprovalTokenLocked(rec); err != nil {
		return fmt.Errorf("persist pending approval: %w", err)
	}
	sp.recordIssuedApprovalTokenLocked(rec, now)
	return nil
}

func (sp *Super) resolveCallerSessionForPaneLocked(paneID string) string {
	paneID = strings.TrimSpace(paneID)
	if sp == nil || paneID == "" {
		return ""
	}
	if canon := sp.routerCanonicalLocked(); canon != nil && canon.PaneID == paneID && canon.Session != "" {
		return strings.TrimSpace(canon.Session)
	}
	if sp.st != nil {
		for _, w := range sp.st.Workers {
			if w != nil && !w.Ended && !w.Stopped && w.PaneID == paneID && strings.TrimSpace(w.Session) != "" {
				return strings.TrimSpace(w.Session)
			}
		}
	}
	return ""
}

type approvalContextCheckMode uint8

const (
	approvalContextCheckUse     approvalContextCheckMode = iota // built-in --confirm use (validate/lease)
	approvalContextCheckConsume                                 // POST /api/super/approvals/consume
	approvalContextCheckPick                                    // POST /api/super/say human option pick
)

func (sp *Super) isActiveWorkerPaneLocked(paneID string) bool {
	paneID = strings.TrimSpace(paneID)
	if sp == nil || paneID == "" {
		return false
	}
	if sp.st != nil {
		for _, w := range sp.st.Workers {
			if w != nil && !w.Ended && !isManagedRouterName(strings.TrimSpace(w.Name)) && strings.TrimSpace(w.PaneID) == paneID {
				return true
			}
		}
	}
	if sp.s != nil && sp.s.herdr != nil {
		if nm := strings.TrimSpace(sp.s.herdr.namedFor(paneID)); nm != "" && !isManagedRouterName(nm) {
			return true
		}
	}
	return false
}

func (sp *Super) isEndedWorkerPaneLocked(paneID string) bool {
	paneID = strings.TrimSpace(paneID)
	if sp == nil || paneID == "" || sp.st == nil {
		return false
	}
	for _, w := range sp.st.Workers {
		if w != nil && w.Ended && !isManagedRouterName(strings.TrimSpace(w.Name)) && strings.TrimSpace(w.PaneID) == paneID {
			return true
		}
	}
	return false
}

func (sp *Super) isWorkerSessionLocked(sessionID string) bool {
	sessionID = strings.TrimSpace(sessionID)
	if sp == nil || sessionID == "" || sp.st == nil {
		return false
	}
	for _, w := range sp.st.Workers {
		if w != nil && !isManagedRouterName(strings.TrimSpace(w.Name)) &&
			strings.TrimSpace(w.Session) != "" &&
			subtle.ConstantTimeCompare([]byte(strings.TrimSpace(w.Session)), []byte(sessionID)) == 1 {
			return true
		}
	}
	return false
}

// isActiveRouterPaneLocked reports whether paneID is the currently active
// hub-local router pane. Active worker panes, dream panes, remote machine
// panes, superseded panes, and unknown panes always return false.
// Caller holds sp.mu.
func (sp *Super) isActiveRouterPaneLocked(paneID string) bool {
	paneID = strings.TrimSpace(paneID)
	if sp == nil || paneID == "" || !isHubLocalPane(paneID) {
		return false
	}
	if sp.isActiveWorkerPaneLocked(paneID) {
		return false
	}
	canon := sp.routerCanonicalLocked()
	canonPane := ""
	if canon != nil {
		canonPane = strings.TrimSpace(canon.PaneID)
	}
	if canonPane != "" {
		if paneID == canonPane {
			return true
		}
		// Only during an active overlapped router launch may a temporary
		// replacement pane (`collie-next-*`) act before canonical promotion.
		// Never trust stale routerTurnPane/routerWorkingPane/handover.pane or
		// non-launching collie-next-* entries after canonPane has switched.
		if sp.routerLaunching && sp.s != nil && sp.s.herdr != nil {
			if nm := strings.TrimSpace(sp.s.herdr.namedFor(paneID)); strings.HasPrefix(nm, routerName+"-next-") {
				return true
			}
		}
		return false
	}
	// Cold-start boundary before canonical router state has been recorded:
	// accept only a hub-local pane actively tracked as the router.
	if strings.TrimSpace(sp.routerTurnPane) == paneID ||
		strings.TrimSpace(sp.routerWorkingPane) == paneID ||
		(sp.handover != nil && strings.TrimSpace(sp.handover.pane) == paneID) {
		return true
	}
	if sp.s != nil && sp.s.herdr != nil {
		nm := strings.TrimSpace(sp.s.herdr.namedFor(paneID))
		if nm == routerName || (sp.routerLaunching && strings.HasPrefix(nm, routerName+"-next-")) {
			return true
		}
	}
	return false
}

// isRouterOwnedApprovalTokenLocked reports whether rec is an implicitly bound
// router/super-role token (not explicitly pinned via --approval-session and not
// bound to a worker or remote pane). Caller holds sp.mu.
func (sp *Super) isRouterOwnedApprovalTokenLocked(rec *approvalToken) bool {
	if sp == nil || rec == nil || rec.ExplicitSession {
		return false
	}
	if pane := strings.TrimSpace(rec.PaneID); pane != "" {
		if !isHubLocalPane(pane) || sp.isActiveWorkerPaneLocked(pane) ||
			(sp.isEndedWorkerPaneLocked(pane) && !sp.isActiveRouterPaneLocked(pane)) {
			return false
		}
	}
	if sess := strings.TrimSpace(rec.SessionID); sess != "" {
		if sp.isWorkerSessionLocked(sess) {
			return false
		}
	}
	return true
}

// matchesActiveRouterSessionLocked validates an explicit session_id supplied by
// an already-verified active hub-local router pane. Empty reqSess is allowed
// (standard CLI sets HERDR_PANE_ID only). When canonical session is not yet
// populated after a pane switch, a stale rec.SessionID from the old pane is
// strictly rejected. Caller holds sp.mu.
func (sp *Super) matchesActiveRouterSessionLocked(reqPane string, rec *approvalToken, reqSess string) bool {
	reqSess = strings.TrimSpace(reqSess)
	if reqSess == "" {
		return true
	}
	if canon := sp.routerCanonicalLocked(); canon != nil && strings.TrimSpace(canon.PaneID) != "" {
		if strings.TrimSpace(canon.PaneID) == reqPane && strings.TrimSpace(canon.Session) != "" {
			return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(canon.Session)), []byte(reqSess)) == 1
		}
		if rec != nil && strings.TrimSpace(rec.PaneID) == reqPane && strings.TrimSpace(rec.SessionID) != "" {
			return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(rec.SessionID)), []byte(reqSess)) == 1
		}
		return false
	}
	if strings.TrimSpace(sp.routerTurnPane) == reqPane && strings.TrimSpace(sp.routerTurnSession) != "" {
		return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(sp.routerTurnSession)), []byte(reqSess)) == 1
	}
	if rec != nil && strings.TrimSpace(rec.PaneID) == reqPane && strings.TrimSpace(rec.SessionID) != "" {
		return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(rec.SessionID)), []byte(reqSess)) == 1
	}
	return false
}

// routerHasRotatedFromTokenLocked reports whether the canonical router has
// rotated away from rec's recorded pane OR session (including rotations where
// the new canonical router's session ID is not yet discovered). Caller holds sp.mu.
func (sp *Super) routerHasRotatedFromTokenLocked(rec *approvalToken) bool {
	if sp == nil || rec == nil {
		return false
	}
	canon := sp.routerCanonicalLocked()
	if canon == nil {
		return false
	}
	canonPane := strings.TrimSpace(canon.PaneID)
	canonSess := strings.TrimSpace(canon.Session)
	recPane := strings.TrimSpace(rec.PaneID)
	recSess := strings.TrimSpace(rec.SessionID)
	if recPane != "" && canonPane != "" && canonPane != recPane {
		return true
	}
	if recSess != "" && canonSess != "" && subtle.ConstantTimeCompare([]byte(recSess), []byte(canonSess)) != 1 {
		return true
	}
	return false
}

// verifyApprovalContextLocked enforces session, pane, and thread binding on an
// approval token fail-closed so approvals cannot be replayed or hijacked by
// worker panes, paired remote machines, or superseded router panes.
//
// Role & backward-compatibility rules:
//   - Tokens with ExplicitSession == true (created via --approval-session /
//     approval_session / session_id on /api/super/reply) remain strictly pinned
//     to their explicit session_id and fail closed when session_id/pane_id are
//     omitted or mismatched.
//   - Tokens implicitly bound to the router role (ExplicitSession == false and
//     not worker-bound) fail closed on ANY non-active-router pane (workers,
//     dream, remote @machine panes, unknown panes, superseded old router panes)
//     and allow the currently active hub-local router pane to consume across
//     pane/session rotation while keeping all action/target/payload/thread/
//     single-use/expiry checks intact.
//   - Implicit router tokens allow v0.5.3 callers (plugins, scripts, paired
//     machines) to omit pane_id/session_id only while the originating router
//     has not rotated (pane and session unchanged).
//
// Caller holds sp.mu.
func (sp *Super) verifyApprovalContextLocked(rec *approvalToken, actx approvalContext, mode approvalContextCheckMode) error {
	if rec == nil {
		return nil
	}
	errCodeSession := "approval_session_mismatch"
	errCodeThread := "approval_session_mismatch"
	if mode == approvalContextCheckConsume {
		errCodeSession = "session_mismatch"
		errCodeThread = "thread_mismatch"
	}
	reqThread := strings.TrimSpace(actx.Thread)
	if reqThread != "" && strings.TrimSpace(rec.Thread) != "" {
		if normalizeThreadID(reqThread) != normalizeThreadID(rec.Thread) {
			return &ApprovalError{
				Code:    errCodeThread,
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("审批令牌绑定会话线程（%s）与当前上下文（%s）不一致，已拒绝跨会话复用", rec.Thread, normalizeThreadID(reqThread)),
			}
		}
	}
	reqSess := strings.TrimSpace(actx.SessionID)
	reqPane := strings.TrimSpace(actx.PaneID)

	// Human UI option picks (/api/super/say) validate only caller-supplied
	// session/thread fields so explicit-session cards remain activatable from UI.
	if mode == approvalContextCheckPick {
		if reqSess != "" && strings.TrimSpace(rec.SessionID) != "" &&
			subtle.ConstantTimeCompare([]byte(strings.TrimSpace(rec.SessionID)), []byte(reqSess)) != 1 {
			return &ApprovalError{
				Code:    errCodeSession,
				Status:  http.StatusForbidden,
				Message: "审批令牌绑定会话与当前会话不一致，已拒绝跨会话复用",
			}
		}
		return nil
	}

	// Router-role (implicitly bound) tokens: fail closed for every pane other
	// than the currently active hub-local router pane.
	if sp.isRouterOwnedApprovalTokenLocked(rec) {
		if reqPane != "" {
			if sp.isActiveRouterPaneLocked(reqPane) {
				if sp.matchesActiveRouterSessionLocked(reqPane, rec, reqSess) {
					return nil
				}
				return &ApprovalError{
					Code:    errCodeSession,
					Status:  http.StatusForbidden,
					Message: "审批令牌绑定会话与当前会话不一致，已拒绝跨会话复用",
				}
			}
			// Cold-start boundary before any canonical router state exists:
			// allow only the exact originating hub-local non-worker pane.
			if sp.routerCanonicalLocked() == nil &&
				rec.PaneID != "" && reqPane == rec.PaneID &&
				isHubLocalPane(reqPane) && !sp.isActiveWorkerPaneLocked(reqPane) && !sp.isEndedWorkerPaneLocked(reqPane) {
				if reqSess == "" || (rec.SessionID != "" && subtle.ConstantTimeCompare([]byte(rec.SessionID), []byte(reqSess)) == 1) {
					return nil
				}
				return &ApprovalError{
					Code:    errCodeSession,
					Status:  http.StatusForbidden,
					Message: "审批令牌绑定会话与当前会话不一致，已拒绝跨会话复用",
				}
			}
			return &ApprovalError{
				Code:    errCodeSession,
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("审批令牌绑定窗格（%s）与当前调用窗格（%s）不一致，已拒绝跨会话使用", orStr(rec.PaneID, "router"), reqPane),
			}
		}

		// Caller omitted pane_id (v0.5.3 compat): fail closed once canonical
		// router pane OR session has rotated away from the token's origin.
		if sp.routerHasRotatedFromTokenLocked(rec) {
			return &ApprovalError{
				Code:    errCodeSession,
				Status:  http.StatusForbidden,
				Message: "当前路由会话已切换，原会话签发的审批令牌已失效，请重新请主人确认",
			}
		}
		if reqSess != "" {
			if strings.TrimSpace(rec.SessionID) == "" {
				if mode == approvalContextCheckConsume {
					return &ApprovalError{
						Code:    errCodeSession,
						Status:  http.StatusForbidden,
						Message: "approval token is not bound to the requested session_id",
					}
				}
				return &ApprovalError{
					Code:    errCodeSession,
					Status:  http.StatusForbidden,
					Message: "审批令牌绑定会话与当前会话不一致，已拒绝跨会话复用",
				}
			}
			if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(rec.SessionID)), []byte(reqSess)) != 1 {
				return &ApprovalError{
					Code:    errCodeSession,
					Status:  http.StatusForbidden,
					Message: "审批令牌绑定会话与当前会话不一致，已拒绝跨会话复用",
				}
			}
		}
		return nil
	}

	// Explicitly pinned (--approval-session) or non-router-bound tokens:
	// strictly bound to their recorded session/pane.
	if reqPane != "" && (sp.isActiveWorkerPaneLocked(reqPane) || sp.isEndedWorkerPaneLocked(reqPane)) &&
		(rec.PaneID == "" || reqPane != rec.PaneID) {
		return &ApprovalError{
			Code:    errCodeSession,
			Status:  http.StatusForbidden,
			Message: fmt.Sprintf("审批令牌绑定窗格（%s）与当前调用窗格（%s）不一致，已拒绝跨会话使用", orStr(rec.PaneID, "session"), reqPane),
		}
	}
	resolvedSess := reqSess
	if resolvedSess == "" && reqPane != "" {
		resolvedSess = sp.resolveCallerSessionForPaneLocked(reqPane)
	}
	if rec.PaneID != "" && reqPane != "" && reqPane != rec.PaneID {
		// Allow only when the exact same bound session migrated to a restored pane.
		if rec.SessionID == "" || resolvedSess == "" || subtle.ConstantTimeCompare([]byte(rec.SessionID), []byte(resolvedSess)) != 1 {
			return &ApprovalError{
				Code:    errCodeSession,
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("审批令牌绑定窗格（%s）与当前调用窗格（%s）不一致，已拒绝跨会话使用", rec.PaneID, reqPane),
			}
		}
	}
	if rec.SessionID != "" {
		if resolvedSess == "" {
			return &ApprovalError{
				Code:    errCodeSession,
				Status:  http.StatusForbidden,
				Message: "approval token is bound to an explicit session; matching session_id or pane_id is required",
			}
		}
		if subtle.ConstantTimeCompare([]byte(rec.SessionID), []byte(resolvedSess)) != 1 {
			return &ApprovalError{
				Code:    errCodeSession,
				Status:  http.StatusForbidden,
				Message: "审批令牌绑定会话与当前会话不一致，已拒绝跨会话复用",
			}
		}
		return nil
	}
	if rec.PaneID != "" && reqPane != rec.PaneID {
		return &ApprovalError{
			Code:    errCodeSession,
			Status:  http.StatusForbidden,
			Message: fmt.Sprintf("审批令牌绑定窗格（%s）与当前调用窗格（%s）不一致，已拒绝跨会话使用", rec.PaneID, reqPane),
		}
	}
	if mode == approvalContextCheckConsume && reqSess != "" {
		return &ApprovalError{
			Code:    errCodeSession,
			Status:  http.StatusForbidden,
			Message: "approval token is not bound to the requested session_id",
		}
	}
	return nil
}

// reserveAnsweredDialog atomically claims a (paneID, dialogID) approval pair
// before forwarding keystrokes to an interactive ask-before-tool prompt,
// preventing concurrent double-submits and replay of already-answered prompts.
func (sp *Super) reserveAnsweredDialog(paneID, dialogID string) (func(), error) {
	if sp == nil || strings.TrimSpace(paneID) == "" || strings.TrimSpace(dialogID) == "" {
		return func() {}, nil
	}
	key := strings.TrimSpace(paneID) + "\x00" + strings.TrimSpace(dialogID)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	now := sp.now()
	if now.IsZero() {
		now = time.Now()
	}
	if sp.answeredDialogs == nil {
		sp.answeredDialogs = map[string]time.Time{}
	}
	if prevAt, exists := sp.answeredDialogs[key]; exists && now.Sub(prevAt) < answeredDialogReplayTTL {
		return nil, &ApprovalError{
			Code:    "approval_replayed",
			Status:  http.StatusConflict,
			Message: "该交互审批弹窗已处理，已拦截重复提交/重放",
		}
	}
	if len(sp.answeredDialogs) >= answeredDialogMaxKeep {
		cutoff := now.Add(-answeredDialogReplayTTL)
		for k, at := range sp.answeredDialogs {
			if at.Before(cutoff) {
				delete(sp.answeredDialogs, k)
			}
		}
	}
	sp.answeredDialogs[key] = now
	rolledBack := false
	return func() {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		if !rolledBack {
			rolledBack = true
			if at, ok := sp.answeredDialogs[key]; ok && at.Equal(now) {
				delete(sp.answeredDialogs, key)
			}
		}
	}, nil
}

const (
	defaultDelegateDecisionLabelZH = "就决定交给你了"
	defaultDelegateDecisionLabelEN = "Your call"
)

func normalizeDecisionOptionText(raw string) string {
	s := strings.NewReplacer("*", "", "_", "", "`", "", "~", "").Replace(raw)
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "「『\"'[]()（）【】.。!！?？:：;；…~～")
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func isDelegateDecisionOptionMatch(raw, customLabel string) bool {
	norm := normalizeDecisionOptionText(raw)
	if norm == "" {
		return false
	}
	if norm == normalizeDecisionOptionText(defaultDelegateDecisionLabelZH) ||
		norm == normalizeDecisionOptionText(defaultDelegateDecisionLabelEN) {
		return true
	}
	if custom := normalizeDecisionOptionText(customLabel); custom != "" && norm == custom {
		return true
	}
	return false
}

func entryHasExplicitExternalApproval(e *Entry) bool {
	if e == nil {
		return false
	}
	return strings.TrimSpace(e.ApprovalAction) != ""
}

func approvalTokenHasExplicitScope(rec *approvalToken) bool {
	if rec == nil {
		return false
	}
	return strings.TrimSpace(rec.Action) != "" ||
		strings.TrimSpace(rec.Target) != "" ||
		strings.TrimSpace(rec.PayloadSHA256) != "" ||
		len(rec.ApproveOpts) > 0
}

func (sp *Super) entryHasExternalApprovalLocked(e *Entry) bool {
	if e == nil {
		return false
	}
	if entryHasExplicitExternalApproval(e) {
		return true
	}
	if sp != nil {
		if approvalTokenHasExplicitScope(sp.findApprovalByEntryLocked(e.ID)) {
			return true
		}
		if e.Re != nil && strings.TrimSpace(e.Re.Entry) != "" {
			if ref := sp.findEntryLocked(e.Re.Entry); ref != nil {
				if entryHasExplicitExternalApproval(ref) || approvalTokenHasExplicitScope(sp.findApprovalByEntryLocked(ref.ID)) {
					return true
				}
			}
		}
	}
	return false
}

func (sp *Super) isDelegateDecisionLabelLocked(label string) bool {
	custom := ""
	if sp != nil && sp.st != nil {
		custom = sp.st.Settings.delegateDecisionLabel()
	}
	return isDelegateDecisionOptionMatch(label, custom)
}

var (
	declineExactOptions = map[string]bool{
		"no": true, "cancel": true, "skip": true, "ignore": true, "dismiss": true,
		"reject": true, "decline": true, "abort": true, "close": true, "drop": true,
		"pass": true, "nevermind": true, "never mind": true, "not now": true, "later": true,
		"don't send": true, "do not send": true, "don't reply": true, "do not reply": true,
		"don't post": true, "do not post": true, "don't comment": true, "do not comment": true,
		"view draft": true, "preview draft": true, "inspect draft": true,
		"取消": true, "拒绝": true, "驳回": true, "忽略": true, "跳过": true, "放弃": true,
		"关闭": true, "算了": true, "不用": true, "不用了": true, "停止": true, "终止": true,
		"不发": true, "不发送": true, "不回": true, "不回复": true, "不评论": true,
		"先不发": true, "先不回": true, "先不发送": true, "先不回复": true, "先不评论": true,
		"暂不": true, "暂不发": true, "暂不回": true, "暂不处理": true, "暂不发送": true, "暂不回复": true, "暂不评论": true,
		"别发": true, "不要发": true, "别回": true, "不要回": true,
		"再想想": true, "稍后": true, "查看草稿": true, "先看草稿": true,
	}
	declineLeadingENRe = regexp.MustCompile(`(?i)^(?:cancel|skip|ignore|dismiss|reject|decline|abort|view\s+draft|preview\s+draft|don't\s+(?:send|reply|post|comment)|do\s+not\s+(?:send|reply|post|comment)|no\b)(?:[\s:：,，.。!！—\-]|$)`)
	declineLeadingZH   = []string{
		"先不发", "先不回", "先不发送", "先不回复", "先不评论",
		"暂不发", "暂不回", "暂不处理", "暂不发送", "暂不回复", "暂不评论", "暂不",
		"不要发", "不要回", "别发", "别回", "不发送", "不回复", "不评论", "不发", "不回",
		"取消", "拒绝", "驳回", "忽略", "跳过", "放弃", "再想想", "查看草稿", "先看草稿",
	}
)

func isDeclineApprovalOption(label string) bool {
	s := strings.TrimSpace(stripMarkdownInline(label))
	if s == "" {
		return true
	}
	low := strings.ToLower(strings.TrimRight(s, ".。!！"))
	if declineExactOptions[low] {
		return true
	}
	if declineLeadingENRe.MatchString(low) {
		return true
	}
	for _, p := range declineLeadingZH {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

var approvalRecommendedSuffixRe = regexp.MustCompile(`(?i)\s*[（(]\s*(?:推荐|recommended)\s*[）)]\s*$`)

// stripApprovalRecommendedSuffix strips a common trailing "(Recommended)" or
// "（推荐）" annotation from an option label so `--approve-opt "确认发送"`
// matches `--opt "确认发送（推荐）"` (and vice versa) without weakening scope.
func stripApprovalRecommendedSuffix(s string) string {
	return strings.TrimSpace(approvalRecommendedSuffixRe.ReplaceAllString(strings.TrimSpace(s), ""))
}

// matchApprovalOption resolves raw against declared options, preferring an
// exact case-insensitive match and falling back to an unambiguous match after
// stripping trailing "（推荐）" / "(Recommended)" suffixes.
func matchApprovalOption(options []string, raw string) (string, bool) {
	label := strings.TrimSpace(raw)
	if label == "" {
		return "", false
	}
	for _, opt := range options {
		trimmed := strings.TrimSpace(opt)
		if trimmed != "" && strings.EqualFold(label, trimmed) {
			return trimmed, true
		}
	}
	base := stripApprovalRecommendedSuffix(label)
	if base == "" {
		return "", false
	}
	var matched string
	hits := 0
	for _, opt := range options {
		trimmed := strings.TrimSpace(opt)
		if trimmed == "" {
			continue
		}
		if optBase := stripApprovalRecommendedSuffix(trimmed); optBase != "" && strings.EqualFold(base, optBase) {
			matched = trimmed
			hits++
		}
	}
	if hits == 1 {
		return matched, true
	}
	return "", false
}

func containsApprovalOption(options []string, label string) bool {
	_, ok := matchApprovalOption(options, label)
	return ok
}

// activateApprovalOnPickLocked activates the pending approval token bound to
// entryID only when the human explicitly picks an approving option:
//   - when --approve-opt is bound, pickedLabel must match ApproveOpts;
//   - otherwise, simple 1-2 option cards allow only a non-declining first option;
//   - pre-upgrade in-flight scoped 3+ option cards without ApproveOpts remain
//     activatable on non-declining declared options (new scoped 3+ cards require
//     --approve-opt at publish time; unscoped 3+ cards always fail closed).
//
// Delegate-decision labels never activate an approval token. Any non-approving
// pick revokes the pending token. Caller holds sp.mu.
func (sp *Super) activateApprovalOnPickLocked(entryID, pickedLabel, triggerID string, now time.Time) (string, bool) {
	if sp == nil || entryID == "" {
		return "", false
	}
	rec := sp.findApprovalByEntryLocked(entryID)
	if rec == nil || rec.Status != approvalStatusPending {
		return "", false
	}
	if now.IsZero() {
		now = sp.now()
	}
	if strings.TrimSpace(rec.Action) == "" {
		// Pre-upgrade pending unscoped --opt card: never activate or inject a
		// new empty-action pseudo-token after the dual-track closure.
		rec.Status = approvalStatusRevoked
		sp.persistApprovalTokenLocked(rec)
		return "", false
	}
	if !rec.ExpiresAt.IsZero() && now.After(rec.ExpiresAt) {
		rec.Status = approvalStatusRevoked
		sp.persistApprovalTokenLocked(rec)
		return "", false
	}
	picked := strings.TrimSpace(pickedLabel)
	approved := false
	if picked != "" && !sp.isDelegateDecisionLabelLocked(picked) {
		switch {
		case len(rec.ApproveOpts) > 0:
			approved = containsApprovalOption(rec.ApproveOpts, picked)
		case len(rec.Options) == 1 || len(rec.Options) == 2:
			first := strings.TrimSpace(rec.Options[0])
			approved = first != "" && strings.EqualFold(first, picked) && !isDeclineApprovalOption(picked)
		case len(rec.Options) > 2 && approvalTokenHasExplicitScope(rec):
			approved = containsApprovalOption(rec.Options, picked) && !isDeclineApprovalOption(picked)
		}
	}
	rec.PickedOption = picked
	rec.TriggerID = strings.TrimSpace(triggerID)
	if !approved {
		rec.Status = approvalStatusRevoked
		sp.persistApprovalTokenLocked(rec)
		return "", false
	}
	rec.Status = approvalStatusActive
	rec.ActivatedAt = now
	rec.ExpiresAt = now.Add(approvalActiveTTL)
	sp.persistApprovalTokenLocked(rec)
	return rec.Token, true
}

// revokeApprovalForEntryLocked revokes any pending approval token bound to
// entryID (e.g. when the card is dismissed or superseded). Caller holds sp.mu.
func (sp *Super) revokeApprovalForEntryLocked(entryID string) {
	if sp == nil || entryID == "" {
		return
	}
	rec := sp.findApprovalByEntryLocked(entryID)
	if rec == nil || rec.Status != approvalStatusPending {
		return
	}
	rec.Status = approvalStatusRevoked
	sp.queueApprovalTokenWriteLocked(rec)
}

func (sp *Super) validateApprovalTokenLocked(rawToken, action, target, payloadSHA string, now time.Time) (*approvalToken, error) {
	tok := strings.TrimSpace(rawToken)
	if tok == "" {
		return nil, &ApprovalError{
			Code:    "approval_required",
			Status:  http.StatusForbidden,
			Message: "外发操作缺少有效审批令牌（approval_token）：请先用 `collie reply --opt \"确认发送\" --opt \"取消\"` 呈报草稿，待人类点选确认后，使用触发事件中的 `--confirm=<token>` 或 `--approval-token <token>` 执行",
		}
	}
	rec := sp.lookupApprovalTokenLocked(tok)
	if rec == nil {
		return nil, &ApprovalError{
			Code:    "approval_invalid",
			Status:  http.StatusForbidden,
			Message: "审批令牌无效或不存在，请先通过 `--opt` 卡片呈报草稿并由人类点选确认",
		}
	}
	allowedForgeTargets, isMultiForge := approvalForgeCommentTargetSet(rec)
	switch rec.Status {
	case approvalStatusPending:
		return nil, &ApprovalError{
			Code:    "approval_pending",
			Status:  http.StatusForbidden,
			Message: "审批令牌尚未激活：必须先由人类点选对应 `--opt` 选项触发确认事件后才能执行外发",
		}
	case approvalStatusRevoked:
		return nil, &ApprovalError{
			Code:    "approval_revoked",
			Status:  http.StatusForbidden,
			Message: "审批令牌已失效（对应选项已取消、被拒绝、已关闭或已被新卡片顶替），请重新呈报草稿确认",
		}
	case approvalStatusInFlight:
		if !isMultiForge {
			return nil, &ApprovalError{
				Code:    "approval_in_flight",
				Status:  http.StatusConflict,
				Message: "审批令牌正在执行外发中（防并发双发），请勿重复提交",
			}
		}
	case approvalStatusUsed:
		return nil, &ApprovalError{
			Code:    "approval_used",
			Status:  http.StatusForbidden,
			Message: "审批令牌已被使用（单次有效，不可重复复用），如需再次外发请重新请人类确认",
		}
	case approvalStatusActive:
		if !rec.ExpiresAt.IsZero() && now.After(rec.ExpiresAt) {
			if isMultiForge && len(rec.UsedTargets) > 0 && len(rec.InFlightTargets) == 0 {
				rec.Status = approvalStatusUsed
				_ = sp.persistApprovalTokenLocked(rec)
			}
			return nil, &ApprovalError{
				Code:    "approval_expired",
				Status:  http.StatusForbidden,
				Message: "审批令牌已过期，请重新通过 `--opt` 卡片呈报草稿请人类确认",
			}
		}
	default:
		return nil, &ApprovalError{
			Code:    "approval_invalid",
			Status:  http.StatusForbidden,
			Message: "审批令牌状态异常，已拒绝外发",
		}
	}
	if action == approvalActionPeerBroadcast {
		if rec.Action != approvalActionPeerBroadcast {
			return nil, &ApprovalError{
				Code:    "approval_scope_mismatch",
				Status:  http.StatusForbidden,
				Message: "狗友圈广播必须使用专门绑定 peer_broadcast 的批量审批令牌",
			}
		}
		if strings.TrimSpace(rec.Target) == "" || !strings.EqualFold(strings.TrimSpace(rec.Target), strings.TrimSpace(target)) {
			return nil, &ApprovalError{
				Code:    "approval_target_mismatch",
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("广播审批令牌绑定的目标（%s）与当前目标（%s）不一致", rec.Target, target),
			}
		}
		psha := strings.TrimSpace(payloadSHA)
		if rec.PayloadSHA256 == "" || psha == "" || subtle.ConstantTimeCompare([]byte(rec.PayloadSHA256), []byte(psha)) != 1 {
			return nil, &ApprovalError{
				Code:    "approval_payload_mismatch",
				Status:  http.StatusForbidden,
				Message: "广播审批令牌锁定的成员名单或正文哈希（payload_sha256）与当前广播不一致，请重新呈报批审卡确认",
			}
		}
		return rec, nil
	}
	if isMultiForge {
		if action != "" && action != approvalActionForgeComment {
			return nil, &ApprovalError{
				Code:    "approval_scope_mismatch",
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("审批令牌仅限 %s 操作，不能用于 %s", rec.Action, action),
			}
		}
		if len(allowedForgeTargets) < 2 {
			return nil, &ApprovalError{
				Code:    "approval_target_mismatch",
				Status:  http.StatusForbidden,
				Message: "多目标审批令牌目标列表无效，已拒绝外发",
			}
		}
		canonTarget, ok := normalizeForgeCommentTargetKey(target)
		if !ok || !slices.Contains(allowedForgeTargets, canonTarget) {
			return nil, &ApprovalError{
				Code:    "approval_target_mismatch",
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("审批令牌绑定的目标集合（%s）不包含当前外发目标（%s）", rec.Target, target),
			}
		}
		if slices.Contains(rec.UsedTargets, canonTarget) {
			return nil, &ApprovalError{
				Code:    "approval_used",
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("审批令牌中的目标（%s）已核销（每个目标至多一次），不可重复提交", canonTarget),
			}
		}
		if slices.Contains(rec.InFlightTargets, canonTarget) || rec.Status == approvalStatusInFlight {
			return nil, &ApprovalError{
				Code:    "approval_in_flight",
				Status:  http.StatusConflict,
				Message: fmt.Sprintf("审批令牌中的目标（%s）正在执行外发中（防并发双发），请勿重复提交", canonTarget),
			}
		}
		// Multi-target forge_comment cards do not require --approval-payload-sha256
		// (so distinct comment bodies per PR/MR are never blocked), while still
		// enforcing byte-level SHA-256 verification whenever explicitly bound.
		if rec.PayloadSHA256 != "" {
			psha := strings.TrimSpace(payloadSHA)
			if psha == "" || subtle.ConstantTimeCompare([]byte(rec.PayloadSHA256), []byte(psha)) != 1 {
				return nil, &ApprovalError{
					Code:    "approval_payload_mismatch",
					Status:  http.StatusForbidden,
					Message: "审批令牌绑定了正文哈希（payload_sha256），外发正文与已确认内容不一致或未提供正文校验",
				}
			}
		}
		return rec, nil
	}
	if strings.TrimSpace(rec.Action) == "" {
		if !sp.allowLegacyEmptyActionApprovalLocked(rec, now) {
			return nil, &ApprovalError{
				Code:    "approval_scope_mismatch",
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("审批令牌缺少显式审批动作（action），不能用于 %s，请使用带 --approval-action %s 的审批卡重新确认", orStr(action, "外发"), orStr(action, "<action>")),
			}
		}
		log.Printf("approval: accepting pre-upgrade legacy empty-action token %s for %s within transition window", rec.Token, action)
	} else if action != "" && rec.Action != action {
		return nil, &ApprovalError{
			Code:    "approval_scope_mismatch",
			Status:  http.StatusForbidden,
			Message: fmt.Sprintf("审批令牌仅限 %s 操作，不能用于 %s", rec.Action, action),
		}
	}
	if rec.Target != "" && target != "" {
		recTargetNorm := strings.TrimSpace(rec.Target)
		reqTargetNorm := strings.TrimSpace(target)
		if rec.Action == approvalActionForgeComment {
			if c, ok := normalizeForgeCommentTargetKey(recTargetNorm); ok {
				recTargetNorm = c
			}
			if c, ok := normalizeForgeCommentTargetKey(reqTargetNorm); ok {
				reqTargetNorm = c
			}
		}
		if !strings.EqualFold(recTargetNorm, reqTargetNorm) {
			return nil, &ApprovalError{
				Code:    "approval_target_mismatch",
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("审批令牌绑定的目标（%s）与当前外发目标（%s）不一致", rec.Target, target),
			}
		}
	}
	if rec.PayloadSHA256 != "" {
		psha := strings.TrimSpace(payloadSHA)
		if psha == "" || subtle.ConstantTimeCompare([]byte(rec.PayloadSHA256), []byte(psha)) != 1 {
			return nil, &ApprovalError{
				Code:    "approval_payload_mismatch",
				Status:  http.StatusForbidden,
				Message: "审批令牌绑定了正文哈希（payload_sha256），外发正文与已确认内容不一致或未提供正文校验",
			}
		}
	}
	return rec, nil
}

// validateApprovalToken checks whether rawToken is an active, unexpired,
// scope-matching approval token without consuming it yet (used before pre-flight
// parameter validation). Tokens bound to a payload_sha256 fail closed here;
// callers with outbound payload bytes use validateApprovalTokenWithPayload.
func (sp *Super) validateApprovalToken(rawToken, action, target string) error {
	return sp.validateApprovalTokenWithPayload(rawToken, action, target, "")
}

// validateApprovalTokenWithPayload checks whether rawToken is an active,
// unexpired, scope-matching approval token. By default tokens authorize
// action+target; byte-level payload_sha256 verification runs only when the
// card explicitly bound approval_payload_sha256.
func (sp *Super) validateApprovalTokenWithPayload(rawToken, action, target, payloadSHA string) error {
	return sp.validateApprovalTokenWithContext(rawToken, action, target, payloadSHA, approvalContext{})
}

func (sp *Super) validateApprovalTokenWithContext(rawToken, action, target, payloadSHA string, actx approvalContext) error {
	if sp == nil {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	rec, err := sp.validateApprovalTokenLocked(rawToken, action, target, payloadSHA, sp.now())
	if err != nil {
		return err
	}
	return sp.verifyApprovalContextLocked(rec, actx, approvalContextCheckUse)
}

// approvalLease represents an exclusive two-phase execution lease on an active
// approval token (active -> in_flight). Callers MUST Commit() once the external
// write succeeds (in_flight -> used), or Release() if pre-flight checks or
// delivery fail before the write succeeds (in_flight -> active). Calling
// Release() after Commit() is a safe no-op, so callers can `defer lease.Release()`.
type approvalLease struct {
	sp             *Super
	token          string
	action         string
	target         string
	allowedTargets []string
	settled        bool
}

// acquireApprovalLease atomically transitions an active approval token into
// in_flight to prevent concurrent double-sends while allowing automatic
// rollback to active if delivery fails.
func (sp *Super) acquireApprovalLease(rawToken, action, target string) (*approvalLease, error) {
	return sp.acquireApprovalLeaseWithPayload(rawToken, action, target, "")
}

func (sp *Super) acquireApprovalLeaseWithPayload(rawToken, action, target, payloadSHA string) (*approvalLease, error) {
	return sp.acquireApprovalLeaseWithContext(rawToken, action, target, payloadSHA, approvalContext{})
}

func (sp *Super) acquireApprovalLeaseWithContext(rawToken, action, target, payloadSHA string, actx approvalContext) (*approvalLease, error) {
	if sp == nil {
		return nil, nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	now := sp.now()
	rec, err := sp.validateApprovalTokenLocked(rawToken, action, target, payloadSHA, now)
	if err != nil {
		return nil, err
	}
	if err := sp.verifyApprovalContextLocked(rec, actx, approvalContextCheckUse); err != nil {
		return nil, err
	}
	if allowedForgeTargets, isMultiForge := approvalForgeCommentTargetSet(rec); isMultiForge {
		canonTarget, ok := normalizeForgeCommentTargetKey(target)
		if !ok || len(allowedForgeTargets) < 2 || !slices.Contains(allowedForgeTargets, canonTarget) {
			return nil, &ApprovalError{
				Code:    "approval_target_mismatch",
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("审批令牌绑定的目标集合（%s）不包含当前外发目标（%s）", rec.Target, target),
			}
		}
		if sp.db != nil {
			nowUnix := now.Unix()
			tx, err := sp.db.Begin()
			if err != nil {
				return nil, fmt.Errorf("begin approval lease tx: %w", err)
			}
			defer tx.Rollback()
			var curStatus, curUsedJSON, curInFlightJSON string
			var curExpires int64
			if err := tx.QueryRow(`SELECT status, expires_at, used_targets, in_flight_targets FROM approval_tokens WHERE token = ?`, rec.Token).Scan(&curStatus, &curExpires, &curUsedJSON, &curInFlightJSON); err != nil {
				return nil, fmt.Errorf("read approval lease row: %w", err)
			}
			var curUsed, curInFlight []string
			if strings.TrimSpace(curUsedJSON) != "" {
				_ = json.Unmarshal([]byte(curUsedJSON), &curUsed)
			}
			if strings.TrimSpace(curInFlightJSON) != "" {
				_ = json.Unmarshal([]byte(curInFlightJSON), &curInFlight)
			}
			if slices.Contains(curUsed, canonTarget) {
				rec.UsedTargets = curUsed
				rec.InFlightTargets = curInFlight
				return nil, &ApprovalError{
					Code:    "approval_used",
					Status:  http.StatusForbidden,
					Message: fmt.Sprintf("审批令牌中的目标（%s）已核销（每个目标至多一次），不可重复提交", canonTarget),
				}
			}
			if slices.Contains(curInFlight, canonTarget) {
				rec.UsedTargets = curUsed
				rec.InFlightTargets = curInFlight
				return nil, &ApprovalError{
					Code:    "approval_in_flight",
					Status:  http.StatusConflict,
					Message: fmt.Sprintf("审批令牌中的目标（%s）正在执行外发中（防并发双发），请勿重复提交", canonTarget),
				}
			}
			if curStatus != approvalStatusActive || (curExpires > 0 && nowUnix > curExpires) {
				delete(sp.approvalTokens, rec.Token)
				switch curStatus {
				case approvalStatusInFlight:
					return nil, &ApprovalError{
						Code:    "approval_in_flight",
						Status:  http.StatusConflict,
						Message: "审批令牌正在执行外发中（防并发双发），请勿重复提交",
					}
				case approvalStatusRevoked:
					return nil, &ApprovalError{
						Code:    "approval_revoked",
						Status:  http.StatusForbidden,
						Message: "审批令牌已失效（对应选项已取消、被拒绝、已关闭或已被新卡片顶替），请重新呈报草稿确认",
					}
				case approvalStatusActive:
					if curExpires > 0 && nowUnix > curExpires {
						if len(curUsed) > 0 && len(curInFlight) == 0 {
							_, _ = tx.Exec(`UPDATE approval_tokens SET status = ? WHERE token = ? AND status = ?`, approvalStatusUsed, rec.Token, approvalStatusActive)
							_ = tx.Commit()
						}
						return nil, &ApprovalError{
							Code:    "approval_expired",
							Status:  http.StatusForbidden,
							Message: "审批令牌已过期，请重新通过 `--opt` 卡片呈报草稿请人类确认",
						}
					}
				}
				return nil, &ApprovalError{
					Code:    "approval_used",
					Status:  http.StatusForbidden,
					Message: "审批令牌已被使用（单次有效，不可重复复用），如需再次外发请重新请人类确认",
				}
			}
			nextInFlight := appendUniqueApprovalTarget(curInFlight, canonTarget)
			hasRemainingIdle := false
			for _, t := range allowedForgeTargets {
				if slices.Contains(curUsed, t) || slices.Contains(nextInFlight, t) {
					continue
				}
				hasRemainingIdle = true
				break
			}
			nextStatus := approvalStatusActive
			if !hasRemainingIdle {
				nextStatus = approvalStatusInFlight
			}
			// Always persist in_flight_targets into SQLite (even when
			// hasRemainingIdle==true) using CAS on status + in_flight_targets so a
			// crash/restart between PostComment and Commit cannot reopen replay.
			nextInFlightJSON := marshalApprovalUsedTargets(nextInFlight)
			res, err := tx.Exec(`
				UPDATE approval_tokens
				SET status = ?, in_flight_targets = ?
				WHERE token = ? AND status = ? AND in_flight_targets = ? AND (expires_at = 0 OR expires_at >= ?)
			`, nextStatus, nextInFlightJSON, rec.Token, approvalStatusActive, curInFlightJSON, nowUnix)
			if err != nil {
				return nil, fmt.Errorf("acquire multi-target approval lease: %w", err)
			}
			n, err := res.RowsAffected()
			if err != nil || n != 1 {
				delete(sp.approvalTokens, rec.Token)
				return nil, &ApprovalError{
					Code:    "approval_in_flight",
					Status:  http.StatusConflict,
					Message: "审批令牌正在执行外发中（防并发双发），请勿重复提交",
				}
			}
			if err := tx.Commit(); err != nil {
				return nil, fmt.Errorf("commit multi-target approval lease tx: %w", err)
			}
			rec.UsedTargets = curUsed
			rec.InFlightTargets = nextInFlight
			rec.Status = nextStatus
		} else {
			nextInFlight := appendUniqueApprovalTarget(rec.InFlightTargets, canonTarget)
			hasRemainingIdle := false
			for _, t := range allowedForgeTargets {
				if slices.Contains(rec.UsedTargets, t) || slices.Contains(nextInFlight, t) {
					continue
				}
				hasRemainingIdle = true
				break
			}
			rec.InFlightTargets = nextInFlight
			if !hasRemainingIdle {
				rec.Status = approvalStatusInFlight
			} else {
				rec.Status = approvalStatusActive
			}
		}
		return &approvalLease{
			sp:             sp,
			token:          rec.Token,
			action:         action,
			target:         canonTarget,
			allowedTargets: slices.Clone(allowedForgeTargets),
		}, nil
	}
	usedTarget := strings.TrimSpace(target)
	if sp.db != nil {
		nowUnix := now.Unix()
		tx, err := sp.db.Begin()
		if err != nil {
			return nil, fmt.Errorf("begin approval lease tx: %w", err)
		}
		defer tx.Rollback()
		res, err := tx.Exec(`
			UPDATE approval_tokens
			SET status = ?
			WHERE token = ? AND status = ? AND (expires_at = 0 OR expires_at >= ?)
		`, approvalStatusInFlight, rec.Token, approvalStatusActive, nowUnix)
		if err != nil {
			return nil, fmt.Errorf("acquire approval lease: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, fmt.Errorf("check approval lease rows: %w", err)
		}
		if n != 1 {
			var curStatus string
			var curExpires int64
			_ = tx.QueryRow(`SELECT status, expires_at FROM approval_tokens WHERE token = ?`, rec.Token).Scan(&curStatus, &curExpires)
			delete(sp.approvalTokens, rec.Token)
			switch curStatus {
			case approvalStatusInFlight:
				return nil, &ApprovalError{
					Code:    "approval_in_flight",
					Status:  http.StatusConflict,
					Message: "审批令牌正在执行外发中（防并发双发），请勿重复提交",
				}
			case approvalStatusRevoked:
				return nil, &ApprovalError{
					Code:    "approval_revoked",
					Status:  http.StatusForbidden,
					Message: "审批令牌已失效（对应选项已取消、被拒绝、已关闭或已被新卡片顶替），请重新呈报草稿确认",
				}
			case approvalStatusActive:
				if curExpires > 0 && nowUnix > curExpires {
					return nil, &ApprovalError{
						Code:    "approval_expired",
						Status:  http.StatusForbidden,
						Message: "审批令牌已过期，请重新通过 `--opt` 卡片呈报草稿请人类确认",
					}
				}
			}
			return nil, &ApprovalError{
				Code:    "approval_used",
				Status:  http.StatusForbidden,
				Message: "审批令牌已被使用（单次有效，不可重复复用），如需再次外发请重新请人类确认",
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit approval lease tx: %w", err)
		}
	}
	rec.Status = approvalStatusInFlight
	return &approvalLease{
		sp:     sp,
		token:  rec.Token,
		action: action,
		target: usedTarget,
	}, nil
}

// Commit finalizes a leased approval token as permanently used after the
// external write has succeeded (in_flight -> used, or for multi-target
// forge_comment cards: records l.target in used_targets and marks status=used
// once all approved targets are redeemed or expired). Once external delivery
// has succeeded, Commit never rolls the token back.
func (l *approvalLease) Commit() error {
	if l == nil || l.sp == nil {
		return nil
	}
	sp := l.sp
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if l.settled {
		return nil
	}
	l.settled = true
	now := sp.now()
	if len(l.allowedTargets) > 1 {
		rec := sp.lookupApprovalTokenLocked(l.token)
		var baseUsed, baseInFlight []string
		var expiresAt time.Time
		if rec != nil {
			baseUsed = rec.UsedTargets
			baseInFlight = rec.InFlightTargets
			expiresAt = rec.ExpiresAt
		}
		if sp.db != nil {
			tx, err := sp.db.Begin()
			if err != nil {
				return fmt.Errorf("begin commit multi-target approval lease: %w", err)
			}
			defer tx.Rollback()
			var dbUsedJSON, dbInFlightJSON string
			var dbExpires int64
			if err := tx.QueryRow(`SELECT expires_at, used_targets, in_flight_targets FROM approval_tokens WHERE token = ?`, l.token).Scan(&dbExpires, &dbUsedJSON, &dbInFlightJSON); err != nil {
				return fmt.Errorf("read commit multi-target approval lease: %w", err)
			}
			baseUsed = nil
			baseInFlight = nil
			if strings.TrimSpace(dbUsedJSON) != "" {
				_ = json.Unmarshal([]byte(dbUsedJSON), &baseUsed)
			}
			if strings.TrimSpace(dbInFlightJSON) != "" {
				_ = json.Unmarshal([]byte(dbInFlightJSON), &baseInFlight)
			}
			if dbExpires > 0 {
				expiresAt = time.Unix(dbExpires, 0)
			}
			nextUsed := appendUniqueApprovalTarget(baseUsed, l.target)
			nextInFlight := removeApprovalTarget(baseInFlight, l.target)
			allUsed := true
			hasRemainingIdle := false
			for _, t := range l.allowedTargets {
				if !slices.Contains(nextUsed, t) {
					allUsed = false
					if !slices.Contains(nextInFlight, t) {
						hasRemainingIdle = true
					}
				}
			}
			expired := !expiresAt.IsZero() && now.After(expiresAt)
			nextStatus := approvalStatusActive
			switch {
			case allUsed || (expired && len(nextInFlight) == 0):
				nextStatus = approvalStatusUsed
			case !hasRemainingIdle:
				nextStatus = approvalStatusInFlight
			}
			if _, err := tx.Exec(`
				UPDATE approval_tokens
				SET status = ?, used_at = ?, used_action = ?, used_target = ?, used_targets = ?, in_flight_targets = ?
				WHERE token = ? AND status IN (?, ?)
			`, nextStatus, now.Unix(), l.action, l.target, marshalApprovalUsedTargets(nextUsed), marshalApprovalUsedTargets(nextInFlight), l.token, approvalStatusActive, approvalStatusInFlight); err != nil {
				return fmt.Errorf("commit multi-target approval lease: %w", err)
			}
			if err := tx.Commit(); err != nil {
				return fmt.Errorf("commit multi-target approval lease tx: %w", err)
			}
			if rec != nil {
				rec.Status = nextStatus
				rec.UsedAt = now
				rec.UsedAction = l.action
				rec.UsedTarget = l.target
				rec.UsedTargets = nextUsed
				rec.InFlightTargets = nextInFlight
			}
			return nil
		}
		nextUsed := appendUniqueApprovalTarget(baseUsed, l.target)
		nextInFlight := removeApprovalTarget(baseInFlight, l.target)
		allUsed := true
		hasRemainingIdle := false
		for _, t := range l.allowedTargets {
			if !slices.Contains(nextUsed, t) {
				allUsed = false
				if !slices.Contains(nextInFlight, t) {
					hasRemainingIdle = true
				}
			}
		}
		expired := !expiresAt.IsZero() && now.After(expiresAt)
		nextStatus := approvalStatusActive
		switch {
		case allUsed || (expired && len(nextInFlight) == 0):
			nextStatus = approvalStatusUsed
		case !hasRemainingIdle:
			nextStatus = approvalStatusInFlight
		}
		if rec != nil {
			rec.Status = nextStatus
			rec.UsedAt = now
			rec.UsedAction = l.action
			rec.UsedTarget = l.target
			rec.UsedTargets = nextUsed
			rec.InFlightTargets = nextInFlight
		}
		return nil
	}
	var dbErr error
	if sp.db != nil {
		_, dbErr = sp.db.Exec(`
			UPDATE approval_tokens
			SET status = ?, used_at = ?, used_action = ?, used_target = ?
			WHERE token = ? AND status = ?
		`, approvalStatusUsed, now.Unix(), l.action, l.target, l.token, approvalStatusInFlight)
	}
	if rec := sp.approvalTokens[l.token]; rec != nil {
		rec.Status = approvalStatusUsed
		rec.UsedAt = now
		rec.UsedAction = l.action
		rec.UsedTarget = l.target
	}
	if dbErr != nil {
		return fmt.Errorf("commit approval lease: %w", dbErr)
	}
	return nil
}

// Release rolls an uncommitted in_flight lease back to active so transient
// pre-flight or delivery failures do not burn the human's approval token.
// Calling Release after Commit (or multiple times) is a safe no-op.
func (l *approvalLease) Release() error {
	if l == nil || l.sp == nil {
		return nil
	}
	sp := l.sp
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if l.settled {
		return nil
	}
	l.settled = true
	if len(l.allowedTargets) > 1 {
		rec := sp.lookupApprovalTokenLocked(l.token)
		if sp.db != nil {
			tx, err := sp.db.Begin()
			if err != nil {
				delete(sp.approvalTokens, l.token)
				return fmt.Errorf("begin release multi-target approval lease: %w", err)
			}
			defer tx.Rollback()
			var dbUsedJSON, dbInFlightJSON string
			var dbExpires int64
			if err := tx.QueryRow(`SELECT expires_at, used_targets, in_flight_targets FROM approval_tokens WHERE token = ?`, l.token).Scan(&dbExpires, &dbUsedJSON, &dbInFlightJSON); err != nil {
				delete(sp.approvalTokens, l.token)
				return fmt.Errorf("read release multi-target approval lease: %w", err)
			}
			var curUsed, curInFlight []string
			if strings.TrimSpace(dbUsedJSON) != "" {
				_ = json.Unmarshal([]byte(dbUsedJSON), &curUsed)
			}
			if strings.TrimSpace(dbInFlightJSON) != "" {
				_ = json.Unmarshal([]byte(dbInFlightJSON), &curInFlight)
			}
			nextInFlight := removeApprovalTarget(curInFlight, l.target)
			nextStatus := approvalStatusActive
			if dbExpires > 0 && sp.now().After(time.Unix(dbExpires, 0)) && len(curUsed) > 0 && len(nextInFlight) == 0 {
				nextStatus = approvalStatusUsed
			}
			if _, err := tx.Exec(`
				UPDATE approval_tokens
				SET status = ?, in_flight_targets = ?
				WHERE token = ? AND status IN (?, ?)
			`, nextStatus, marshalApprovalUsedTargets(nextInFlight), l.token, approvalStatusActive, approvalStatusInFlight); err != nil {
				delete(sp.approvalTokens, l.token)
				return fmt.Errorf("release multi-target approval lease: %w", err)
			}
			if err := tx.Commit(); err != nil {
				delete(sp.approvalTokens, l.token)
				return fmt.Errorf("commit release multi-target approval lease: %w", err)
			}
			if rec != nil && (rec.Status == approvalStatusInFlight || rec.Status == approvalStatusActive) {
				rec.Status = nextStatus
				rec.UsedTargets = curUsed
				rec.InFlightTargets = nextInFlight
			}
			return nil
		}
		if rec != nil {
			rec.InFlightTargets = removeApprovalTarget(rec.InFlightTargets, l.target)
			nextStatus := approvalStatusActive
			if !rec.ExpiresAt.IsZero() && sp.now().After(rec.ExpiresAt) && len(rec.UsedTargets) > 0 && len(rec.InFlightTargets) == 0 {
				nextStatus = approvalStatusUsed
			}
			if rec.Status == approvalStatusInFlight || rec.Status == approvalStatusActive {
				rec.Status = nextStatus
			}
		}
		return nil
	}
	if sp.db != nil {
		if _, err := sp.db.Exec(`
			UPDATE approval_tokens
			SET status = ?
			WHERE token = ? AND status = ?
		`, approvalStatusActive, l.token, approvalStatusInFlight); err != nil {
			delete(sp.approvalTokens, l.token)
			return fmt.Errorf("release approval lease: %w", err)
		}
	}
	if rec := sp.approvalTokens[l.token]; rec != nil && rec.Status == approvalStatusInFlight {
		rec.Status = approvalStatusActive
	}
	return nil
}

// consumeApprovalToken atomically validates and marks rawToken as used via the
// two-phase lease helpers so each human-approved token can authorize at most
// one external write operation.
func (sp *Super) consumeApprovalToken(rawToken, action, target string) error {
	lease, err := sp.acquireApprovalLease(rawToken, action, target)
	if err != nil {
		return err
	}
	if err := lease.Commit(); err != nil {
		return err
	}
	return nil
}

func validateStrictApprovalRecord(rec *approvalToken, action, target, payloadSHA string, now time.Time) error {
	if rec == nil {
		return &ApprovalError{
			Code:    "not_found",
			Status:  http.StatusForbidden,
			Message: "approval token not found",
		}
	}
	switch rec.Status {
	case approvalStatusPending:
		if !rec.ExpiresAt.IsZero() && now.After(rec.ExpiresAt) {
			return &ApprovalError{
				Code:    "expired",
				Status:  http.StatusForbidden,
				Message: "approval token has expired",
			}
		}
		return &ApprovalError{
			Code:    "pending",
			Status:  http.StatusForbidden,
			Message: "approval token is pending human confirmation",
		}
	case approvalStatusInFlight:
		return &ApprovalError{
			Code:    "in_flight",
			Status:  http.StatusConflict,
			Message: "approval token is currently in flight",
		}
	case approvalStatusUsed:
		return &ApprovalError{
			Code:    "already_used",
			Status:  http.StatusConflict,
			Message: "approval token has already been used",
		}
	case approvalStatusRevoked:
		return &ApprovalError{
			Code:    "revoked",
			Status:  http.StatusForbidden,
			Message: "approval token has been revoked",
		}
	case approvalStatusActive:
		if !rec.ExpiresAt.IsZero() && now.After(rec.ExpiresAt) {
			return &ApprovalError{
				Code:    "expired",
				Status:  http.StatusForbidden,
				Message: "approval token has expired",
			}
		}
	default:
		return &ApprovalError{
			Code:    "not_found",
			Status:  http.StatusForbidden,
			Message: "approval token not found",
		}
	}
	if rec.Action == "" || rec.Action != action {
		return &ApprovalError{
			Code:    "action_mismatch",
			Status:  http.StatusForbidden,
			Message: fmt.Sprintf("approval token action %q does not match requested action %q", rec.Action, action),
		}
	}
	if allowedForgeTargets, isMultiForge := approvalForgeCommentTargetSet(rec); isMultiForge {
		canonTarget, ok := normalizeForgeCommentTargetKey(target)
		if !ok || len(allowedForgeTargets) < 2 || !slices.Contains(allowedForgeTargets, canonTarget) {
			return &ApprovalError{
				Code:    "target_mismatch",
				Status:  http.StatusForbidden,
				Message: "approval token target does not match requested target",
			}
		}
		if slices.Contains(rec.UsedTargets, canonTarget) {
			return &ApprovalError{
				Code:    "already_used",
				Status:  http.StatusConflict,
				Message: "approval token target has already been used",
			}
		}
		if slices.Contains(rec.InFlightTargets, canonTarget) {
			return &ApprovalError{
				Code:    "in_flight",
				Status:  http.StatusConflict,
				Message: "approval token target is currently in flight",
			}
		}
	} else {
		recTarget := rec.Target
		reqTarget := target
		if rec.Action == approvalActionForgeComment {
			if c, ok := normalizeForgeCommentTargetKey(recTarget); ok {
				recTarget = c
			}
			if c, ok := normalizeForgeCommentTargetKey(reqTarget); ok {
				reqTarget = c
			}
		}
		if reqTarget != recTarget {
			return &ApprovalError{
				Code:    "target_mismatch",
				Status:  http.StatusForbidden,
				Message: "approval token target does not match requested target",
			}
		}
	}
	if subtle.ConstantTimeCompare([]byte(rec.PayloadSHA256), []byte(payloadSHA)) != 1 {
		return &ApprovalError{
			Code:    "payload_mismatch",
			Status:  http.StatusForbidden,
			Message: "approval token payload_sha256 does not match requested payload_sha256",
		}
	}
	return nil
}

// consumeApprovalTokenStrict verifies and atomically consumes an activated
// approval token in a single SQLite transaction (UPDATE ... WHERE token=? AND
// status='active' with RowsAffected == 1), returning structured errors for
// external plugins via POST /api/super/approvals/consume.
func (sp *Super) consumeApprovalTokenStrict(rawToken, rawAction, rawTarget, rawPayloadSHA256 string) (*approvalConsumeResult, error) {
	return sp.consumeApprovalTokenStrictWithContext(rawToken, rawAction, rawTarget, rawPayloadSHA256, approvalContext{})
}

func (sp *Super) consumeApprovalTokenStrictWithContext(rawToken, rawAction, rawTarget, rawPayloadSHA256 string, actx approvalContext) (*approvalConsumeResult, error) {
	tok := strings.TrimSpace(rawToken)
	if tok == "" {
		return nil, &ApprovalError{
			Code:    "invalid_request",
			Status:  http.StatusBadRequest,
			Message: "token is required",
		}
	}
	action := strings.TrimSpace(rawAction)
	if action == "" {
		return nil, &ApprovalError{
			Code:    "invalid_request",
			Status:  http.StatusBadRequest,
			Message: "action is required",
		}
	}
	target := strings.TrimSpace(rawTarget)
	payloadSHA := strings.TrimSpace(rawPayloadSHA256)
	if sp == nil {
		return nil, &ApprovalError{
			Code:    "service_unavailable",
			Status:  http.StatusServiceUnavailable,
			Message: "approval store not ready",
		}
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()
	now := sp.now()
	nowUnix := now.Unix()
	consumedAt := time.Unix(nowUnix, 0).UTC()

	if sp.db != nil {
		sp.ensureApprovalTokensLoadedLocked()
		tx, err := beginWriteTx(sp.db)
		if err != nil {
			return nil, &ApprovalError{
				Code:    "internal_error",
				Status:  http.StatusInternalServerError,
				Message: "failed to begin approval consume transaction",
			}
		}
		defer tx.Rollback()

		row := tx.QueryRow(`SELECT `+approvalTokenSelectCols+` FROM approval_tokens WHERE token = ?`, tok)
		rec, err := scanApprovalTokenRowErr(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				rec = nil
			} else {
				return nil, &ApprovalError{
					Code:    "internal_error",
					Status:  http.StatusInternalServerError,
					Message: "failed to read approval token",
				}
			}
		}
		if rec != nil {
			if err := sp.verifyApprovalContextLocked(rec, actx, approvalContextCheckConsume); err != nil {
				return nil, err
			}
		}
		if err := validateStrictApprovalRecord(rec, action, target, payloadSHA, now); err != nil {
			return nil, err
		}
		if allowedForgeTargets, isMultiForge := approvalForgeCommentTargetSet(rec); isMultiForge {
			canonTarget, _ := normalizeForgeCommentTargetKey(target)
			if slices.Contains(rec.InFlightTargets, canonTarget) {
				return nil, &ApprovalError{
					Code:    "in_flight",
					Status:  http.StatusConflict,
					Message: "approval token target is currently in flight",
				}
			}
			nextUsed := appendUniqueApprovalTarget(rec.UsedTargets, canonTarget)
			allUsed := true
			hasRemainingIdle := false
			for _, t := range allowedForgeTargets {
				if !slices.Contains(nextUsed, t) {
					allUsed = false
					if !slices.Contains(rec.InFlightTargets, t) {
						hasRemainingIdle = true
					}
				}
			}
			nextStatus := approvalStatusActive
			if allUsed {
				nextStatus = approvalStatusUsed
			} else if !hasRemainingIdle {
				nextStatus = approvalStatusInFlight
			}
			usedTargetsJSON := marshalApprovalUsedTargets(nextUsed)
			res, err := tx.Exec(`
				UPDATE approval_tokens
				SET status = ?, used_at = ?, used_action = ?, used_target = ?, used_targets = ?
				WHERE token = ? AND status = ? AND in_flight_targets = ? AND (expires_at = 0 OR expires_at >= ?)
			`, nextStatus, nowUnix, action, canonTarget, usedTargetsJSON, rec.Token, approvalStatusActive, marshalApprovalUsedTargets(rec.InFlightTargets), nowUnix)
			if err != nil {
				return nil, &ApprovalError{
					Code:    "internal_error",
					Status:  http.StatusInternalServerError,
					Message: "failed to consume approval token",
				}
			}
			n, err := res.RowsAffected()
			if err != nil || n != 1 {
				delete(sp.approvalTokens, rec.Token)
				return nil, &ApprovalError{
					Code:    "already_used",
					Status:  http.StatusConflict,
					Message: "approval token has already been used",
				}
			}
			if err := tx.Commit(); err != nil {
				return nil, &ApprovalError{
					Code:    "internal_error",
					Status:  http.StatusInternalServerError,
					Message: "failed to commit approval token consumption",
				}
			}
			rec.Status = nextStatus
			rec.UsedAt = consumedAt
			rec.UsedAction = action
			rec.UsedTarget = canonTarget
			rec.UsedTargets = nextUsed
			sp.approvalTokens[rec.Token] = rec
			return &approvalConsumeResult{
				Token:         rec.Token,
				Action:        rec.Action,
				Target:        canonTarget,
				PayloadSHA256: rec.PayloadSHA256,
				SessionID:     rec.SessionID,
				PaneID:        rec.PaneID,
				ConsumedAt:    consumedAt,
			}, nil
		}
		usedTarget := target
		if rec.Action == approvalActionForgeComment {
			if c, ok := normalizeForgeCommentTargetKey(usedTarget); ok {
				usedTarget = c
			}
		}
		res, err := tx.Exec(`
			UPDATE approval_tokens
			SET status = ?, used_at = ?, used_action = ?, used_target = ?
			WHERE token = ? AND status = ? AND (expires_at = 0 OR expires_at >= ?)
		`, approvalStatusUsed, nowUnix, action, usedTarget, rec.Token, approvalStatusActive, nowUnix)
		if err != nil {
			return nil, &ApprovalError{
				Code:    "internal_error",
				Status:  http.StatusInternalServerError,
				Message: "failed to consume approval token",
			}
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, &ApprovalError{
				Code:    "internal_error",
				Status:  http.StatusInternalServerError,
				Message: "failed to verify approval token consumption",
			}
		}
		if n != 1 {
			var curStatus string
			_ = tx.QueryRow(`SELECT status FROM approval_tokens WHERE token = ?`, rec.Token).Scan(&curStatus)
			delete(sp.approvalTokens, rec.Token)
			if curStatus == approvalStatusInFlight {
				return nil, &ApprovalError{
					Code:    "in_flight",
					Status:  http.StatusConflict,
					Message: "approval token is currently in flight",
				}
			}
			return nil, &ApprovalError{
				Code:    "already_used",
				Status:  http.StatusConflict,
				Message: "approval token has already been used",
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, &ApprovalError{
				Code:    "internal_error",
				Status:  http.StatusInternalServerError,
				Message: "failed to commit approval token consumption",
			}
		}
		rec.Status = approvalStatusUsed
		rec.UsedAt = consumedAt
		rec.UsedAction = action
		rec.UsedTarget = usedTarget
		sp.approvalTokens[rec.Token] = rec
		return &approvalConsumeResult{
			Token:         rec.Token,
			Action:        rec.Action,
			Target:        rec.Target,
			PayloadSHA256: rec.PayloadSHA256,
			SessionID:     rec.SessionID,
			PaneID:        rec.PaneID,
			ConsumedAt:    consumedAt,
		}, nil
	}

	// Pure in-memory fallback when Super runs without SQLite.
	rec := sp.lookupApprovalTokenLocked(tok)
	if rec != nil {
		if err := sp.verifyApprovalContextLocked(rec, actx, approvalContextCheckConsume); err != nil {
			return nil, err
		}
	}
	if err := validateStrictApprovalRecord(rec, action, target, payloadSHA, now); err != nil {
		return nil, err
	}
	if allowedForgeTargets, isMultiForge := approvalForgeCommentTargetSet(rec); isMultiForge {
		canonTarget, _ := normalizeForgeCommentTargetKey(target)
		if slices.Contains(rec.InFlightTargets, canonTarget) {
			return nil, &ApprovalError{
				Code:    "in_flight",
				Status:  http.StatusConflict,
				Message: "approval token target is currently in flight",
			}
		}
		nextUsed := appendUniqueApprovalTarget(rec.UsedTargets, canonTarget)
		allUsed := true
		hasRemainingIdle := false
		for _, t := range allowedForgeTargets {
			if !slices.Contains(nextUsed, t) {
				allUsed = false
				if !slices.Contains(rec.InFlightTargets, t) {
					hasRemainingIdle = true
				}
			}
		}
		if allUsed {
			rec.Status = approvalStatusUsed
		} else if !hasRemainingIdle {
			rec.Status = approvalStatusInFlight
		}
		rec.UsedAt = consumedAt
		rec.UsedAction = action
		rec.UsedTarget = canonTarget
		rec.UsedTargets = nextUsed
		return &approvalConsumeResult{
			Token:         rec.Token,
			Action:        rec.Action,
			Target:        canonTarget,
			PayloadSHA256: rec.PayloadSHA256,
			SessionID:     rec.SessionID,
			PaneID:        rec.PaneID,
			ConsumedAt:    consumedAt,
		}, nil
	}
	usedTarget := target
	if rec.Action == approvalActionForgeComment {
		if c, ok := normalizeForgeCommentTargetKey(usedTarget); ok {
			usedTarget = c
		}
	}
	rec.Status = approvalStatusUsed
	rec.UsedAt = consumedAt
	rec.UsedAction = action
	rec.UsedTarget = usedTarget
	return &approvalConsumeResult{
		Token:         rec.Token,
		Action:        rec.Action,
		Target:        rec.Target,
		PayloadSHA256: rec.PayloadSHA256,
		SessionID:     rec.SessionID,
		PaneID:        rec.PaneID,
		ConsumedAt:    consumedAt,
	}, nil
}

// approvalStatusForEntry returns the latest approval token record associated
// with entryID (primarily for diagnostics and unit tests).
func (sp *Super) approvalStatusForEntry(entryID string) (approvalToken, bool) {
	if sp == nil || entryID == "" {
		return approvalToken{}, false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	rec := sp.findApprovalByEntryLocked(entryID)
	if rec == nil {
		return approvalToken{}, false
	}
	cp := *rec
	cp.Options = append([]string(nil), rec.Options...)
	cp.ApproveOpts = append([]string(nil), rec.ApproveOpts...)
	cp.UsedTargets = append([]string(nil), rec.UsedTargets...)
	cp.InFlightTargets = append([]string(nil), rec.InFlightTargets...)
	return cp, true
}

// unattendedApprovalAllowlist holds opt-in server-side allowlists loaded solely
// from Hub startup environment variables. When empty (the default), every
// external send strictly requires an interactive one-time approval token.
type unattendedApprovalAllowlist struct {
	feishuChats map[string]struct{}
	peers       []string
}

func parseAutoApproveList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	seen := map[string]struct{}{}
	for _, part := range strings.Split(raw, ",") {
		v := strings.TrimSpace(part)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func loadAutoApproveAllowlistFromEnv() *unattendedApprovalAllowlist {
	al := &unattendedApprovalAllowlist{}
	if chats := parseAutoApproveList(os.Getenv(autoApproveFeishuChatsEnv)); len(chats) > 0 {
		al.feishuChats = make(map[string]struct{}, len(chats))
		for _, c := range chats {
			al.feishuChats[c] = struct{}{}
		}
	}
	al.peers = parseAutoApproveList(os.Getenv(autoApprovePeersEnv))
	return al
}

func (a *unattendedApprovalAllowlist) matchFeishuChat(chatID string) bool {
	if a == nil || len(a.feishuChats) == 0 {
		return false
	}
	id := strings.TrimSpace(chatID)
	if id == "" {
		return false
	}
	_, ok := a.feishuChats[id]
	return ok
}

func (a *unattendedApprovalAllowlist) matchPeer(id string, p *Peer) bool {
	if a == nil || len(a.peers) == 0 {
		return false
	}
	var candidates [3]string
	n := 0
	if v := strings.TrimSpace(id); v != "" {
		candidates[n] = v
		n++
	}
	if p != nil {
		if v := strings.TrimSpace(p.ID); v != "" {
			candidates[n] = v
			n++
		}
		if v := strings.TrimSpace(p.Name); v != "" {
			candidates[n] = v
			n++
		}
	}
	if n == 0 {
		return false
	}
	for _, allow := range a.peers {
		for i := 0; i < n; i++ {
			if strings.EqualFold(allow, candidates[i]) {
				return true
			}
		}
	}
	return false
}

func (sp *Super) autoApproveAllowlist() *unattendedApprovalAllowlist {
	if sp != nil && sp.autoApprove != nil {
		return sp.autoApprove
	}
	return loadAutoApproveAllowlistFromEnv()
}

func (sp *Super) isFeishuChatAutoApproved(chatID string) bool {
	return sp.autoApproveAllowlist().matchFeishuChat(chatID)
}

// peerStatusAllowsAutoApprove returns true only for paired peers whose status
// permits outbound messaging. Pending requests, peer-revoked links, blocked
// peers, and unknown statuses fail closed even if an allowlist or DB flag is set.
func peerStatusAllowsAutoApprove(p *Peer) bool {
	if p == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(p.Status)) {
	case "", "active", "paused":
		return true
	default:
		return false
	}
}

func (sp *Super) isPeerAutoApproved(id string, p *Peer) bool {
	if !peerStatusAllowsAutoApprove(p) {
		return false
	}
	if p.AutoApproveSend {
		return true
	}
	return sp.autoApproveAllowlist().matchPeer(id, p)
}

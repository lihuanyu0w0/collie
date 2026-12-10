package collie

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	dreamSkillSuggestionsKVKey = "dream_skill_suggestions"

	routineDreamSkills           = "dream_skills"
	defaultDreamSkillsFallbackAt = "09:30"

	dreamSkillKindCreate = "create"
	dreamSkillKindFix    = "fix"

	dreamSkillStatusPending  = "pending"
	dreamSkillStatusSurfaced = "surfaced"
	dreamSkillStatusResolved = "resolved"

	dreamResolvedPrefixZH = "已落地 skill："
	dreamResolvedPrefixEN = "Skills resolved:"

	maxRetainedResolvedDreamSkills = 200
	dreamSkillReopenFixCooldown    = 48 * time.Hour
)

// DreamSkillSuggestion persists one skill creation or improvement suggestion
// extracted from a nightly/manual dream journal. Pending/surfaced items never
// expire after 24h; they deduplicate by normalized Key until resolved via
// human card interaction, Router handling, or landing confirmation in a later
// dream journal.
type DreamSkillSuggestion struct {
	Key            string    `json:"key"`
	Kind           string    `json:"kind"` // "create" | "fix"
	Name           string    `json:"name"`
	Raw            string    `json:"raw"`
	Source         string    `json:"source,omitempty"`
	Status         string    `json:"status"` // "pending" | "surfaced" | "resolved"
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	SurfacedAt     time.Time `json:"surfaced_at,omitempty"`
	SurfacedEntry  string    `json:"surfaced_entry,omitempty"`
	SurfacedTrig   string    `json:"surfaced_trigger,omitempty"`
	ResolvedAt     time.Time `json:"resolved_at,omitempty"`
	ResolvedReason string    `json:"resolved_reason,omitempty"`
}

type dreamSkillStore struct {
	Items []DreamSkillSuggestion `json:"items,omitempty"`
}

var (
	dreamSkillCreatePrefixes = []string{
		dreamSkillsPrefix,
		"可做成 skill:",
		dreamSkillsPrefixEN,
		"Skill candidates：",
	}
	dreamSkillFixPrefixes = []string{
		dreamFixPrefix,
		"可改进 skill:",
		dreamFixPrefixEN,
		"Skills to fix：",
	}
	dreamSkillResolvedPrefixes = []string{
		dreamResolvedPrefixZH,
		"已落地 skill:",
		dreamResolvedPrefixEN,
		"Skills resolved：",
		"Resolved skills:",
		"Resolved skills：",
	}
)

// stripDreamBulletPrefix trims whitespace and leading markdown quote/list
// decorators from a dream journal line while preserving **bold** prefixes.
func stripDreamBulletPrefix(raw string) string {
	s := strings.TrimSpace(raw)
	for s != "" {
		if strings.HasPrefix(s, "**") {
			break
		}
		if strings.HasPrefix(s, ">") {
			s = strings.TrimSpace(s[1:])
			continue
		}
		trimmed := false
		for _, p := range []string{"- ", "* ", "• "} {
			if strings.HasPrefix(s, p) {
				s = strings.TrimSpace(s[len(p):])
				trimmed = true
				break
			}
		}
		if !trimmed {
			break
		}
	}
	return s
}

// matchDreamPrefixedLine checks whether raw starts with any of prefixes
// (tolerating leading markdown bullets/quotes, optional **bold** around the
// prefix, and case-insensitive ASCII matching) and returns the full untruncated
// remainder text after the prefix.
func matchDreamPrefixedLine(raw string, prefixes []string) (string, bool) {
	line := stripDreamBulletPrefix(raw)
	if line == "" {
		return "", false
	}
	tryMatch := func(s string) (string, bool) {
		for _, p := range prefixes {
			if rest, ok := strings.CutPrefix(s, p); ok {
				return strings.TrimSpace(rest), true
			}
			if len(s) >= len(p) && strings.EqualFold(s[:len(p)], p) {
				return strings.TrimSpace(s[len(p):]), true
			}
		}
		return "", false
	}
	if rest, ok := tryMatch(line); ok {
		return rest, true
	}
	// Tolerate bold markdown around the label:
	//   **可做成 skill：** foo
	//   **可做成 skill**：foo
	//   **Skill candidates**: foo
	if strings.HasPrefix(line, "**") {
		unbold := strings.TrimPrefix(line, "**")
		if rest, ok := tryMatch(unbold); ok {
			rest = strings.TrimSpace(strings.TrimPrefix(rest, "**"))
			return rest, true
		}
		for _, p := range prefixes {
			var label, colon string
			switch {
			case strings.HasSuffix(p, "："):
				label, colon = strings.TrimSuffix(p, "："), "："
			case strings.HasSuffix(p, ":"):
				label, colon = strings.TrimSuffix(p, ":"), ":"
			default:
				continue
			}
			pat := label + "**" + colon
			if len(unbold) >= len(pat) && strings.EqualFold(unbold[:len(pat)], pat) {
				return strings.TrimSpace(unbold[len(pat):]), true
			}
		}
	}
	return "", false
}

// classifyDreamSkillPrefix classifies a dream journal line as a "create",
// "fix", or "resolved" skill structured line and returns the full remainder.
func classifyDreamSkillPrefix(raw string) (kind string, rest string, ok bool) {
	if rest, matched := matchDreamPrefixedLine(raw, dreamSkillCreatePrefixes); matched {
		return dreamSkillKindCreate, rest, true
	}
	if rest, matched := matchDreamPrefixedLine(raw, dreamSkillFixPrefixes); matched {
		return dreamSkillKindFix, rest, true
	}
	if rest, matched := matchDreamPrefixedLine(raw, dreamSkillResolvedPrefixes); matched {
		return dreamSkillStatusResolved, rest, true
	}
	return "", "", false
}

func isDreamSkillLine(raw string) bool {
	_, _, ok := classifyDreamSkillPrefix(raw)
	return ok
}

func isDreamFenceLine(raw string) bool {
	t := strings.TrimSpace(raw)
	return strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")
}

func isDreamListContinuation(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || isDreamStatsLine(stripDreamBulletPrefix(trimmed)) {
		return "", false
	}
	if isDreamSkillLine(trimmed) || hasDreamExplicitAttentionPrefix(stripDreamBulletPrefix(trimmed)) {
		return "", false
	}
	for _, p := range []string{"- ", "* ", "• "} {
		if strings.HasPrefix(trimmed, p) {
			return strings.TrimSpace(trimmed[len(p):]), true
		}
	}
	// Numbered sub-items like "1. ..." or "1) ...".
	i := 0
	for i < len(trimmed) && trimmed[i] >= '0' && trimmed[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(trimmed) && (trimmed[i] == '.' || trimmed[i] == ')') && trimmed[i+1] == ' ' {
		return strings.TrimSpace(trimmed[i+2:]), true
	}
	if strings.HasPrefix(raw, "  ") || strings.HasPrefix(raw, "\t") {
		return trimmed, true
	}
	return "", false
}

var dreamSkillPlaceholderSet = map[string]bool{
	"无": true, "暂无": true, "没有": true, "无新增": true, "无需改进": true, "无改进": true,
	"无建议": true, "暂无建议": true, "空": true,
	"none": true, "n/a": true, "na": true, "nil": true, "null": true,
	"-": true, "—": true, "--": true, "nothing": true,
}

func isDreamSkillPlaceholder(item string) bool {
	s := strings.ToLower(strings.TrimSpace(strings.TrimRight(item, "。.；;,，、")))
	return s == "" || dreamSkillPlaceholderSet[s]
}

func cleanDreamSkillItem(raw string) string {
	s := oneLine(strings.TrimSpace(raw))
	s = strings.TrimRight(s, "。；;,，、")
	if strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "..") {
		s = strings.TrimSuffix(s, ".")
	}
	return strings.TrimSpace(s)
}

// splitDreamSkillItems splits a structured skill line into individual items at
// top-level delimiters (、, ;, ；, ,, or ， directly following a closing bracket),
// preserving commas/顿号 nested inside parentheses, brackets, quotes, or code spans.
func splitDreamSkillItems(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []string
	var cur strings.Builder
	parenDepth := 0
	bracketDepth := 0
	quoteDepth := 0
	inCode := false
	var prevNonSpace rune

	flush := func() {
		item := cleanDreamSkillItem(cur.String())
		cur.Reset()
		if item != "" && !isDreamSkillPlaceholder(item) {
			out = append(out, item)
		}
	}

	for _, r := range s {
		if r == '`' {
			inCode = !inCode
			cur.WriteRune(r)
			prevNonSpace = r
			continue
		}
		if !inCode {
			switch r {
			case '(', '（':
				parenDepth++
				cur.WriteRune(r)
				prevNonSpace = r
				continue
			case ')', '）':
				if parenDepth > 0 {
					parenDepth--
				}
				cur.WriteRune(r)
				prevNonSpace = r
				continue
			case '[', '【':
				bracketDepth++
				cur.WriteRune(r)
				prevNonSpace = r
				continue
			case ']', '】':
				if bracketDepth > 0 {
					bracketDepth--
				}
				cur.WriteRune(r)
				prevNonSpace = r
				continue
			case '「':
				quoteDepth++
				cur.WriteRune(r)
				prevNonSpace = r
				continue
			case '」':
				if quoteDepth > 0 {
					quoteDepth--
				}
				cur.WriteRune(r)
				prevNonSpace = r
				continue
			}
			if parenDepth == 0 && bracketDepth == 0 && quoteDepth == 0 {
				isSep := r == '、' || r == ';' || r == '；' || r == ','
				if !isSep && r == '，' {
					switch prevNonSpace {
					case ')', '）', ']', '】', '`', '」':
						isSep = true
					}
				}
				if isSep {
					flush()
					prevNonSpace = 0
					continue
				}
			}
		}
		cur.WriteRune(r)
		if !unicode.IsSpace(r) {
			prevNonSpace = r
		}
	}
	flush()
	return out
}

type parsedDreamSkill struct {
	Kind string // dreamSkillKindCreate | dreamSkillKindFix
	Name string
	Key  string
	Raw  string
}

func extractDreamSkillName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	cutAt := len(s)
	for _, sep := range []string{"（", "(", "：", " — ", " – ", " - "} {
		if idx := strings.Index(s, sep); idx > 0 && idx < cutAt {
			cutAt = idx
		}
	}
	if idx := strings.Index(s, ": "); idx > 0 && idx < cutAt && !strings.Contains(s[:idx], "://") {
		cutAt = idx
	}
	name := strings.TrimSpace(s[:cutAt])
	name = strings.Trim(name, "`\"'「」《》*")
	name = strings.TrimSpace(name)
	if name == "" {
		return s
	}
	return name
}

func normalizeDreamSkillIdentifier(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Trim(s, "`\"'「」《》*.,;:：，、。!?！？")
	s = strings.Join(strings.Fields(s), " ")
	return s
}

func normalizeDreamSkillText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func dreamSkillNameAndKey(kind, raw string) (name, key string) {
	name = extractDreamSkillName(raw)
	norm := normalizeDreamSkillIdentifier(name)
	if norm == "" {
		norm = normalizeDreamSkillIdentifier(raw)
	}
	if len(norm) > 120 {
		sum := sha256.Sum256([]byte(norm))
		runes := []rune(norm)
		prefix := norm
		if len(runes) > 48 {
			prefix = string(runes[:48])
		}
		norm = prefix + "#" + hex.EncodeToString(sum[:6])
	}
	return name, kind + ":" + norm
}

// parseDreamSkillJournal extracts complete, untruncated create/fix skill
// suggestions and any explicit resolved skill lines from a dream journal.
func parseDreamSkillJournal(content string) (items []parsedDreamSkill, explicitResolved []string) {
	inFence := false
	blockKind := ""
	seenItemKey := map[string]int{}
	seenResolved := map[string]bool{}

	addItem := func(kind, raw string) {
		clean := cleanDreamSkillItem(raw)
		if clean == "" || isDreamSkillPlaceholder(clean) {
			return
		}
		if kind == dreamSkillStatusResolved {
			name := extractDreamSkillName(clean)
			norm := normalizeDreamSkillIdentifier(name)
			if norm != "" && !seenResolved[norm] {
				seenResolved[norm] = true
				explicitResolved = append(explicitResolved, name)
			}
			return
		}
		name, key := dreamSkillNameAndKey(kind, clean)
		if key == kind+":" {
			return
		}
		if idx, exists := seenItemKey[key]; exists {
			if len(clean) > len(items[idx].Raw) {
				items[idx].Raw = clean
				items[idx].Name = name
			}
			return
		}
		seenItemKey[key] = len(items)
		items = append(items, parsedDreamSkill{
			Kind: kind,
			Name: name,
			Key:  key,
			Raw:  clean,
		})
	}

	for _, rawLine := range strings.Split(content, "\n") {
		if isDreamFenceLine(rawLine) {
			inFence = !inFence
			blockKind = ""
			continue
		}
		if inFence {
			continue
		}
		if kind, rest, ok := classifyDreamSkillPrefix(rawLine); ok {
			if rest == "" {
				blockKind = kind
			} else {
				blockKind = ""
				for _, part := range splitDreamSkillItems(rest) {
					addItem(kind, part)
				}
			}
			continue
		}
		if blockKind != "" {
			if itemLine, ok := isDreamListContinuation(rawLine); ok {
				for _, part := range splitDreamSkillItems(itemLine) {
					addItem(blockKind, part)
				}
				continue
			}
			blockKind = ""
		}
	}
	return items, explicitResolved
}

var dreamSkillLandedTokens = []string{
	"已落地", "已做成 skill", "已做成skill", "已沉淀为 skill", "已沉淀为skill",
	"已沉淀成 skill", "已沉淀成skill", "已转为 skill", "转为 skill 指针", "转为skill指针",
	"已创建 skill", "已创建skill", "已新增 skill", "已新增skill",
	"已更新 skill", "已更新skill", "已修复", "已改进", "已完成", "已解决", "已合入",
	"landed", "already exists as a skill", "now a skill", "shrunk to a pointer",
	"created skill", "updated skill", "fixed skill", "already fixed",
	"already implemented", "has been implemented", "has been resolved",
}

var dreamSkillNotLandedTokens = []string{
	"未落地", "尚未落地", "还没落地", "未修复", "尚未修复", "未完成", "未解决",
	"未沉淀", "未创建", "待落地", "待修复", "待改进", "仍需", "还需",
	"需要修复", "需要改进", "暂未",
	"not landed", "not yet", "unfixed", "unresolved", "still needs",
	"needs fixing", "not fixed", "not implemented", "todo",
}

func isASCIIIdentRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
}

func lineMentionsSkillName(line, name string) bool {
	norm := normalizeDreamSkillIdentifier(name)
	if utf8.RuneCountInString(norm) < 2 {
		return false
	}
	lowLine := strings.ToLower(line)
	isPureASCII := true
	for _, r := range norm {
		if r >= 0x80 {
			isPureASCII = false
			break
		}
	}
	if !isPureASCII {
		return strings.Contains(lowLine, norm)
	}
	start := 0
	for {
		idx := strings.Index(lowLine[start:], norm)
		if idx < 0 {
			return false
		}
		abs := start + idx
		leftOK := abs == 0
		if !leftOK {
			prev, _ := utf8.DecodeLastRuneInString(lowLine[:abs])
			leftOK = !isASCIIIdentRune(prev)
		}
		end := abs + len(norm)
		rightOK := end == len(lowLine)
		if !rightOK {
			next, _ := utf8.DecodeRuneInString(lowLine[end:])
			rightOK = !isASCIIIdentRune(next)
		}
		if leftOK && rightOK {
			return true
		}
		start = abs + len(norm)
	}
}

func lineHasLandingConfirmation(line string) bool {
	low := strings.ToLower(line)
	for _, neg := range dreamSkillNotLandedTokens {
		if strings.Contains(low, neg) {
			return false
		}
	}
	for _, tok := range dreamSkillLandedTokens {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

// dreamJournalConfirmsSkillLanded reports whether a non-structured prose line
// in content (outside code fences and Code Guardrail TODOs) clearly states
// that the named skill suggestion has landed/been fixed.
func dreamJournalConfirmsSkillLanded(content, name string) bool {
	if normalizeDreamSkillIdentifier(name) == "" {
		return false
	}
	inFence := false
	inGuardrailTODOs := false
	inSkillBlock := false
	for _, rawLine := range strings.Split(content, "\n") {
		if isDreamFenceLine(rawLine) {
			inFence = !inFence
			inSkillBlock = false
			continue
		}
		if inFence {
			continue
		}
		trimmed := strings.TrimSpace(rawLine)
		if strings.HasPrefix(trimmed, "#") {
			inSkillBlock = false
			lowH := strings.ToLower(trimmed)
			inGuardrailTODOs = strings.Contains(lowH, "code guardrail") || strings.Contains(lowH, "guardrail todo")
			continue
		}
		if inGuardrailTODOs {
			continue
		}
		if _, rest, ok := classifyDreamSkillPrefix(rawLine); ok {
			inSkillBlock = (rest == "")
			continue
		}
		if inSkillBlock {
			if _, ok := isDreamListContinuation(rawLine); ok {
				continue
			}
			inSkillBlock = false
		}
		l := stripDreamBulletPrefix(rawLine)
		if l == "" || isDreamStatsLine(l) || hasDreamExplicitAttentionPrefix(l) {
			continue
		}
		if lineMentionsSkillName(l, name) && lineHasLandingConfirmation(l) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- kv persistence

func cloneDreamSkillStore(s dreamSkillStore) dreamSkillStore {
	return dreamSkillStore{
		Items: slices.Clone(s.Items),
	}
}

func (sp *Super) loadDreamSkillStoreLocked() dreamSkillStore {
	if sp == nil {
		return dreamSkillStore{}
	}
	if sp.dreamSkillsLoaded {
		return cloneDreamSkillStore(sp.dreamSkills)
	}
	sp.dreamSkillsLoaded = true
	sp.dreamSkills = dreamSkillStore{}
	if sp.st == nil {
		return dreamSkillStore{}
	}
	raw := sp.st.routerKV[dreamSkillSuggestionsKVKey]
	if strings.TrimSpace(raw) == "" {
		return dreamSkillStore{}
	}
	var loaded dreamSkillStore
	if err := json.Unmarshal([]byte(raw), &loaded); err != nil {
		return dreamSkillStore{}
	}
	sp.dreamSkills = cloneDreamSkillStore(loaded)
	return cloneDreamSkillStore(loaded)
}

func (sp *Super) saveDreamSkillStoreLocked(store dreamSkillStore) {
	if sp == nil {
		return
	}
	store.Items = pruneDreamSkillSuggestions(store.Items)
	sp.dreamSkills = cloneDreamSkillStore(store)
	sp.dreamSkillsLoaded = true
	if sp.db == nil {
		return
	}
	b, err := json.Marshal(store)
	if err != nil {
		return
	}
	sp.setRouterKVLocked(dreamSkillSuggestionsKVKey, string(b))
}

// pruneDreamSkillSuggestions keeps every pending and surfaced item indefinitely
// (zero 24h evaporation) while capping resolved history at maxRetainedResolvedDreamSkills.
func pruneDreamSkillSuggestions(items []DreamSkillSuggestion) []DreamSkillSuggestion {
	if len(items) == 0 {
		return nil
	}
	var active []DreamSkillSuggestion
	var resolved []DreamSkillSuggestion
	for _, it := range items {
		if it.Status == dreamSkillStatusResolved {
			resolved = append(resolved, it)
		} else {
			active = append(active, it)
		}
	}
	if len(resolved) > maxRetainedResolvedDreamSkills {
		sort.SliceStable(resolved, func(i, j int) bool {
			ti, tj := resolved[i].ResolvedAt, resolved[j].ResolvedAt
			if ti.IsZero() {
				ti = resolved[i].UpdatedAt
			}
			if tj.IsZero() {
				tj = resolved[j].UpdatedAt
			}
			return ti.Before(tj)
		})
		resolved = resolved[len(resolved)-maxRetainedResolvedDreamSkills:]
	}
	out := make([]DreamSkillSuggestion, 0, len(active)+len(resolved))
	out = append(out, active...)
	out = append(out, resolved...)
	return out
}

func (sp *Super) dreamSkillSuggestions() []DreamSkillSuggestion {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.loadDreamSkillStoreLocked().Items
}

func (sp *Super) pendingDreamSkillSuggestions() []DreamSkillSuggestion {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	store := sp.loadDreamSkillStoreLocked()
	var out []DreamSkillSuggestion
	for _, it := range store.Items {
		if it.Status == dreamSkillStatusPending {
			out = append(out, it)
		}
	}
	return out
}

// ingestDreamSkillJournal extracts full untruncated skill suggestions from a
// newly written dream journal, reconciles any open suggestions confirmed landed,
// deduplicates against existing kv records, and persists updates immediately.
func (sp *Super) ingestDreamSkillJournal(source, content string, at time.Time) (added, updated, autoResolved int) {
	if sp == nil || strings.TrimSpace(content) == "" {
		return 0, 0, 0
	}
	if at.IsZero() {
		at = sp.now()
	}
	parsed, explicitResolved := parseDreamSkillJournal(content)

	parsedByKey := make(map[string]parsedDreamSkill, len(parsed))
	fixNames := make(map[string]bool)
	for _, p := range parsed {
		parsedByKey[p.Key] = p
		if p.Kind == dreamSkillKindFix {
			if norm := normalizeDreamSkillIdentifier(p.Name); norm != "" {
				fixNames[norm] = true
			}
		}
	}
	explicitResolvedNames := make(map[string]bool, len(explicitResolved))
	for _, name := range explicitResolved {
		if norm := normalizeDreamSkillIdentifier(name); norm != "" {
			explicitResolvedNames[norm] = true
		}
	}

	changed := false
	sp.mu.Lock()
	defer func() {
		sp.mu.Unlock()
		if changed {
			sp.flush()
		}
	}()
	store := sp.loadDreamSkillStoreLocked()

	// 1) Auto-resolve existing open (pending/surfaced) suggestions when tonight's
	// dream journal confirms they have landed (explicit resolved line, create
	// graduating into an existing skill's fix line, or prose landing statement),
	// unless tonight's dream re-proposed the exact same key.
	for i := range store.Items {
		it := &store.Items[i]
		if it.Status == dreamSkillStatusResolved {
			continue
		}
		if _, stillProposed := parsedByKey[it.Key]; stillProposed {
			continue
		}
		normName := normalizeDreamSkillIdentifier(it.Name)
		landed := (normName != "" && explicitResolvedNames[normName]) ||
			(it.Kind == dreamSkillKindCreate && normName != "" && fixNames[normName]) ||
			dreamJournalConfirmsSkillLanded(content, it.Name)
		if landed {
			it.Status = dreamSkillStatusResolved
			it.ResolvedAt = at
			it.ResolvedReason = "dream_landed"
			it.UpdatedAt = at
			if source != "" {
				it.Source = source
			}
			autoResolved++
			changed = true
		}
	}

	// 2) Upsert newly parsed create/fix suggestions with durable deduplication.
	idxByKey := make(map[string]int, len(store.Items))
	for i, it := range store.Items {
		idxByKey[it.Key] = i
	}
	for _, p := range parsed {
		if idx, exists := idxByKey[p.Key]; exists {
			cur := &store.Items[idx]
			switch cur.Status {
			case dreamSkillStatusPending:
				if cur.Raw != p.Raw || cur.Source != source || cur.Name != p.Name {
					cur.Name = p.Name
					cur.Raw = p.Raw
					if source != "" {
						cur.Source = source
					}
					cur.UpdatedAt = at
					updated++
					changed = true
				}
			case dreamSkillStatusSurfaced:
				// Already surfaced and awaiting resolution: refresh latest context
				// silently without re-opening to pending or re-nagging.
				if cur.Raw != p.Raw || cur.Source != source {
					cur.Name = p.Name
					cur.Raw = p.Raw
					if source != "" {
						cur.Source = source
					}
					cur.UpdatedAt = at
					updated++
					changed = true
				}
			case dreamSkillStatusResolved:
				// Never re-open identical suggestions, previously resolved create
				// candidates, skipped/dismissed items, or items resolved within 48h.
				// Only allow a materially different fix suggestion for an already-adopted
				// skill after the 48h cooldown.
				canReopen := cur.Kind == dreamSkillKindFix &&
					cur.ResolvedReason != "skipped" &&
					cur.ResolvedReason != "dismissed" &&
					normalizeDreamSkillText(p.Raw) != normalizeDreamSkillText(cur.Raw) &&
					!cur.ResolvedAt.IsZero() &&
					at.Sub(cur.ResolvedAt) >= dreamSkillReopenFixCooldown
				if canReopen {
					cur.Name = p.Name
					cur.Raw = p.Raw
					if source != "" {
						cur.Source = source
					}
					cur.Status = dreamSkillStatusPending
					cur.UpdatedAt = at
					cur.SurfacedAt = time.Time{}
					cur.SurfacedEntry = ""
					cur.SurfacedTrig = ""
					cur.ResolvedAt = time.Time{}
					cur.ResolvedReason = ""
					added++
					changed = true
				}
			}
			continue
		}
		store.Items = append(store.Items, DreamSkillSuggestion{
			Key:       p.Key,
			Kind:      p.Kind,
			Name:      p.Name,
			Raw:       p.Raw,
			Source:    source,
			Status:    dreamSkillStatusPending,
			CreatedAt: at,
			UpdatedAt: at,
		})
		idxByKey[p.Key] = len(store.Items) - 1
		added++
		changed = true
	}

	if changed {
		sp.saveDreamSkillStoreLocked(store)
	}
	return added, updated, autoResolved
}

// ---------------------------------------------------------------- daytime trigger & prompt

func dreamSkillsScheduleClock(morningCfg *RoutineConfig) string {
	if morningCfg != nil && morningCfg.Enabled {
		return normalizeRoutineClock(morningCfg.At, defaultMorningBriefAt)
	}
	return defaultDreamSkillsFallbackAt
}

// dreamSkillsDueAt reports whether now falls inside today's daytime skill-card
// window: aligned with morning_brief.At when morning_brief is enabled (e.g.
// 09:00..12:00), or falling back to 09:30..12:30 when morning_brief is disabled.
// Nighttime hours (e.g. 04:00 dream completion) always return false.
func dreamSkillsDueAt(morningCfg *RoutineConfig, now time.Time) bool {
	clock := dreamSkillsScheduleClock(morningCfg)
	h, m, ok := parseRoutineClock(clock)
	if !ok {
		return false
	}
	sched := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	return !now.Before(sched) && now.Before(sched.Add(routineCatchupWindow))
}

func dreamSkillBatchDigest(items []DreamSkillSuggestion) string {
	keys := make([]string, 0, len(items))
	for _, it := range items {
		keys = append(keys, it.Key+"="+normalizeDreamSkillText(it.Raw))
	}
	sort.Strings(keys)
	sum := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:6])
}

// checkDreamSkillsAt is a pure-Go zero-token gate evaluated inside checkRoutinesAt.
// When now is inside the daytime window and at least one pending (unsurfaced)
// skill suggestion exists, it emits ONE standalone lightweight trigger separate
// from Morning Brief and transitions those items to surfaced in kv.
func (sp *Super) checkDreamSkillsAt(now time.Time, morningCfg *RoutineConfig) {
	if !dreamSkillsDueAt(morningCfg, now) {
		return
	}
	today := now.Format("2006-01-02")
	changed := false
	sp.mu.Lock()
	defer func() {
		sp.mu.Unlock()
		if changed {
			sp.flush()
		}
	}()
	store := sp.loadDreamSkillStoreLocked()
	var pending []DreamSkillSuggestion
	for _, it := range store.Items {
		if it.Status == dreamSkillStatusPending {
			pending = append(pending, it)
		}
	}
	if len(pending) == 0 {
		return
	}
	key := "routine:" + routineDreamSkills + ":" + today + ":" + dreamSkillBatchDigest(pending)
	prompt := buildDreamSkillsPrompt(sp.cliBin(), now, pending)
	trig := sp.ingestLocked("system", mainThread, "routine:"+routineDreamSkills, prompt, key, "", "routine:"+routineDreamSkills)
	if trig == nil || trig.Status == "ignored" {
		return
	}
	pendingKeys := make(map[string]bool, len(pending))
	for _, it := range pending {
		pendingKeys[it.Key] = true
	}
	for i := range store.Items {
		if store.Items[i].Status == dreamSkillStatusPending && pendingKeys[store.Items[i].Key] {
			store.Items[i].Status = dreamSkillStatusSurfaced
			store.Items[i].SurfacedAt = now
			store.Items[i].SurfacedTrig = trig.ID
			store.Items[i].SurfacedEntry = ""
			store.Items[i].UpdatedAt = now
		}
	}
	sp.saveDreamSkillStoreLocked(store)
	changed = true
}

func buildDreamSkillsPrompt(bin string, now time.Time, items []DreamSkillSuggestion) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	stamp := now.Format("2006-01-02 15:04")
	var b strings.Builder
	fmt.Fprintf(&b, "[Official Routine · Dream Skill Suggestions] %s — %d pending skill suggestion(s) from recent dream journal(s):\n", stamp, len(items))
	for i, it := range items {
		kindLabel := "create"
		if it.Kind == dreamSkillKindFix {
			kindLabel = "fix"
		}
		src := strings.TrimSpace(it.Source)
		if src == "" {
			src = "dreams/"
		}
		fmt.Fprintf(&b, "%d. [%s] %s (source: %s, key: %s)\n", i+1, kindLabel, it.Raw, src, it.Key)
	}
	fmt.Fprintf(&b, "\nSend ONE standalone, concise decision card via `%s reply` in the human's language (kept separate from Morning Brief so it is never buried in a long briefing; use a fixed `--topic` title with no date/time prefix, e.g. `Skill 演进` or `Skill Updates`, and pass `--re` pointing to this trigger ID):\n"+
		"- Briefly verify against existing skills and the source dream journal(s) that each suggestion is still actionable and not already landed; drop any already-landed item (stay silent if none remain).\n"+
		"- Keep the card mobile-scannable: 1–2 crisp lines per suggestion stating what to create or which exact step to update, so approving can dispatch implementation immediately.\n"+
		"- Attach concise, mutually exclusive `--opt` buttons with the recommended action first (e.g. `--opt \"一键落盘更新\" --opt \"先跳过\"`, or concise English equivalents matching the human's language).\n"+
		"- When the human taps approve, immediately execute or dispatch the skill creation/update without re-asking; if they tap skip, acknowledge briefly or stay silent.", bin)
	return b.String()
}

// ---------------------------------------------------------------- resolution hooks

var dreamSkillSkipTokens = []string{
	"跳过", "先跳过", "暂不", "不用", "不需要", "忽略", "搁置", "算了", "取消",
	"skip", "ignore", "dismiss", "later", "not now", "pass", "no thanks",
}

func classifyDreamSkillDecisionReason(state, text string) string {
	if state == "dismissed" {
		return "dismissed"
	}
	low := strings.ToLower(strings.TrimSpace(text))
	for _, tok := range dreamSkillSkipTokens {
		if strings.Contains(low, tok) {
			return "skipped"
		}
	}
	if state == "" {
		return "resolved"
	}
	return state
}

// ResolveDreamSkillSuggestions marks matching skill suggestions resolved and
// persists to kv. Pass empty keys to resolve all currently open (pending/surfaced)
// suggestions.
func (sp *Super) ResolveDreamSkillSuggestions(keys []string, reason string, now time.Time) int {
	if sp == nil {
		return 0
	}
	if now.IsZero() {
		now = sp.now()
	}
	if strings.TrimSpace(reason) == "" {
		reason = "resolved"
	}
	keySet := make(map[string]bool, len(keys))
	for _, k := range keys {
		if k = strings.TrimSpace(k); k != "" {
			keySet[k] = true
		}
	}
	n := 0
	sp.mu.Lock()
	defer func() {
		sp.mu.Unlock()
		if n > 0 {
			sp.flush()
		}
	}()
	store := sp.loadDreamSkillStoreLocked()
	for i := range store.Items {
		it := &store.Items[i]
		if it.Status == dreamSkillStatusResolved {
			continue
		}
		if len(keySet) > 0 && !keySet[it.Key] {
			continue
		}
		it.Status = dreamSkillStatusResolved
		it.ResolvedAt = now
		it.ResolvedReason = reason
		it.UpdatedAt = now
		n++
	}
	if n > 0 {
		sp.saveDreamSkillStoreLocked(store)
	}
	return n
}

func isDreamSkillsTrigger(t *Trigger) bool {
	if t == nil || t.Source != "system" {
		return false
	}
	return strings.TrimSpace(t.Ref) == "routine:"+routineDreamSkills ||
		strings.TrimSpace(t.From) == "routine:"+routineDreamSkills
}

// attributeDreamSkillsReplyLocked links a Router reply back to the surfaced
// dream-skill suggestions from a routine:dream_skills trigger. Replies with
// --opt or --check bind SurfacedEntry so subsequent human interaction resolves
// them; plain-text replies (no --opt/--check) resolve them immediately as
// router_handled. Caller holds sp.mu.
func (sp *Super) attributeDreamSkillsReplyLocked(rawReID, effReID string, e *Entry, now time.Time) int {
	if sp == nil || e == nil || e.ID == "" {
		return 0
	}
	if now.IsZero() {
		now = sp.now()
	}
	var matchedTrigID string
	if tid := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); tid != "" {
		if trig := sp.findTriggerLocked(tid); isDreamSkillsTrigger(trig) {
			matchedTrigID = trig.ID
		}
	}
	if matchedTrigID == "" && strings.TrimSpace(rawReID) == "" && len(sp.routerTurnTriggers) > 0 {
		var dreamTrigs []*Trigger
		for _, tid := range sp.routerTurnTriggers {
			if trig := sp.findTriggerLocked(strings.TrimSpace(tid)); isDreamSkillsTrigger(trig) {
				dreamTrigs = append(dreamTrigs, trig)
			}
		}
		if len(dreamTrigs) == 1 {
			if len(sp.routerTurnTriggers) == 1 {
				matchedTrigID = dreamTrigs[0].ID
			} else if len(cleanOptions(e.Options)) > 0 || e.Check {
				// Mixed batch (e.g. morning_brief + dream_skills delivered together):
				// only bind when the card clearly refers to skill suggestions.
				store := sp.loadDreamSkillStoreLocked()
				hay := strings.ToLower(e.Topic + " " + e.Text)
				looksLikeSkillCard := strings.Contains(hay, "skill")
				if !looksLikeSkillCard {
					for _, it := range store.Items {
						if it.Status == dreamSkillStatusSurfaced && it.SurfacedTrig == dreamTrigs[0].ID && lineMentionsSkillName(e.Text, it.Name) {
							looksLikeSkillCard = true
							break
						}
					}
				}
				if looksLikeSkillCard {
					matchedTrigID = dreamTrigs[0].ID
				}
			}
		}
	}
	if matchedTrigID == "" {
		return 0
	}
	store := sp.loadDreamSkillStoreLocked()
	isActionCard := len(cleanOptions(e.Options)) > 0 || e.Check
	n := 0
	for i := range store.Items {
		it := &store.Items[i]
		if it.Status != dreamSkillStatusSurfaced || it.SurfacedTrig != matchedTrigID {
			continue
		}
		it.SurfacedEntry = e.ID
		it.UpdatedAt = now
		if !isActionCard {
			it.Status = dreamSkillStatusResolved
			it.ResolvedAt = now
			it.ResolvedReason = "router_handled"
		}
		n++
	}
	if n > 0 {
		sp.saveDreamSkillStoreLocked(store)
	}
	return n
}

// settleDreamSkillsTriggersLocked reconciles surfaced items when a router turn
// carrying a routine:dream_skills trigger settles without posting a card:
//   - timerRunStatusSilent: Router verified nothing needs action -> mark resolved (router_silent).
//   - timerRunStatusFailed: Router turn failed/dropped before surfacing -> revert to pending so
//     the suggestion is not lost (same-day trigger idempotency still prevents spin-loops).
//
// Caller holds sp.mu.
func (sp *Super) settleDreamSkillsTriggersLocked(trigger func(string) *Trigger, triggerIDs []string, status string, now time.Time) int {
	if sp == nil || len(triggerIDs) == 0 {
		return 0
	}
	if status != timerRunStatusSilent && status != timerRunStatusFailed {
		return 0
	}
	if now.IsZero() {
		now = sp.now()
	}
	dreamTrigSet := map[string]bool{}
	for _, tid := range triggerIDs {
		tid = strings.TrimSpace(tid)
		if tid == "" {
			continue
		}
		if isDreamSkillsTrigger(trigger(tid)) {
			dreamTrigSet[tid] = true
		}
	}
	if len(dreamTrigSet) == 0 {
		return 0
	}
	store := sp.loadDreamSkillStoreLocked()
	n := 0
	for i := range store.Items {
		it := &store.Items[i]
		if it.Status != dreamSkillStatusSurfaced || it.SurfacedEntry != "" || !dreamTrigSet[it.SurfacedTrig] {
			continue
		}
		switch status {
		case timerRunStatusSilent:
			it.Status = dreamSkillStatusResolved
			it.ResolvedAt = now
			it.ResolvedReason = "router_silent"
			it.UpdatedAt = now
			n++
		case timerRunStatusFailed:
			it.Status = dreamSkillStatusPending
			it.SurfacedAt = time.Time{}
			it.SurfacedTrig = ""
			it.UpdatedAt = now
			n++
		}
	}
	if n > 0 {
		sp.saveDreamSkillStoreLocked(store)
	}
	return n
}

// resolveDreamSkillsForEntryLocked resolves all surfaced skill suggestions bound
// to a decision card entry once the human picks an option, replies, or dismisses
// the card. Caller holds sp.mu.
func (sp *Super) resolveDreamSkillsForEntryLocked(entryID, reason string, now time.Time) int {
	entryID = strings.TrimSpace(entryID)
	if sp == nil || entryID == "" {
		return 0
	}
	if now.IsZero() {
		now = sp.now()
	}
	if strings.TrimSpace(reason) == "" {
		reason = "resolved"
	}
	store := sp.loadDreamSkillStoreLocked()
	n := 0
	for i := range store.Items {
		it := &store.Items[i]
		if it.Status == dreamSkillStatusResolved || it.SurfacedEntry != entryID {
			continue
		}
		it.Status = dreamSkillStatusResolved
		it.ResolvedAt = now
		it.ResolvedReason = reason
		it.UpdatedAt = now
		n++
	}
	if n > 0 {
		sp.saveDreamSkillStoreLocked(store)
	}
	return n
}

// rebindDreamSkillsEntryLocked updates SurfacedEntry when a skill decision card
// is superseded by a newer card so resolving the replacement card resolves the
// underlying skill suggestions too. Caller holds sp.mu.
func (sp *Super) rebindDreamSkillsEntryLocked(oldEntryID, newEntryID string, now time.Time) int {
	oldEntryID = strings.TrimSpace(oldEntryID)
	newEntryID = strings.TrimSpace(newEntryID)
	if sp == nil || oldEntryID == "" || newEntryID == "" || oldEntryID == newEntryID {
		return 0
	}
	if now.IsZero() {
		now = sp.now()
	}
	store := sp.loadDreamSkillStoreLocked()
	n := 0
	for i := range store.Items {
		it := &store.Items[i]
		if it.Status != dreamSkillStatusSurfaced || it.SurfacedEntry != oldEntryID {
			continue
		}
		it.SurfacedEntry = newEntryID
		it.UpdatedAt = now
		n++
	}
	if n > 0 {
		sp.saveDreamSkillStoreLocked(store)
	}
	return n
}

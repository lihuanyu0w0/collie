package collie

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

type dreamSessionPart struct {
	id        string
	title     string
	ended     time.Time
	text      string
	unflushed bool
}

func sanitizeDreamSessionSlug(raw string) string {
	raw = strings.TrimSpace(raw)
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			if r == '-' {
				if lastDash {
					continue
				}
				lastDash = true
			} else {
				lastDash = false
			}
			b.WriteRune(r)
			if b.Len() >= 48 {
				break
			}
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
			if b.Len() >= 48 {
				break
			}
		}
	}
	s := strings.Trim(b.String(), ".-_")
	if s == "" {
		return "session"
	}
	return s
}

func escapeDreamTableCell(s string) string {
	return strings.ReplaceAll(s, "|", `\|`)
}

func formatDreamBytes(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KiB", float64(n)/1024.0)
}

func trimDreamTailUTF8(txt string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(txt) <= maxBytes {
		return txt
	}
	const prefix = "…(start cut)…\n"
	if maxBytes <= len(prefix) {
		start := len(txt) - maxBytes
		for start < len(txt) && !utf8.RuneStart(txt[start]) {
			start++
		}
		return txt[start:]
	}
	keep := maxBytes - len(prefix)
	start := len(txt) - keep
	for start < len(txt) && !utf8.RuneStart(txt[start]) {
		start++
	}
	return prefix + txt[start:]
}

func trimDreamPrefixUTF8(txt string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(txt) <= maxBytes {
		return txt
	}
	const suffix = "\n…(truncated to stay under 200 KiB)…\n"
	if maxBytes <= len(suffix) {
		end := maxBytes
		for end > 0 && !utf8.RuneStart(txt[end]) {
			end--
		}
		return txt[:end]
	}
	limit := maxBytes - len(suffix)
	end := limit
	for end > 0 && !utf8.RuneStart(txt[end]) {
		end--
	}
	if nl := strings.LastIndexByte(txt[:end], '\n'); nl > limit/2 {
		end = nl
	}
	return txt[:end] + suffix
}

func splitDreamSessionShards(singleHeader, partHeading, body string, maxBytes, softMax int) []string {
	full := singleHeader + body
	if len(full) < maxBytes {
		return []string{full}
	}
	if softMax <= 0 || softMax >= maxBytes {
		softMax = maxBytes - 4096
	}
	partPrefixReserve := len(partHeading) + 48
	chunkLimit := softMax - partPrefixReserve
	if chunkLimit < 1024 {
		chunkLimit = maxBytes - partPrefixReserve - 1
	}
	if chunkLimit < 256 {
		chunkLimit = 256
	}
	var chunks []string
	rem := body
	for len(rem) > 0 {
		if len(rem) <= chunkLimit {
			chunks = append(chunks, rem)
			break
		}
		cut := chunkLimit
		for cut > 0 && !utf8.RuneStart(rem[cut]) {
			cut--
		}
		if nl := strings.LastIndexByte(rem[:cut], '\n'); nl > chunkLimit/2 {
			cut = nl + 1
		}
		if cut <= 0 {
			_, sz := utf8.DecodeRuneInString(rem)
			if sz <= 0 {
				break
			}
			cut = sz
		}
		chunks = append(chunks, rem[:cut])
		rem = rem[cut:]
	}
	if len(chunks) <= 1 {
		if len(full) >= maxBytes {
			return []string{trimDreamTailUTF8(full, maxBytes-1)}
		}
		return []string{full}
	}
	out := make([]string, 0, len(chunks))
	for i, c := range chunks {
		part := fmt.Sprintf("%s (part %d/%d)\n\n%s", partHeading, i+1, len(chunks), c)
		if len(part) >= maxBytes {
			part = trimDreamTailUTF8(part, maxBytes-1)
		}
		out = append(out, part)
	}
	return out
}

// selectDreamSessionParts chooses chronological session logs within budget,
// prioritizing unflushed sessions (lightweight idle rotations that skipped
// memory handover) before filling remaining capacity with newest flushed logs.
func selectDreamSessionParts(parts []dreamSessionPart, budget int) (kept []string, omitted int) {
	items, omitted := selectDreamSessionPartItems(parts, budget)
	if len(items) == 0 {
		return nil, omitted
	}
	kept = make([]string, 0, len(items))
	for _, it := range items {
		kept = append(kept, it.text)
	}
	return kept, omitted
}

func selectDreamSessionPartItems(parts []dreamSessionPart, budget int) (kept []dreamSessionPart, omitted int) {
	if len(parts) == 0 {
		return nil, 0
	}
	selected := make([]bool, len(parts))
	total := 0
	keptCount := 0
	for i := len(parts) - 1; i >= 0; i-- {
		if !parts[i].unflushed {
			continue
		}
		n := len(parts[i].text)
		if total+n > budget && keptCount > 0 {
			continue
		}
		selected[i] = true
		if n > budget {
			total += budget
		} else {
			total += n
		}
		keptCount++
	}
	for i := len(parts) - 1; i >= 0; i-- {
		if selected[i] || parts[i].unflushed {
			continue
		}
		n := len(parts[i].text)
		if total+n > budget && keptCount > 0 {
			break
		}
		selected[i] = true
		if n > budget {
			total += budget
		} else {
			total += n
		}
		keptCount++
	}
	kept = make([]dreamSessionPart, 0, keptCount)
	for i, p := range parts {
		if !selected[i] {
			continue
		}
		if len(p.text) > budget {
			p.text = trimDreamTailUTF8(p.text, budget)
		}
		kept = append(kept, p)
	}
	return kept, len(parts) - len(kept)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

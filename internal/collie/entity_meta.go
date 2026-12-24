package collie

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	entityMetaMaxKeys          = 8
	entityMetaMaxValueBytes    = 128
	entityMetaMaxTotalBytes    = 1024
	entityMetaDeliveryMaxChars = 120

	metaProvenanceHuman  = "human"
	metaProvenanceCollie = "collie"
)

var (
	entityMetaKeyRe         = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)
	entityMetaPluginActorRe = regexp.MustCompile(`^plugin:[a-z0-9][a-z0-9_-]{0,63}$`)
)

// internalTriggerMetaKeys are core-managed keys stored in Trigger.Meta that
// should not be surfaced as user/plugin entity metadata in delivery headers.
var internalTriggerMetaKeys = map[string]bool{
	triggerMetaKind:       true,
	triggerMetaSummary:    true,
	triggerMetaSubject:    true,
	triggerMetaChannelTag: true,
	triggerMetaWorkerID:   true,
	triggerMetaQuoteWho:   true,
	triggerMetaQuoteText:  true,
}

func isInternalTriggerMetaKey(k string) bool {
	return internalTriggerMetaKeys[k]
}

// validateEntityMetaKey checks the generic entity metadata key format and
// reserves the "collie.*" prefix for core writes.
func validateEntityMetaKey(key string, allowCorePrefix bool) error {
	if !entityMetaKeyRe.MatchString(key) {
		return fmt.Errorf("invalid meta key %q: must match ^[a-z0-9][a-z0-9_.-]{0,63}$", key)
	}
	if !allowCorePrefix && strings.HasPrefix(key, "collie.") {
		return fmt.Errorf("invalid meta key %q: prefix \"collie.\" is reserved for core", key)
	}
	return nil
}

// validateEntityMetaValue checks that a metadata value is a non-empty,
// single-line valid UTF-8 string without control characters and <= 128 bytes.
func validateEntityMetaValue(key, val string) error {
	if val == "" {
		return fmt.Errorf("invalid meta value for %q: must not be empty", key)
	}
	if len(val) > entityMetaMaxValueBytes {
		return fmt.Errorf("invalid meta value for %q: exceeds %d bytes", key, entityMetaMaxValueBytes)
	}
	if !utf8.ValidString(val) {
		return fmt.Errorf("invalid meta value for %q: must be valid UTF-8", key)
	}
	for _, r := range val {
		if r == '\r' || r == '\n' || unicode.IsControl(r) {
			return fmt.Errorf("invalid meta value for %q: must be single-line without control characters", key)
		}
	}
	return nil
}

// validateEntityMeta validates every key/value pair and enforces per-entity
// key count (<= 8) and serialized JSON size (<= 1 KiB) quotas.
func validateEntityMeta(meta map[string]string, allowCorePrefix bool) error {
	if len(meta) == 0 {
		return nil
	}
	if len(meta) > entityMetaMaxKeys {
		return fmt.Errorf("too many meta keys (%d): maximum is %d", len(meta), entityMetaMaxKeys)
	}
	for k, v := range meta {
		if err := validateEntityMetaKey(k, allowCorePrefix); err != nil {
			return err
		}
		if err := validateEntityMetaValue(k, v); err != nil {
			return err
		}
	}
	b, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("encode meta: %w", err)
	}
	if len(b) > entityMetaMaxTotalBytes {
		return fmt.Errorf("meta exceeds %d bytes serialized limit (%d bytes)", entityMetaMaxTotalBytes, len(b))
	}
	return nil
}

// normalizeEntityMetaActor validates an optional actor/provenance identifier.
func normalizeEntityMetaActor(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", nil
	}
	if s == metaProvenanceHuman || s == metaProvenanceCollie || entityMetaPluginActorRe.MatchString(s) {
		return s, nil
	}
	return "", fmt.Errorf("invalid meta actor %q: expected human, collie, or plugin:<id>", raw)
}

// parseMetaPairs parses repeatable "k=v" CLI/query metadata specs and validates them.
func parseMetaPairs(raw []string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(raw))
	for _, item := range raw {
		k, v, ok := strings.Cut(item, "=")
		if !ok {
			return nil, fmt.Errorf("invalid --meta %q: expected key=value", item)
		}
		if err := validateEntityMetaKey(k, false); err != nil {
			return nil, err
		}
		if err := validateEntityMetaValue(k, v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	if err := validateEntityMeta(out, false); err != nil {
		return nil, err
	}
	return out, nil
}

// parseMetaFilterPairs parses repeatable "k=v" filter specs. Unlike writes,
// filters allow querying core-prefixed keys and only require valid key syntax.
func parseMetaFilterPairs(raw []string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(raw))
	for _, item := range raw {
		k, v, ok := strings.Cut(item, "=")
		if !ok {
			return nil, fmt.Errorf("invalid meta filter %q: expected key=value", item)
		}
		if err := validateEntityMetaKey(k, true); err != nil {
			return nil, err
		}
		if err := validateEntityMetaValue(k, v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

// matchesEntityMeta reports whether entityMeta satisfies every key=value filter.
func matchesEntityMeta(entityMeta, filters map[string]string) bool {
	if len(filters) == 0 {
		return true
	}
	if len(entityMeta) == 0 {
		return false
	}
	for k, want := range filters {
		if entityMeta[k] != want {
			return false
		}
	}
	return true
}

// makeMetaProvenance builds a provenance map tagging every key in meta with actor.
func makeMetaProvenance(meta map[string]string, actor string) map[string]string {
	if len(meta) == 0 || actor == "" {
		return nil
	}
	prov := make(map[string]string, len(meta))
	for k := range meta {
		prov[k] = actor
	}
	return prov
}

// mergeInheritedEntityMeta merges inherited meta/provenance (ordered from
// highest to lowest priority, e.g. resumed worker then non-main thread) with
// explicit overrides, returning the resulting maps and any human-protected keys
// that a non-human actor tried to overwrite with a different value.
func mergeInheritedEntityMeta(explicit map[string]string, actor string, inherited ...struct {
	meta map[string]string
	prov map[string]string
}) (nextMeta, nextProv map[string]string, protected []string, err error) {
	if err := validateEntityMeta(explicit, false); err != nil {
		return nil, nil, nil, err
	}
	for _, src := range inherited {
		for k, v := range src.meta {
			if nextMeta == nil {
				nextMeta = make(map[string]string, len(src.meta))
			}
			if _, exists := nextMeta[k]; exists {
				continue
			}
			nextMeta[k] = v
			if p := src.prov[k]; p != "" {
				if nextProv == nil {
					nextProv = make(map[string]string, len(src.meta))
				}
				nextProv[k] = p
			}
		}
	}
	for k, v := range explicit {
		if actor != metaProvenanceHuman && nextProv[k] == metaProvenanceHuman && nextMeta[k] != v {
			protected = append(protected, k)
		}
		if nextMeta == nil {
			nextMeta = make(map[string]string, len(explicit))
		}
		nextMeta[k] = v
		if actor != "" {
			if nextProv == nil {
				nextProv = make(map[string]string, len(explicit))
			}
			nextProv[k] = actor
		}
	}
	sort.Strings(protected)
	if len(protected) > 0 {
		return nil, nil, protected, nil
	}
	if err := validateEntityMeta(nextMeta, true); err != nil {
		return nil, nil, nil, err
	}
	return nextMeta, nextProv, nil, nil
}

// planEntityMetaPatch validates and computes the next meta & provenance maps
// for a PATCH operation without mutating the entity.
func planEntityMetaPatch(curMeta, curProv, set map[string]string, unset []string, actor string) (nextMeta, nextProv map[string]string, protected []string, err error) {
	for k, v := range set {
		if err := validateEntityMetaKey(k, false); err != nil {
			return nil, nil, nil, err
		}
		if err := validateEntityMetaValue(k, v); err != nil {
			return nil, nil, nil, err
		}
	}
	for _, k := range unset {
		if err := validateEntityMetaKey(k, false); err != nil {
			return nil, nil, nil, err
		}
	}

	nextMeta = maps.Clone(curMeta)
	nextProv = maps.Clone(curProv)
	protectedSet := map[string]bool{}

	for _, k := range unset {
		_, exists := nextMeta[k]
		if !exists {
			continue
		}
		if actor != metaProvenanceHuman && curProv[k] == metaProvenanceHuman {
			protectedSet[k] = true
		}
		delete(nextMeta, k)
		delete(nextProv, k)
	}
	for k, v := range set {
		oldVal, existed := curMeta[k]
		if actor != metaProvenanceHuman && curProv[k] == metaProvenanceHuman && (!existed || oldVal != v) {
			protectedSet[k] = true
		}
		if nextMeta == nil {
			nextMeta = make(map[string]string, len(set))
		}
		nextMeta[k] = v
		if actor != "" {
			if nextProv == nil {
				nextProv = make(map[string]string, len(set))
			}
			// Preserve existing "human" provenance on idempotent same-value writes.
			if !(curProv[k] == metaProvenanceHuman && existed && oldVal == v && actor != metaProvenanceHuman) {
				nextProv[k] = actor
			}
		}
	}
	if len(nextMeta) == 0 {
		nextMeta = nil
		nextProv = nil
	} else if len(nextProv) == 0 {
		nextProv = nil
	}
	if err := validateEntityMeta(nextMeta, true); err != nil {
		return nil, nil, nil, err
	}
	if len(protectedSet) > 0 {
		protected = make([]string, 0, len(protectedSet))
		for k := range protectedSet {
			protected = append(protected, k)
		}
		sort.Strings(protected)
	}
	return nextMeta, nextProv, protected, nil
}

// copyTriggerMetaFallback copies non-empty entity metadata keys into dst
// without overwriting keys already present in dst.
func copyTriggerMetaFallback(dst *map[string]string, src map[string]string) {
	if len(src) == 0 {
		return
	}
	for k, v := range src {
		if v == "" {
			continue
		}
		if *dst == nil {
			*dst = make(map[string]string, len(src))
		}
		if _, exists := (*dst)[k]; !exists {
			(*dst)[k] = v
		}
	}
}

// formatTriggerDeliveryMeta renders non-internal trigger metadata as a compact,
// deterministic "k1=v1,k2=v2" summary truncated to entityMetaDeliveryMaxChars
// runes for Router delivery headers.
func formatTriggerDeliveryMeta(meta map[string]string) string {
	if len(meta) == 0 {
		return ""
	}
	keys := make([]string, 0, len(meta))
	for k, v := range meta {
		if k == "" || v == "" || isInternalTriggerMetaKey(k) {
			continue
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+meta[k])
	}
	joined := strings.Join(parts, ",")
	if utf8.RuneCountInString(joined) <= entityMetaDeliveryMaxChars {
		return joined
	}
	limit := entityMetaDeliveryMaxChars - 1
	n := 0
	for i := range joined {
		if n == limit {
			return joined[:i] + "…"
		}
		n++
	}
	return joined
}

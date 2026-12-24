package collie

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	localPluginMaxCardBadges        = 4
	localPluginMaxSidebarGroupers   = 2
	localPluginMaxEntityActions     = 4
	localPluginMaxBadgeSubtitleRune = 48
)

var (
	localPluginMetaKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)

	localPluginSidebarDisplays = map[string]bool{
		"":      true,
		"tab":   true,
		"embed": true,
	}
	localPluginCardBadgeTargets = map[string]bool{
		"pending_item": true,
		"worker_row":   true,
		"session_row":  true,
	}
	localPluginCardBadgeClickActions = map[string]bool{
		"":             true,
		"none":         true,
		"open_sidebar": true,
		"goto_entry":   true,
	}
	localPluginEntityActionTargets = map[string]bool{
		"worker_header":  true,
		"session_header": true,
		"pending_item":   true,
	}
	localPluginEntityActionKinds = map[string]bool{
		"button": true,
		"select": true,
	}
	localPluginEntityButtonActions = map[string]bool{
		"":             true,
		"submit":       true,
		"goto_entry":   true,
		"open_sidebar": true,
	}
)

// LocalPluginUISlots declares optional, purely declarative UI extension slots.
// Plugins only supply JSON data over their validated loopback web proxy;
// Collie owns all DOM rendering, styles, events, and security boundaries.
type LocalPluginUISlots struct {
	CardBadges      []LocalPluginCardBadge      `json:"card_badges,omitempty"`
	SidebarGroupers []LocalPluginSidebarGrouper `json:"sidebar_groupers,omitempty"`
	EntityActions   []LocalPluginEntityAction   `json:"entity_actions,omitempty"`
}

// LocalPluginCardBadge declares a declarative badge rendered on cards/rows
// keyed by an entity metadata key.
type LocalPluginCardBadge struct {
	ID          string   `json:"id"`
	Targets     []string `json:"targets"`
	MetaKey     string   `json:"meta_key"`
	ResolvePath string   `json:"resolve_path,omitempty"`
	ClickAction string   `json:"click_action,omitempty"` // "" | "none" | "open_sidebar" | "goto_entry"
}

// LocalPluginSidebarGrouper declares an optional grouping mode for live sidebar
// sessions driven by plugin-provided group metadata.
type LocalPluginSidebarGrouper struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	LabelZH        string `json:"label_zh,omitempty"`
	MetaKey        string `json:"meta_key"`
	GroupsPath     string `json:"groups_path"`
	DefaultEnabled bool   `json:"default_enabled,omitempty"`
}

// LocalPluginEntityAction declares a lightweight button or select control
// mounted in an entity header or queue row.
type LocalPluginEntityAction struct {
	ID          string   `json:"id"`
	Targets     []string `json:"targets"`
	Kind        string   `json:"kind"` // "button" | "select"
	Label       string   `json:"label"`
	LabelZH     string   `json:"label_zh,omitempty"`
	MetaKey     string   `json:"meta_key,omitempty"`
	OptionsPath string   `json:"options_path,omitempty"`
	SubmitPath  string   `json:"submit_path,omitempty"`
	Action      string   `json:"action,omitempty"` // button only: "" | "submit" | "goto_entry" | "open_sidebar"
}

func validatePluginSlotProxyPath(field, p string, required bool) error {
	if p == "" {
		if required {
			return fmt.Errorf("%s is required", field)
		}
		return nil
	}
	if len(p) > localPluginMaxWebURLLen || !localPluginActionPathRe.MatchString(p) {
		return fmt.Errorf("invalid %s (must contain safe absolute path segments)", field)
	}
	return nil
}

func validatePluginSlotTargets(field string, targets []string, allow map[string]bool) error {
	if len(targets) == 0 {
		return fmt.Errorf("%s is required", field)
	}
	seen := make(map[string]bool, len(targets))
	for i, t := range targets {
		if !allow[t] {
			return fmt.Errorf("invalid %s[%d] %q", field, i, t)
		}
		if seen[t] {
			return fmt.Errorf("duplicate %s[%d] %q", field, i, t)
		}
		seen[t] = true
	}
	return nil
}

func validatePluginUISlots(slots *LocalPluginUISlots) error {
	if slots == nil {
		return nil
	}

	if len(slots.CardBadges) > localPluginMaxCardBadges {
		return fmt.Errorf("ui_slots.card_badges has too many entries (max %d)", localPluginMaxCardBadges)
	}
	seenBadges := make(map[string]bool, len(slots.CardBadges))
	for i := range slots.CardBadges {
		b := &slots.CardBadges[i]
		field := fmt.Sprintf("ui_slots.card_badges[%d]", i)
		if !localPluginActionIDRe.MatchString(b.ID) || seenBadges[b.ID] {
			return fmt.Errorf("invalid or duplicate %s.id", field)
		}
		seenBadges[b.ID] = true
		if err := validatePluginSlotTargets(field+".targets", b.Targets, localPluginCardBadgeTargets); err != nil {
			return err
		}
		if !localPluginMetaKeyRe.MatchString(b.MetaKey) {
			return fmt.Errorf("invalid %s.meta_key %q", field, b.MetaKey)
		}
		if err := validatePluginSlotProxyPath(field+".resolve_path", b.ResolvePath, false); err != nil {
			return err
		}
		b.ClickAction = strings.ToLower(strings.TrimSpace(b.ClickAction))
		if !localPluginCardBadgeClickActions[b.ClickAction] {
			return fmt.Errorf("invalid %s.click_action %q", field, b.ClickAction)
		}
	}

	if len(slots.SidebarGroupers) > localPluginMaxSidebarGroupers {
		return fmt.Errorf("ui_slots.sidebar_groupers has too many entries (max %d)", localPluginMaxSidebarGroupers)
	}
	seenGroupers := make(map[string]bool, len(slots.SidebarGroupers))
	for i := range slots.SidebarGroupers {
		g := &slots.SidebarGroupers[i]
		field := fmt.Sprintf("ui_slots.sidebar_groupers[%d]", i)
		if !localPluginActionIDRe.MatchString(g.ID) || seenGroupers[g.ID] {
			return fmt.Errorf("invalid or duplicate %s.id", field)
		}
		seenGroupers[g.ID] = true
		if err := validatePluginActionTitle(field+".label", g.Label, true); err != nil {
			return err
		}
		if err := validatePluginActionTitle(field+".label_zh", g.LabelZH, false); err != nil {
			return err
		}
		if !localPluginMetaKeyRe.MatchString(g.MetaKey) {
			return fmt.Errorf("invalid %s.meta_key %q", field, g.MetaKey)
		}
		if err := validatePluginSlotProxyPath(field+".groups_path", g.GroupsPath, true); err != nil {
			return err
		}
	}

	if len(slots.EntityActions) > localPluginMaxEntityActions {
		return fmt.Errorf("ui_slots.entity_actions has too many entries (max %d)", localPluginMaxEntityActions)
	}
	seenActions := make(map[string]bool, len(slots.EntityActions))
	for i := range slots.EntityActions {
		a := &slots.EntityActions[i]
		field := fmt.Sprintf("ui_slots.entity_actions[%d]", i)
		if !localPluginActionIDRe.MatchString(a.ID) || seenActions[a.ID] {
			return fmt.Errorf("invalid or duplicate %s.id", field)
		}
		seenActions[a.ID] = true
		if err := validatePluginSlotTargets(field+".targets", a.Targets, localPluginEntityActionTargets); err != nil {
			return err
		}
		a.Kind = strings.ToLower(strings.TrimSpace(a.Kind))
		if !localPluginEntityActionKinds[a.Kind] {
			return fmt.Errorf("invalid %s.kind %q (must be button or select)", field, a.Kind)
		}
		if err := validatePluginActionTitle(field+".label", a.Label, true); err != nil {
			return err
		}
		if err := validatePluginActionTitle(field+".label_zh", a.LabelZH, false); err != nil {
			return err
		}
		if a.MetaKey != "" && !localPluginMetaKeyRe.MatchString(a.MetaKey) {
			return fmt.Errorf("invalid %s.meta_key %q", field, a.MetaKey)
		}
		if err := validatePluginSlotProxyPath(field+".options_path", a.OptionsPath, false); err != nil {
			return err
		}
		if err := validatePluginSlotProxyPath(field+".submit_path", a.SubmitPath, false); err != nil {
			return err
		}
		a.Action = strings.ToLower(strings.TrimSpace(a.Action))
		switch a.Kind {
		case "select":
			if a.OptionsPath == "" {
				return fmt.Errorf("%s.options_path is required when kind is select", field)
			}
			if a.Action != "" {
				return fmt.Errorf("%s.action is only valid when kind is button", field)
			}
			if a.SubmitPath == "" && a.MetaKey == "" {
				return fmt.Errorf("%s requires submit_path or meta_key when kind is select", field)
			}
		case "button":
			if a.OptionsPath != "" {
				return fmt.Errorf("%s.options_path is only valid when kind is select", field)
			}
			if !localPluginEntityButtonActions[a.Action] {
				return fmt.Errorf("invalid %s.action %q", field, a.Action)
			}
			if (a.Action == "" || a.Action == "submit") && a.SubmitPath == "" {
				return fmt.Errorf("%s.submit_path is required for submit button", field)
			}
		}
	}

	return nil
}

func (s *LocalPluginUISlots) isEmpty() bool {
	return s == nil || (len(s.CardBadges) == 0 && len(s.SidebarGroupers) == 0 && len(s.EntityActions) == 0)
}

func clonePluginUISlots(slots *LocalPluginUISlots) *LocalPluginUISlots {
	if slots.isEmpty() {
		return nil
	}
	out := &LocalPluginUISlots{}
	if len(slots.CardBadges) > 0 {
		out.CardBadges = make([]LocalPluginCardBadge, len(slots.CardBadges))
		for i, b := range slots.CardBadges {
			b.Targets = slices.Clone(b.Targets)
			out.CardBadges[i] = b
		}
	}
	if len(slots.SidebarGroupers) > 0 {
		out.SidebarGroupers = slices.Clone(slots.SidebarGroupers)
	}
	if len(slots.EntityActions) > 0 {
		out.EntityActions = make([]LocalPluginEntityAction, len(slots.EntityActions))
		for i, a := range slots.EntityActions {
			a.Targets = slices.Clone(a.Targets)
			out.EntityActions[i] = a
		}
	}
	return out
}

func (m *LocalPluginManager) effectiveUISlots(it *discoveredLocalPlugin, probe cachedPluginProbe, webProxyURL string) *LocalPluginUISlots {
	if it == nil || it.permError != "" || it.meta.Disabled || !probe.enabled || probe.state != "connected" {
		return nil
	}
	// UI slots fetch JSON strictly over the validated same-origin loopback proxy.
	if webProxyURL == "" {
		return nil
	}
	slots := clonePluginUISlots(it.manifest.UISlots)
	if slots.isEmpty() || validatePluginUISlots(slots) != nil {
		return nil
	}
	return slots
}

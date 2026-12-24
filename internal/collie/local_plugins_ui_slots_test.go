package collie

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalPluginUISlotsValidation(t *testing.T) {
	t.Parallel()

	boolPtr := func(v bool) *bool { return &v }
	intPtr := func(v int) *int { return &v }

	base := LocalPluginManifest{
		SchemaVersion: 2,
		ID:            "slot-demo",
		Name:          "Slot Demo",
		Description:   "Plugin with declarative sidebar embed and UI slots.",
		Kind:          "service",
		Version:       "1.0.0",
		WebURL:        "http://127.0.0.1:9123",
		Sidebar: &LocalPluginSidebar{
			Enabled:       boolPtr(true),
			Title:         "Board",
			TitleZH:       "看板",
			Path:          "/",
			Icon:          "activity",
			Display:       "embed",
			BadgePath:     "/ui/badge",
			BadgeCount:    intPtr(2),
			BadgeSubtitle: "2 open",
		},
		UISlots: &LocalPluginUISlots{
			CardBadges: []LocalPluginCardBadge{
				{
					ID:          "tag",
					Targets:     []string{"pending_item", "worker_row", "session_row"},
					MetaKey:     "slot_demo.id",
					ResolvePath: "/ui/badges",
					ClickAction: "open_sidebar",
				},
			},
			SidebarGroupers: []LocalPluginSidebarGrouper{
				{
					ID:             "by-tag",
					Label:          "Group by tag",
					LabelZH:        "按标签分组",
					MetaKey:        "slot_demo.id",
					GroupsPath:     "/ui/groups",
					DefaultEnabled: false,
				},
			},
			EntityActions: []LocalPluginEntityAction{
				{
					ID:          "assign",
					Targets:     []string{"worker_header", "session_header"},
					Kind:        "select",
					Label:       "Tag",
					LabelZH:     "标签",
					MetaKey:     "slot_demo.id",
					OptionsPath: "/ui/options",
					SubmitPath:  "/ui/assign",
				},
				{
					ID:         "quick-open",
					Targets:    []string{"pending_item"},
					Kind:       "button",
					Label:      "Inspect",
					Action:     "open_sidebar",
				},
			},
		},
	}

	if err := validateLocalPluginManifest(&base, "slot-demo"); err != nil {
		t.Fatalf("valid ui_slots manifest rejected: %v", err)
	}

	badSidebarCases := []struct {
		name string
		sb   *LocalPluginSidebar
	}{
		{"invalid display", &LocalPluginSidebar{Display: "popup"}},
		{"embed external url", &LocalPluginSidebar{Display: "embed", URL: "https://evil.example.com/app"}},
		{"bad badge_path traversal", &LocalPluginSidebar{BadgePath: "/ui/../secret"}},
		{"bad badge_path query", &LocalPluginSidebar{BadgePath: "/ui/badge?x=1"}},
		{"negative badge_count", &LocalPluginSidebar{BadgeCount: intPtr(-1)}},
		{"multiline badge_subtitle", &LocalPluginSidebar{BadgeSubtitle: "line1\nline2"}},
		{"overlong title_zh", &LocalPluginSidebar{TitleZH: strings.Repeat("字", localPluginMaxSidebarTitleRunes+1)}},
	}
	for _, tc := range badSidebarCases {
		mf := base
		mf.Sidebar = tc.sb
		if err := validateLocalPluginManifest(&mf, "slot-demo"); err == nil {
			t.Fatalf("expected sidebar validation error for %s", tc.name)
		}
	}

	badSlotCases := []struct {
		name  string
		slots *LocalPluginUISlots
	}{
		{
			"unknown badge target",
			&LocalPluginUISlots{CardBadges: []LocalPluginCardBadge{{ID: "b1", Targets: []string{"unknown"}, MetaKey: "a.b"}}},
		},
		{
			"duplicate badge id",
			&LocalPluginUISlots{CardBadges: []LocalPluginCardBadge{
				{ID: "b1", Targets: []string{"pending_item"}, MetaKey: "a.b"},
				{ID: "b1", Targets: []string{"worker_row"}, MetaKey: "a.c"},
			}},
		},
		{
			"invalid badge meta_key",
			&LocalPluginUISlots{CardBadges: []LocalPluginCardBadge{{ID: "b1", Targets: []string{"pending_item"}, MetaKey: "BAD KEY"}}},
		},
		{
			"invalid badge resolve_path",
			&LocalPluginUISlots{CardBadges: []LocalPluginCardBadge{{ID: "b1", Targets: []string{"pending_item"}, MetaKey: "a.b", ResolvePath: "javascript:alert(1)"}}},
		},
		{
			"invalid badge click_action",
			&LocalPluginUISlots{CardBadges: []LocalPluginCardBadge{{ID: "b1", Targets: []string{"pending_item"}, MetaKey: "a.b", ClickAction: "eval_js"}}},
		},
		{
			"too many card_badges",
			&LocalPluginUISlots{CardBadges: []LocalPluginCardBadge{
				{ID: "b1", Targets: []string{"pending_item"}, MetaKey: "a.b"},
				{ID: "b2", Targets: []string{"pending_item"}, MetaKey: "a.b"},
				{ID: "b3", Targets: []string{"pending_item"}, MetaKey: "a.b"},
				{ID: "b4", Targets: []string{"pending_item"}, MetaKey: "a.b"},
				{ID: "b5", Targets: []string{"pending_item"}, MetaKey: "a.b"},
			}},
		},
		{
			"grouper missing groups_path",
			&LocalPluginUISlots{SidebarGroupers: []LocalPluginSidebarGrouper{{ID: "g1", Label: "Group", MetaKey: "a.b"}}},
		},
		{
			"select missing options_path",
			&LocalPluginUISlots{EntityActions: []LocalPluginEntityAction{{ID: "a1", Targets: []string{"worker_header"}, Kind: "select", Label: "Pick", MetaKey: "a.b"}}},
		},
		{
			"select missing submit_path and meta_key",
			&LocalPluginUISlots{EntityActions: []LocalPluginEntityAction{{ID: "a1", Targets: []string{"worker_header"}, Kind: "select", Label: "Pick", OptionsPath: "/opts"}}},
		},
		{
			"button submit missing submit_path",
			&LocalPluginUISlots{EntityActions: []LocalPluginEntityAction{{ID: "a1", Targets: []string{"worker_header"}, Kind: "button", Label: "Run"}}},
		},
		{
			"button with options_path",
			&LocalPluginUISlots{EntityActions: []LocalPluginEntityAction{{ID: "a1", Targets: []string{"worker_header"}, Kind: "button", Label: "Run", OptionsPath: "/opts", SubmitPath: "/run"}}},
		},
		{
			"invalid entity_action kind",
			&LocalPluginUISlots{EntityActions: []LocalPluginEntityAction{{ID: "a1", Targets: []string{"worker_header"}, Kind: "script", Label: "Run", SubmitPath: "/run"}}},
		},
	}
	for _, tc := range badSlotCases {
		mf := base
		mf.UISlots = tc.slots
		if err := validateLocalPluginManifest(&mf, "slot-demo"); err == nil {
			t.Fatalf("expected ui_slots validation error for %s", tc.name)
		}
	}
}

func TestLocalPluginUISlotsStrictValidateAndManifestDiff(t *testing.T) {
	t.Parallel()

	// 1. Strict ValidatePluginDir passes with zero unknown_fields for valid ui_slots + sidebar fields.
	dir := t.TempDir()
	validJSON := `{
		"schema_version": 2,
		"id": "slot-strict",
		"name": "Slot Strict",
		"description": "Strict validation for declarative UI slots.",
		"kind": "service",
		"version": "1.0.0",
		"min_collie_version": "0.1.0",
		"permissions": { "access": "read_only" },
		"web_url": "http://127.0.0.1:9124",
		"sidebar": {
			"enabled": true,
			"title": "Board",
			"title_zh": "看板",
			"path": "/",
			"icon": "activity",
			"display": "embed",
			"badge_path": "/ui/badge"
		},
		"ui_slots": {
			"card_badges": [{ "id": "tag", "targets": ["pending_item"], "meta_key": "slot_strict.id", "resolve_path": "/ui/badges", "click_action": "open_sidebar" }],
			"sidebar_groupers": [{ "id": "grp", "label": "Group", "label_zh": "分组", "meta_key": "slot_strict.id", "groups_path": "/ui/groups" }],
			"entity_actions": [{ "id": "pick", "targets": ["worker_header"], "kind": "select", "label": "Assign", "meta_key": "slot_strict.id", "options_path": "/ui/options" }]
		}
	}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(validJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := ValidatePluginDir(dir, filepath.Join(dir, ".collie"), dir, true)
	if err != nil {
		t.Fatalf("ValidatePluginDir strict error: %v", err)
	}
	if len(res) != 1 || !res[0].Valid {
		t.Fatalf("expected strict ValidatePluginDir to pass, got %+v", res)
	}
	for _, c := range res[0].Checks {
		if c.Name == "unknown_fields" {
			t.Fatalf("unexpected unknown_fields check: %+v", c)
		}
	}

	// 2. Unknown nested key under ui_slots fails under --strict.
	badDir := t.TempDir()
	badJSON := strings.Replace(validJSON, `"click_action": "open_sidebar"`, `"click_action": "open_sidebar", "inject_js": "evil.js"`, 1)
	if err := os.WriteFile(filepath.Join(badDir, "plugin.json"), []byte(badJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	badRes, err := ValidatePluginDir(badDir, filepath.Join(badDir, ".collie"), badDir, true)
	if err != nil {
		t.Fatalf("ValidatePluginDir strict error: %v", err)
	}
	if len(badRes) != 1 || badRes[0].Valid {
		t.Fatalf("expected strict ValidatePluginDir to fail on unknown ui_slots key, got %+v", badRes)
	}

	// 3. Upgrade diff requires confirmation when switching sidebar.display to embed,
	// adding badge_path, or adding/modifying ui_slots; removals do not require confirmation.
	mgr := newLocalPluginManager(t.TempDir(), t.TempDir(), nil, nil, nil)
	oldMF := &LocalPluginManifest{
		ID: "diff-ui", Name: "Diff UI", Description: "d", Kind: "service", Version: "1.0.0",
		Sidebar: &LocalPluginSidebar{Title: "Board", Path: "/", Display: "tab"},
	}
	embedMF := &LocalPluginManifest{
		ID: "diff-ui", Name: "Diff UI", Description: "d", Kind: "service", Version: "1.1.0",
		Sidebar: &LocalPluginSidebar{Title: "Board", Path: "/", Display: "embed", BadgePath: "/ui/badge"},
		UISlots: &LocalPluginUISlots{
			CardBadges: []LocalPluginCardBadge{{ID: "b1", Targets: []string{"pending_item"}, MetaKey: "diff_ui.id"}},
		},
	}
	dAdd := mgr.computePluginManifestDiff(oldMF, embedMF)
	if !dAdd.HasChanges || !dAdd.RequiresConfirmation {
		t.Fatalf("expected embed + badge_path + ui_slots addition to require confirmation, got %+v", dAdd)
	}
	dRem := mgr.computePluginManifestDiff(embedMF, oldMF)
	if !dRem.HasChanges || dRem.RequiresConfirmation {
		t.Fatalf("expected removal of embed/badge_path/ui_slots not to require confirmation, got %+v", dRem)
	}
}

func TestLocalPluginUISlotsAPIExposureAndSecurity(t *testing.T) {
	t.Parallel()

	s, _, collieDir := newTestPluginServer(t)
	h := s.Routes()

	writePlugin := func(id, mfJSON, ctlScript string) {
		t.Helper()
		dir := filepath.Join(collieDir, "plugins", id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(mfJSON), 0o644); err != nil {
			t.Fatal(err)
		}
		writeTestExecutable(t, filepath.Join(dir, "ctl.sh"), ctlScript)
	}

	// 1. Connected loopback plugin exposes embed sidebar (normalized under /plugins/<id>/) + ui_slots + dynamic badge_count.
	writePlugin("loop-slots", `{
		"schema_version": 2,
		"id": "loop-slots",
		"name": "Loop Slots",
		"description": "Connected loopback plugin with embed and ui_slots",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "http://127.0.0.1:9191",
		"sidebar": {
			"enabled": true,
			"title": "Board",
			"title_zh": "看板",
			"path": "/app",
			"display": "embed",
			"badge_path": "/ui/badge"
		},
		"ui_slots": {
			"card_badges": [{ "id": "tag", "targets": ["pending_item"], "meta_key": "loop_slots.id", "resolve_path": "/ui/badges", "click_action": "open_sidebar" }]
		},
		"status_cmd": ["${PLUGIN_DIR}/ctl.sh"]
	}`, "#!/bin/sh\nprintf '{\"state\":\"running\",\"sidebar\":{\"badge_count\":5,\"badge_subtitle\":\"5 active\"}}\\n'\nexit 0\n")

	// 2. Disconnected plugin must NOT expose ui_slots.
	writePlugin("down-slots", `{
		"schema_version": 2,
		"id": "down-slots",
		"name": "Down Slots",
		"description": "Stopped plugin with ui_slots",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "http://127.0.0.1:9192",
		"ui_slots": {
			"card_badges": [{ "id": "tag", "targets": ["pending_item"], "meta_key": "down_slots.id" }]
		},
		"status_cmd": ["${PLUGIN_DIR}/ctl.sh"]
	}`, "#!/bin/sh\nprintf '{\"state\":\"stopped\"}\\n'\nexit 0\n")

	// 3. Non-loopback web_url must NOT expose ui_slots and must NOT enable embed display.
	writePlugin("remote-slots", `{
		"schema_version": 2,
		"id": "remote-slots",
		"name": "Remote Slots",
		"description": "Non-loopback plugin attempting embed and ui_slots",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "https://remote.example.com",
		"sidebar": { "title": "Remote", "display": "embed" },
		"ui_slots": {
			"card_badges": [{ "id": "tag", "targets": ["pending_item"], "meta_key": "remote_slots.id" }]
		},
		"status_cmd": ["${PLUGIN_DIR}/ctl.sh"]
	}`, "#!/bin/sh\nprintf '{\"state\":\"running\"}\\n'\nexit 0\n")

	rec := doPluginReq(t, h, http.MethodGet, "/api/super/plugins?refresh=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/super/plugins status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp LocalPluginsListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	byID := map[string]LocalPluginView{}
	for _, p := range resp.Plugins {
		byID[p.ID] = p
	}

	loopP, ok := byID["loop-slots"]
	if !ok {
		t.Fatalf("missing loop-slots in response")
	}
	if loopP.Sidebar == nil || loopP.Sidebar.Display != "embed" || loopP.Sidebar.URL != "/plugins/loop-slots/app" {
		t.Fatalf("unexpected loop-slots sidebar view: %+v", loopP.Sidebar)
	}
	if loopP.Sidebar.BadgePath != "/ui/badge" || loopP.Sidebar.BadgeCount == nil || *loopP.Sidebar.BadgeCount != 5 || loopP.Sidebar.BadgeSubtitle != "5 active" {
		t.Fatalf("unexpected loop-slots sidebar badge fields: %+v", loopP.Sidebar)
	}
	if loopP.UISlots == nil || len(loopP.UISlots.CardBadges) != 1 || loopP.UISlots.CardBadges[0].ID != "tag" {
		t.Fatalf("expected loop-slots ui_slots exposed, got %+v", loopP.UISlots)
	}

	downP := byID["down-slots"]
	if downP.UISlots != nil {
		t.Fatalf("disconnected plugin must not expose ui_slots, got %+v", downP.UISlots)
	}

	remoteP := byID["remote-slots"]
	if remoteP.UISlots != nil {
		t.Fatalf("non-loopback plugin must not expose ui_slots, got %+v", remoteP.UISlots)
	}
	if remoteP.Sidebar != nil && remoteP.Sidebar.Display == "embed" {
		t.Fatalf("non-loopback plugin must not expose sidebar.display=embed, got %+v", remoteP.Sidebar)
	}
}

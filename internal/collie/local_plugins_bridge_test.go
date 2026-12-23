package collie

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalPluginBridgeInheritsTopLevelIcon(t *testing.T) {
	dir := t.TempDir()
	collieDir := filepath.Join(dir, ".collie")
	pluginsDir := filepath.Join(collieDir, "plugins")
	mgr := newLocalPluginManager(collieDir, dir, nil, nil, nil)

	writeBridge := func(id, manifestJSON string, extraFiles map[string]string) *AgentPluginSpec {
		t.Helper()
		pDir := filepath.Join(pluginsDir, id)
		if err := os.MkdirAll(pDir, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", id, err)
		}
		mfPath := filepath.Join(pDir, "plugin.json")
		if err := os.WriteFile(mfPath, []byte(manifestJSON), 0o600); err != nil {
			t.Fatalf("write manifest %s: %v", id, err)
		}
		for name, body := range extraFiles {
			if err := os.WriteFile(filepath.Join(pDir, name), []byte(body), 0o600); err != nil {
				t.Fatalf("write %s/%s: %v", id, name, err)
			}
		}
		mf, permErr, err := loadLocalPluginManifestFile(mfPath, id)
		if err != nil || permErr != "" {
			t.Fatalf("load manifest %s: permErr=%q err=%v", id, permErr, err)
		}
		spec, err := mgr.loadAgentSpec(&discoveredLocalPlugin{
			id:           id,
			dir:          pDir,
			resolvedDir:  pDir,
			manifestPath: mfPath,
			manifest:     mf,
		})
		if err != nil {
			t.Fatalf("loadAgentSpec %s: %v", id, err)
		}
		return spec
	}

	// 1. Inline agent inherits top-level manifest icon.
	inline := writeBridge("demo-term", `{
		"schema_version": 2,
		"id": "demo-term",
		"name": "Demo Terminal",
		"version": "1.0.0",
		"description": "Bridge plugin with top-level icon.",
		"kind": "bridge",
		"icon": "terminal",
		"agent": {
			"id": "demo-term",
			"label": "Demo Terminal",
			"command": "echo"
		}
	}`, nil)
	if inline.Icon != "terminal" {
		t.Fatalf("inline spec.Icon = %q, want %q", inline.Icon, "terminal")
	}

	// 2. Explicit agent.icon takes precedence over top-level manifest icon.
	explicit := writeBridge("demo-override", `{
		"schema_version": 2,
		"id": "demo-override",
		"name": "Demo Override",
		"version": "1.0.0",
		"description": "Bridge plugin with explicit agent icon.",
		"kind": "bridge",
		"icon": "terminal",
		"agent": {
			"id": "demo-override",
			"label": "Demo Override",
			"icon": "code",
			"command": "echo"
		}
	}`, nil)
	if explicit.Icon != "code" {
		t.Fatalf("explicit spec.Icon = %q, want %q", explicit.Icon, "code")
	}

	// 3. agent_file inherits top-level manifest icon when omitted in sub-spec.
	subSpec := writeBridge("demo-file", `{
		"schema_version": 2,
		"id": "demo-file",
		"name": "Demo File",
		"version": "1.0.0",
		"description": "Bridge plugin using agent_file.",
		"kind": "bridge",
		"icon": "terminal",
		"agent_file": "agent.json"
	}`, map[string]string{
		"agent.json": `{
			"id": "demo-file",
			"label": "Demo File",
			"command": "echo"
		}`,
	})
	if subSpec.Icon != "terminal" {
		t.Fatalf("agent_file spec.Icon = %q, want %q", subSpec.Icon, "terminal")
	}

	// 4. Undeclared top-level icon falls back to bridge default icon ("cpu"), never breaks existing plugins.
	defaulted := writeBridge("demo-default", `{
		"schema_version": 2,
		"id": "demo-default",
		"name": "Demo Default",
		"version": "1.0.0",
		"description": "Bridge plugin without icon.",
		"kind": "bridge",
		"agent": {
			"id": "demo-default",
			"label": "Demo Default",
			"command": "echo"
		}
	}`, nil)
	if defaulted.Icon != "cpu" {
		t.Fatalf("defaulted spec.Icon = %q, want %q", defaulted.Icon, "cpu")
	}
}

package collie

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// encodeVarint encodes an unsigned integer as protobuf base-128 varint.
func testEncodeVarint(v uint64) []byte {
	var out []byte
	for v >= 0x80 {
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
	return append(out, byte(v))
}

// buildTestCursorRootBlob builds a protobuf blob matching Cursor store.db's
// root layout: repeated field 1 (32-byte raw SHA-256 blob IDs) and optional
// field 26 (updatedAt Unix-ms timestamp).
func buildTestCursorRootBlob(t *testing.T, blobIDs []string, updatedAtMs int64) []byte {
	t.Helper()
	var buf []byte
	for _, id := range blobIDs {
		raw, err := hex.DecodeString(id)
		if err != nil || len(raw) != 32 {
			t.Fatalf("invalid 32-byte hex blob id %q", id)
		}
		buf = append(buf, 0x0a, 0x20) // field 1, wire type 2, len 32
		buf = append(buf, raw...)
	}
	if updatedAtMs > 0 {
		buf = append(buf, testEncodeVarint((26<<3)|0)...) // field 26, wire type 0
		buf = append(buf, testEncodeVarint(uint64(updatedAtMs))...)
	}
	return buf
}

// writeTestCursorStore creates a synthetic Cursor SQLite store.db with the given
// JSON message blobs in order. When keepWAL is true, the last message is written
// in WAL mode without checkpointing so a live -wal file stays on disk.
func writeTestCursorStore(t *testing.T, chatDir, agentID, name string, createdAtMs, updatedAtMs int64, messages []map[string]any, keepWAL bool) string {
	t.Helper()
	if err := os.MkdirAll(chatDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(chatDir, "store.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if db != nil {
			_ = db.Close()
		}
	}()
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; CREATE TABLE IF NOT EXISTS blobs (id TEXT PRIMARY KEY, data BLOB); CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT);`); err != nil {
		t.Fatal(err)
	}

	writeBlobs := func(msgs []map[string]any) {
		var ids []string
		for _, m := range msgs {
			b, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(b)
			bid := hex.EncodeToString(sum[:])
			if _, err := db.Exec(`INSERT OR REPLACE INTO blobs (id, data) VALUES (?, ?)`, bid, b); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, bid)
		}
		root := buildTestCursorRootBlob(t, ids, updatedAtMs)
		rootSum := sha256.Sum256(root)
		rootID := hex.EncodeToString(rootSum[:])
		if _, err := db.Exec(`INSERT OR REPLACE INTO blobs (id, data) VALUES (?, ?)`, rootID, root); err != nil {
			t.Fatal(err)
		}
		metaJSON, err := json.Marshal(map[string]any{
			"agentId":          agentID,
			"latestRootBlobId": rootID,
			"name":             name,
			"mode":             "default",
			"createdAt":        createdAtMs,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES ('0', ?)`, hex.EncodeToString(metaJSON)); err != nil {
			t.Fatal(err)
		}
	}

	if keepWAL && len(messages) > 1 {
		writeBlobs(messages[:len(messages)-1])
		_, _ = db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		// Hold a read transaction on a second connection so closing the writer
		// leaves uncommitted WAL frames in store.db-wal for testing live WAL reads.
		reader, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := reader.Begin()
		if err != nil {
			reader.Close()
			t.Fatal(err)
		}
		var dummy int
		_ = tx.QueryRow(`SELECT count(*) FROM meta`).Scan(&dummy)
		writeBlobs(messages)
		_ = db.Close()
		db = nil
		t.Cleanup(func() {
			_ = tx.Rollback()
			_ = reader.Close()
		})
	} else {
		writeBlobs(messages)
		if !keepWAL {
			_, _ = db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
			_ = db.Close()
			db = nil
			_ = os.Remove(dbPath + "-wal")
			_ = os.Remove(dbPath + "-shm")
		}
	}
	return dbPath
}

func writeTestCursorSidecar(t *testing.T, chatDir string, meta map[string]any) {
	t.Helper()
	b, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chatDir, "meta.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestParseCursorRootBlobIDs(t *testing.T) {
	t.Parallel()
	id1 := strings.Repeat("aa", 32)
	id2 := strings.Repeat("bb", 32)
	const ts int64 = 1796790276383

	// Mix valid field 1 refs, non-32-byte field 1 (ignored), other wire types, and field 26 timestamp.
	var data []byte
	data = append(data, buildTestCursorRootBlob(t, []string{id1}, 0)...)
	data = append(data, 0x0a, 0x03, 'a', 'b', 'c')        // field 1 len 3 (skip)
	data = append(data, (5<<3)|2, 0x02, 0x01, 0x02)       // field 5 bytes
	data = append(data, (6<<3)|1, 1, 2, 3, 4, 5, 6, 7, 8) // field 6 fixed64
	data = append(data, (7<<3)|5, 1, 2, 3, 4)             // field 7 fixed32
	data = append(data, buildTestCursorRootBlob(t, []string{id2}, ts)...)

	ids, gotTS := parseCursorRootBlobIDs(data)
	if !slices.Equal(ids, []string{id1, id2}) {
		t.Fatalf("ids = %v, want [%s %s]", ids, id1, id2)
	}
	if gotTS != ts {
		t.Fatalf("updatedAtMs = %d, want %d", gotTS, ts)
	}

	// Corrupt / truncated / empty inputs must never panic.
	for _, bad := range [][]byte{nil, {}, {0x0a, 0x20, 0x01, 0x02}, {0xff, 0xff, 0xff}, {0x0e}} {
		gotIDs, _ := parseCursorRootBlobIDs(bad)
		if len(gotIDs) != 0 {
			t.Errorf("corrupt input %x yielded unexpected ids %v", bad, gotIDs)
		}
	}
}

func TestCursorStoreTranscriptParsingAndPaging(t *testing.T) {
	setupTCCGuardTest(t)
	forgetCursorCaches()
	t.Cleanup(forgetCursorCaches)

	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "demo-repo")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	nowMs := time.Now().UnixMilli()
	msgs := []map[string]any{
		{"role": "system", "content": "You are an assistant."},
		{"role": "user", "content": "<user_info>\nOS Version: darwin\n\nWorkspace Path: " + wsDir + "\n</user_info>"},
		{"role": "user", "content": []map[string]any{
			{"type": "text", "text": "<timestamp>Wednesday, Dec 9, 2026</timestamp>\n<user_query>\nInspect main.go and run tests\n</user_query>"},
		}},
		{"role": "assistant", "content": []map[string]any{
			{"type": "reasoning", "text": "Let me inspect main.go first."},
			{"type": "text", "text": "Checking main.go now."},
			{"type": "tool-call", "toolCallId": "tc-1", "toolName": "Read", "args": map[string]any{"path": "main.go"}},
		}},
		{"role": "tool", "content": []map[string]any{
			{"type": "tool-result", "toolCallId": "tc-1", "toolName": "Read", "result": "package main"},
		}},
		{"role": "assistant", "content": []map[string]any{
			{"type": "tool-call", "toolCallId": "tc-2", "toolName": "Shell", "args": map[string]any{"command": "go test ./..."}},
		}},
		{"role": "tool", "content": []map[string]any{
			{"type": "tool-result", "toolCallId": "tc-2", "toolName": "Shell", "result": "Exit code: 1\nFAIL"},
		}},
		{"role": "assistant", "content": []map[string]any{
			{"type": "text", "text": "Tests failed in main_test.go."},
		}},
	}

	// Cleanly closed WAL database (no -wal/-shm files on disk).
	storePath := writeTestCursorStore(t, filepath.Join(tmp, "chat-closed"), "11111111-1111-1111-1111-111111111111", "New Agent", nowMs-5000, nowMs, msgs, false)

	sum, ok := inspectCursorStore(storePath)
	if !ok {
		t.Fatal("inspectCursorStore failed on cleanly closed store.db")
	}
	if sum.cwd != wsDir {
		t.Fatalf("cwd = %q, want %q", sum.cwd, wsDir)
	}
	if sum.title != "Inspect main.go and run tests" {
		t.Fatalf("title = %q, want first user query", sum.title)
	}

	tr := newTranscript(storePath, "cursor-store")
	tr.openTail()
	if len(tr.msgs) != 6 {
		t.Fatalf("got %d messages, want 6: %+v", len(tr.msgs), tr.msgs)
	}
	if tr.msgs[0].Kind != "user" || tr.msgs[0].Text != "Inspect main.go and run tests" {
		t.Fatalf("msg[0] = %+v", tr.msgs[0])
	}
	if tr.msgs[1].Kind != "thought" || !strings.Contains(tr.msgs[1].Text, "inspect main.go") {
		t.Fatalf("msg[1] = %+v", tr.msgs[1])
	}
	if tr.msgs[2].Kind != "assistant" || tr.msgs[2].Phase != "interim" {
		t.Fatalf("msg[2] = %+v (want interim assistant)", tr.msgs[2])
	}
	if tr.msgs[3].Kind != "tool" || tr.msgs[3].Status != "done" || !strings.Contains(tr.msgs[3].Output, "package main") {
		t.Fatalf("msg[3] = %+v (want completed Read tool)", tr.msgs[3])
	}
	if tr.msgs[4].Kind != "tool" || !tr.msgs[4].Error || tr.msgs[4].Status != "error" {
		t.Fatalf("msg[4] = %+v (want failed Shell tool)", tr.msgs[4])
	}
	if tr.msgs[5].Kind != "assistant" || tr.msgs[5].Phase != "" || tr.msgs[5].Text != "Tests failed in main_test.go." {
		t.Fatalf("msg[5] = %+v", tr.msgs[5])
	}
	if tr.update() {
		t.Fatal("unchanged store.db should report update() == false")
	}

	// Active WAL database with uncommitted WAL frames must read latest messages too.
	walStore := writeTestCursorStore(t, filepath.Join(tmp, "chat-wal"), "22222222-2222-2222-2222-222222222222", "WAL Chat", nowMs-5000, nowMs, msgs, true)
	trWAL := newTranscript(walStore, "cursor-store")
	trWAL.openTail()
	if len(trWAL.msgs) != 6 || trWAL.msgs[5].Text != "Tests failed in main_test.go." {
		t.Fatalf("WAL store read %d msgs (last=%+v), want all 6 including WAL tail", len(trWAL.msgs), trWAL.msgs[len(trWAL.msgs)-1])
	}

	// Long conversation pagination via openTail + earlierMessages.
	var longMsgs []map[string]any
	for i := 1; i <= 40; i++ {
		longMsgs = append(longMsgs,
			map[string]any{"role": "user", "content": []map[string]any{{"type": "text", "text": "<user_query>\nQuestion " + strconvFormatInt(int64(i)) + "\n</user_query>"}}},
			map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "Answer " + strconvFormatInt(int64(i))}}},
		)
	}
	longStore := writeTestCursorStore(t, filepath.Join(tmp, "chat-long"), "33333333-3333-3333-3333-333333333333", "Long", nowMs-5000, nowMs, longMsgs, false)
	trLong := newTranscript(longStore, "cursor-store")
	trLong.openTail()
	if len(trLong.msgs) != maxMessages {
		t.Fatalf("tail len = %d, want %d", len(trLong.msgs), maxMessages)
	}
	cur := trLong.earlierCursor()
	if cur <= 1 {
		t.Fatalf("earlierCursor = %d, want > 1", cur)
	}
	older, nextCur := earlierMessages(longStore, "cursor-store", cur, 15)
	if len(older) != 15 || nextCur <= 1 {
		t.Fatalf("first earlier page: len=%d nextCur=%d, want len=15 nextCur>1", len(older), nextCur)
	}
	oldest, topCur := earlierMessages(longStore, "cursor-store", nextCur, 15)
	if len(oldest) != 5 || topCur != 0 || oldest[0].Text != "Question 1" {
		t.Fatalf("top earlier page: len=%d topCur=%d first=%+v", len(oldest), topCur, oldest)
	}

	// Corrupt / empty / missing store.db tolerance.
	corrupt := filepath.Join(tmp, "corrupt", "store.db")
	_ = os.MkdirAll(filepath.Dir(corrupt), 0o700)
	_ = os.WriteFile(corrupt, []byte("not-a-sqlite-file"), 0o600)
	if _, ok := inspectCursorStore(corrupt); ok {
		t.Fatal("corrupt store.db must not validate")
	}
	trBad := newTranscript(corrupt, "cursor-store")
	trBad.openTail()
	if len(trBad.msgs) != 0 {
		t.Fatalf("corrupt store.db returned %d msgs", len(trBad.msgs))
	}
}

func TestCursorTranscriptJSONLParsing(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	p := filepath.Join(tmp, "transcript.jsonl")
	lines := strings.Join([]string{
		`{"role":"user","message":{"content":[{"type":"text","text":"<timestamp>Today</timestamp>\n<user_query>\nRefactor parser\n</user_query>"}]}}`,
		`{"role":"assistant","message":{"content":[{"type":"text","text":"Reading file now."},{"type":"tool_use","name":"Read","input":{"path":"parser.go"}}]}}`,
		`not valid json at all`,
		`{"role":"assistant","message":{"content":[{"type":"text","text":"Done refactoring."}]}}`,
		`{"type":"turn_ended","status":"success"}`,
		`{"role":"user","message":{"content":[{"type":"text","text":"Run check"}]}}`,
		`{"type":"turn_ended","status":"error","error":"Rate limit reached"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(p, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := firstUserLine(p, "cursor-transcript"); got != "Refactor parser" {
		t.Fatalf("firstUserLine = %q, want %q", got, "Refactor parser")
	}
	tr := newTranscript(p, "cursor-transcript")
	tr.openTail()
	if len(tr.msgs) != 6 {
		t.Fatalf("got %d msgs, want 6: %+v", len(tr.msgs), tr.msgs)
	}
	if tr.msgs[0].Kind != "user" || tr.msgs[0].Text != "Refactor parser" {
		t.Fatalf("msg[0] = %+v", tr.msgs[0])
	}
	if tr.msgs[1].Kind != "assistant" || tr.msgs[1].Phase != "interim" {
		t.Fatalf("msg[1] = %+v", tr.msgs[1])
	}
	if tr.msgs[2].Kind != "tool" || tr.msgs[2].Name != "Read" || tr.msgs[2].Status != "done" {
		t.Fatalf("msg[2] = %+v", tr.msgs[2])
	}
	if tr.msgs[3].Kind != "assistant" || tr.msgs[3].Text != "Done refactoring." {
		t.Fatalf("msg[3] = %+v", tr.msgs[3])
	}
	if tr.msgs[4].Kind != "user" || tr.msgs[4].Text != "Run check" {
		t.Fatalf("msg[4] = %+v", tr.msgs[4])
	}
	if tr.msgs[5].Kind != "assistant" || !tr.msgs[5].Error || !strings.Contains(tr.msgs[5].Text, "Rate limit reached") {
		t.Fatalf("msg[5] = %+v", tr.msgs[5])
	}
}

func writeTestCursorIDEStorage(t *testing.T, userDir string, workspaces map[string]string, headers []struct {
	id, wsID, title      string
	created, updated     int64
	archived, sub, draft bool
}) {
	t.Helper()
	for wsID, folder := range workspaces {
		wsDir := filepath.Join(userDir, "workspaceStorage", wsID)
		if err := os.MkdirAll(wsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(map[string]string{"folder": "file://" + folder})
		if err := os.WriteFile(filepath.Join(wsDir, "workspace.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gdir := filepath.Join(userDir, "globalStorage")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(gdir, "state.vscdb"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE composerHeaders (composerId TEXT PRIMARY KEY, workspaceId TEXT, createdAt INTEGER, lastUpdatedAt INTEGER, isArchived INTEGER, isSubagent INTEGER, value TEXT)`); err != nil {
		t.Fatal(err)
	}
	for _, h := range headers {
		val, _ := json.Marshal(map[string]any{"name": h.title, "isDraft": h.draft})
		arch, sub := 0, 0
		if h.archived {
			arch = 1
		}
		if h.sub {
			sub = 1
		}
		if _, err := db.Exec(`INSERT INTO composerHeaders VALUES (?, ?, ?, ?, ?, ?, ?)`, h.id, h.wsID, h.created, h.updated, arch, sub, string(val)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCursorDesktopDiscoveryDedupAndBoundaries(t *testing.T) {
	setupTCCGuardTest(t)
	forgetCursorCaches()
	t.Cleanup(forgetCursorCaches)

	home := t.TempDir()
	t.Setenv("CURSOR_CONFIG_DIR", "")
	t.Setenv("CURSOR_DATA_DIR", "")
	desktopGOOS = "darwin"
	macOSFDAProbeFn = func(string) bool { return false }

	project := filepath.Join(home, "work", "sample-app")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	missingDir := filepath.Join(home, "work", "deleted-app")
	now := time.Now()
	nowMs := now.UnixMilli()

	const (
		cliActive   = "11111111-1111-4111-8111-111111111111"
		cliMissing  = "22222222-2222-4222-8222-222222222222"
		cliSubagent = "33333333-3333-4333-8333-333333333333"
		cliCollie   = "44444444-4444-4444-8444-444444444444"
		cliStale    = "55555555-5555-4555-8555-555555555555"
		cliBothACP  = "66666666-6666-4666-8666-666666666666"
		ideEnriched = "77777777-7777-4777-8777-777777777777"
		ideArchived = "88888888-8888-4888-8888-888888888888"
		ideFallback = "99999999-9999-4999-8999-999999999999"
	)

	wsHash := cursorWorkspaceHash(project)
	chatsBase := filepath.Join(home, ".cursor", "chats", wsHash)
	acpBase := filepath.Join(home, ".cursor", "acp-sessions")

	// 1. Active resting CLI chat (cwd via <user_info>, generic "New Agent" falls back to first user prompt).
	writeTestCursorStore(t, filepath.Join(chatsBase, cliActive), cliActive, "New Agent", nowMs-60000, nowMs-1000, []map[string]any{
		{"role": "user", "content": "<user_info>\nWorkspace Path: " + project + "\n</user_info>"},
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "<user_query>\nBuild health endpoint\n</user_query>"}}},
		{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "Implemented /healthz."}}},
	}, false)

	// Also place a duplicate transcript mirror for cliActive under projects/agent-transcripts: must deduplicate to CLI row!
	dupTr := filepath.Join(home, ".cursor", "projects", "sample-app", "agent-transcripts", cliActive, cliActive+".jsonl")
	_ = os.MkdirAll(filepath.Dir(dupTr), 0o700)
	_ = os.WriteFile(dupTr, []byte(`{"role":"user","message":{"content":[{"type":"text","text":"Build health endpoint"}]}}`+"\n"), 0o600)

	// 2. CLI chat whose workspace no longer exists -> readable, CanTakeOver == false.
	missingDirChat := filepath.Join(home, ".cursor", "chats", cursorWorkspaceHash(missingDir), cliMissing)
	writeTestCursorStore(t, missingDirChat, cliMissing, "Deleted Workspace Chat", nowMs-50000, nowMs-2000, []map[string]any{
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "Old question"}}},
	}, false)
	writeTestCursorSidecar(t, missingDirChat, map[string]any{
		"schemaVersion": 1, "createdAtMs": nowMs - 50000, "updatedAtMs": nowMs - 2000, "hasConversation": true, "cwd": missingDir,
	})

	// 3. Subagent CLI chat -> filtered out.
	subChat := filepath.Join(chatsBase, cliSubagent)
	writeTestCursorStore(t, subChat, cliSubagent, "Subagent", nowMs-40000, nowMs-3000, []map[string]any{
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "Subagent prompt"}}},
	}, false)
	writeTestCursorSidecar(t, subChat, map[string]any{
		"schemaVersion": 1, "createdAtMs": nowMs - 40000, "updatedAtMs": nowMs - 3000, "hasConversation": true, "isSubagent": true, "cwd": project,
	})

	// 4. Collie-owned Cursor worker/router chat -> filtered out.
	writeTestCursorStore(t, filepath.Join(chatsBase, cliCollie), cliCollie, "New Agent", nowMs-30000, nowMs-4000, []map[string]any{
		{"role": "user", "content": "<user_info>\nWorkspace Path: " + project + "\n</user_info>"},
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "<user_query>\n[collie] Session start. Read ROUTER.md.\n</user_query>"}}},
	}, false)

	// 5. Stale CLI chat (> 7 days old) -> filtered out.
	stalePath := writeTestCursorStore(t, filepath.Join(chatsBase, cliStale), cliStale, "Stale Chat", now.Add(-10*24*time.Hour).UnixMilli(), now.Add(-10*24*time.Hour).UnixMilli(), []map[string]any{
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "Ancient prompt"}}},
	}, false)
	oldTime := now.Add(-desktopWindow - 24*time.Hour)
	_ = os.Chtimes(stalePath, oldTime, oldTime)

	// 6. Session in BOTH chats/ and acp-sessions/ -> deduplicated, newer copy wins (acp-sessions).
	writeTestCursorStore(t, filepath.Join(chatsBase, cliBothACP), cliBothACP, "Older CLI Copy", nowMs-80000, nowMs-70000, []map[string]any{
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "Initial turn"}}},
	}, false)
	acpChatDir := filepath.Join(acpBase, cliBothACP)
	acpStore := writeTestCursorStore(t, acpChatDir, cliBothACP, "Resumed ACP Copy", nowMs-80000, nowMs-500, []map[string]any{
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "Initial turn"}}},
		{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "Continued in ACP"}}},
	}, false)
	writeTestCursorSidecar(t, acpChatDir, map[string]any{"schemaVersion": 1, "cwd": project, "title": "Resumed ACP Copy"})

	// 7. Cursor IDE transcripts + state.vscdb enrichment.
	for id, prompt := range map[string]string{
		ideEnriched: "Help design caching layer",
		ideArchived: "Archived discussion",
		ideFallback: "Standalone IDE transcript without DB entry",
	} {
		p := filepath.Join(home, ".cursor", "projects", "sample-app", "agent-transcripts", id, id+".jsonl")
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		line := `{"role":"user","message":{"content":[{"type":"text","text":"<user_query>\n` + prompt + `\n</user_query>"}]}}` + "\n" +
			`{"role":"assistant","message":{"content":[{"type":"text","text":"Sure!"}]}}` + "\n"
		if err := os.WriteFile(p, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeTestCursorIDEStorage(t, filepath.Join(home, "Library", "Application Support", "Cursor", "User"),
		map[string]string{"ws1": project},
		[]struct {
			id, wsID, title      string
			created, updated     int64
			archived, sub, draft bool
		}{
			{id: ideEnriched, wsID: "ws1", title: "Caching layer design", created: nowMs - 20000, updated: nowMs - 300},
			{id: ideArchived, wsID: "ws1", title: "Archived discussion", created: nowMs - 20000, updated: nowMs - 400, archived: true},
		},
	)

	s := &Server{home: home}
	rows := s.desktopSessions(nil, map[string]bool{}, now)
	bySession := map[string]*External{}
	for _, e := range rows {
		bySession[e.Session] = e
	}

	if len(rows) != 5 {
		t.Fatalf("got %d rows, want 5 (cliActive, cliMissing, cliBothACP, ideEnriched, ideFallback); got keys=%v", len(rows), func() []string {
			var ks []string
			for k := range bySession {
				ks = append(ks, k)
			}
			return ks
		}())
	}

	// Verify cliActive
	e1 := bySession[cliActive]
	if e1 == nil || e1.ID != "cu-cli-"+cliActive || e1.Kind != "cursor" || e1.App != appCursorCLI ||
		e1.Title != "Build health endpoint" || e1.Cwd != project || e1.Live || e1.CanSend || !e1.CanTakeOver {
		t.Fatalf("cliActive row mismatch: %+v", e1)
	}

	// Verify cliMissing
	e2 := bySession[cliMissing]
	if e2 == nil || e2.CanTakeOver || !strings.Contains(e2.ReadOnly, "工作目录") {
		t.Fatalf("cliMissing row mismatch: %+v", e2)
	}

	// Verify cliBothACP deduplicated to newer ACP copy
	e3 := bySession[cliBothACP]
	if e3 == nil || e3.path != acpStore || e3.Title != "Resumed ACP Copy" || !e3.CanTakeOver {
		t.Fatalf("cliBothACP row mismatch: %+v", e3)
	}

	// Verify ideEnriched
	e4 := bySession[ideEnriched]
	if e4 == nil || e4.ID != "cu-"+ideEnriched || e4.App != appCursor || e4.Title != "Caching layer design" ||
		e4.Cwd != project || e4.CanTakeOver || e4.CanSend || e4.ReadOnly == "" {
		t.Fatalf("ideEnriched row mismatch: %+v", e4)
	}

	// Verify ideFallback (no state.vscdb row)
	e5 := bySession[ideFallback]
	if e5 == nil || e5.ID != "cu-"+ideFallback || e5.App != appCursor ||
		e5.Title != "Standalone IDE transcript without DB entry" || e5.CanTakeOver {
		t.Fatalf("ideFallback row mismatch: %+v", e5)
	}

	// Verify live listed session is excluded (no duplicate when already running).
	deduped := s.desktopSessions(nil, map[string]bool{cliActive: true}, now)
	if len(deduped) != 4 {
		t.Fatalf("listed session duplicated: got %d rows, want 4", len(deduped))
	}

	// Verify HTTP snapshot endpoint works for both cursor-store and cursor-transcript,
	// and takeover rejects read-only Cursor IDE sessions with 409.
	externalCache.Lock()
	externalCache.snapshot.Store(&externalSnapshot{at: time.Now(), list: rows})
	externalCache.Unlock()
	t.Cleanup(forgetExternalSessions)

	for _, id := range []string{"cu-cli-" + cliActive, "cu-" + ideEnriched} {
		req := httptest.NewRequest("GET", "/api/external/"+id+"/snapshot", nil)
		req.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		s.externalSnapshot(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("snapshot %s status = %d body=%s", id, rec.Code, rec.Body.String())
		}
		var patch msgPatch
		if err := json.Unmarshal(rec.Body.Bytes(), &patch); err != nil || len(patch.Msgs) == 0 {
			t.Fatalf("snapshot %s returned empty/invalid patch: %s", id, rec.Body.String())
		}
	}

	req := httptest.NewRequest("POST", "/api/external/cu-"+ideEnriched+"/takeover", nil)
	req.SetPathValue("id", "cu-"+ideEnriched)
	rec := httptest.NewRecorder()
	s.takeOverExternal(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("IDE takeover status = %d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestCursorProcessDetectionAndResumeArgs(t *testing.T) {
	t.Parallel()
	const sid = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"

	cases := []struct {
		name string
		p    *proc
		want string
	}{
		{"cursor-agent interactive", &proc{name: "cursor-agent", args: []string{"/usr/local/bin/cursor-agent"}}, "cursor"},
		{"cursor-agent resume", &proc{name: "cursor-agent", args: []string{"cursor-agent", "--resume", sid}}, "cursor"},
		{"agent symlink with cursor-agent script", &proc{name: "agent", args: []string{"/home/u/.local/bin/agent", "--disable-sigusr1", "/home/u/.local/share/cursor-agent/versions/2026.12.04/index.js"}}, "cursor"},
		{"generic unrelated agent binary", &proc{name: "agent", args: []string{"/usr/sbin/agent", "--daemon"}}, ""},
		{"cursor-agent acp non-interactive", &proc{name: "cursor-agent", args: []string{"cursor-agent", "--force", "acp"}}, ""},
		{"cursor-agent print mode", &proc{name: "cursor-agent", args: []string{"cursor-agent", "-p", "hello"}}, ""},
		{"cursor-agent ls", &proc{name: "cursor-agent", args: []string{"cursor-agent", "ls"}}, ""},
		{"cursor-agent version", &proc{name: "cursor-agent", args: []string{"cursor-agent", "--version"}}, ""},
	}
	for _, tc := range cases {
		if got := externalKindOf(tc.p); got != tc.want {
			t.Errorf("%s: externalKindOf = %q, want %q", tc.name, got, tc.want)
		}
	}

	if got := cursorResumeArg([]string{"cursor-agent", "--resume", sid}); got != sid {
		t.Fatalf("cursorResumeArg split = %q, want %q", got, sid)
	}
	if got := cursorResumeArg([]string{"cursor-agent", "--resume=" + sid}); got != sid {
		t.Fatalf("cursorResumeArg eq = %q, want %q", got, sid)
	}
	if got := cursorResumeArg([]string{"cursor-agent", "--resume", "not-a-uuid"}); got != "" {
		t.Fatalf("cursorResumeArg invalid = %q, want empty", got)
	}
	if got := collieBridgeCursorSession([]string{"collie", "_bridge", "cursor", "--force", "--resume", sid}); got != sid {
		t.Fatalf("collieBridgeCursorSession = %q, want %q", got, sid)
	}
	if got := resumeArgs("cursor", sid); !slices.Equal(got, []string{"--resume", sid}) {
		t.Fatalf("resumeArgs(cursor) = %v, want [--resume %s]", got, sid)
	}
}

func TestLocateExternalCursor(t *testing.T) {
	setupTCCGuardTest(t)
	forgetCursorCaches()
	t.Cleanup(forgetCursorCaches)

	home := t.TempDir()
	t.Setenv("CURSOR_CONFIG_DIR", "")
	ws := filepath.Join(home, "proj")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	const (
		freshID  = "12121212-1212-4212-8212-121212121212"
		resumeID = "34343434-3434-4434-8434-343434343434"
	)
	wsHash := cursorWorkspaceHash(ws)
	freshPath := writeTestCursorStore(t, filepath.Join(home, ".cursor", "chats", wsHash, freshID), freshID, "New Agent", now.UnixMilli(), now.UnixMilli(), []map[string]any{
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "<user_query>\nLive terminal chat\n</user_query>"}}},
	}, false)
	resumePath := writeTestCursorStore(t, filepath.Join(home, ".cursor", "chats", wsHash, resumeID), resumeID, "Resumed Chat", now.Add(-time.Hour).UnixMilli(), now.Add(-time.Hour).UnixMilli(), []map[string]any{
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "Earlier prompt"}}},
	}, false)
	_ = os.Chtimes(resumePath, now.Add(-time.Hour), now.Add(-time.Hour))

	s := &Server{home: home}

	// Explicit --resume locates older chat directly.
	e1 := &External{Kind: "cursor", Cwd: ws, Started: now}
	s.locateExternal(e1, &proc{args: []string{"cursor-agent", "--resume", resumeID}})
	if e1.Session != resumeID || e1.path != resumePath || e1.format != "cursor-store" || e1.Title != "Resumed Chat" {
		t.Fatalf("explicit resume locate mismatch: %+v", e1)
	}

	// Fresh session without --resume locates newest chat in cwd active since start.
	e2 := &External{Kind: "cursor", Cwd: ws, Started: now.Add(-2 * time.Second)}
	s.locateExternal(e2, &proc{args: []string{"cursor-agent"}})
	if e2.Session != freshID || e2.path != freshPath || e2.format != "cursor-store" || e2.Title != "Live terminal chat" {
		t.Fatalf("fresh locate mismatch: %+v", e2)
	}
}

func TestPrepareCursorACPResume(t *testing.T) {
	setupTCCGuardTest(t)
	forgetCursorCaches()
	t.Cleanup(forgetCursorCaches)

	home := t.TempDir()
	t.Setenv("CURSOR_CONFIG_DIR", "")
	ws := filepath.Join(home, "repo")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	const sid = "abababab-abab-4bab-8bab-abababababab"
	nowMs := time.Now().UnixMilli()
	srcDir := filepath.Join(home, ".cursor", "chats", cursorWorkspaceHash(ws), sid)
	srcStore := writeTestCursorStore(t, srcDir, sid, "Takeover Chat", nowMs-10000, nowMs, []map[string]any{
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "<user_query>\nFirst turn\n</user_query>"}}},
		{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "First reply"}}},
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "<user_query>\nSecond turn in WAL\n</user_query>"}}},
	}, true)

	origBytes, err := os.ReadFile(srcStore)
	if err != nil {
		t.Fatal(err)
	}

	s := &Server{home: home}
	if err := s.prepareCursorACPResume(sid, ws, "Takeover Chat", srcStore); err != nil {
		t.Fatalf("prepareCursorACPResume failed: %v", err)
	}

	// Source store.db must remain untouched.
	afterBytes, err := os.ReadFile(srcStore)
	if err != nil {
		t.Fatal(err)
	}
	if string(origBytes) != string(afterBytes) {
		t.Fatal("source chats/ store.db was modified during ACP resume staging")
	}

	// Staged acp-sessions store.db must contain all messages including WAL turn.
	acpDir := filepath.Join(home, ".cursor", "acp-sessions", sid)
	acpStore := filepath.Join(acpDir, "store.db")
	tr := newTranscript(acpStore, "cursor-store")
	tr.openTail()
	if len(tr.msgs) != 3 || tr.msgs[2].Text != "Second turn in WAL" {
		t.Fatalf("staged ACP store has %d msgs (%+v), want 3 including WAL turn", len(tr.msgs), tr.msgs)
	}

	metaBytes, err := os.ReadFile(filepath.Join(acpDir, "meta.json"))
	if err != nil {
		t.Fatalf("missing staged meta.json: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatalf("invalid meta.json: %v", err)
	}
	if meta["cwd"] != ws || meta["title"] != "Takeover Chat" {
		t.Fatalf("meta.json = %+v, want cwd=%q title=%q", meta, ws, "Takeover Chat")
	}

	// Idempotent when already staged.
	if err := s.prepareCursorACPResume(sid, ws, "Different Title", srcStore); err != nil {
		t.Fatalf("second prepareCursorACPResume failed: %v", err)
	}

	// Rejects invalid ID and missing store.db.
	if err := s.prepareCursorACPResume("../bad", ws, "", ""); err == nil {
		t.Fatal("expected error for invalid session id")
	}
	if err := s.prepareCursorACPResume("ffffffff-ffff-4fff-8fff-ffffffffffff", ws, "", ""); err == nil {
		t.Fatal("expected error for missing store.db")
	}
}

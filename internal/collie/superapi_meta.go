package collie

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// resolveEntityMetaActor determines the validated provenance actor for an HTTP
// metadata write. Non-owner callers (paired machines / remote workers) cannot
// claim "human".
func (s *Server) resolveEntityMetaActor(r *http.Request, explicitActor string, fallbackAgent bool) (string, int, error) {
	owner := s.isOwnerInteraction(r)
	raw := strings.TrimSpace(explicitActor)
	if raw == "" && r != nil {
		raw = strings.TrimSpace(r.Header.Get("X-Collie-Actor"))
	}
	if raw != "" {
		actor, err := normalizeEntityMetaActor(raw)
		if err != nil {
			return "", http.StatusBadRequest, err
		}
		if actor == metaProvenanceHuman && !owner {
			return "", http.StatusForbidden, fmt.Errorf("actor %q requires Hub owner or paired browser authentication", metaProvenanceHuman)
		}
		return actor, 0, nil
	}
	if fallbackAgent {
		return metaProvenanceCollie, 0, nil
	}
	if owner {
		return metaProvenanceHuman, 0, nil
	}
	return metaProvenanceCollie, 0, nil
}

type patchEntityMetaRequest struct {
	Set           map[string]string `json:"set,omitempty"`
	Unset         []string          `json:"unset,omitempty"`
	Force         bool              `json:"force,omitempty"`
	ApprovalToken string            `json:"approval_token,omitempty"`
	Actor         string            `json:"actor,omitempty"`
}

func (s *Server) superPatchEntityMeta(w http.ResponseWriter, r *http.Request) {
	kind := strings.ToLower(strings.TrimSpace(r.PathValue("kind")))
	id := strings.TrimSpace(r.PathValue("id"))
	switch kind {
	case "worker", "thread", "entry", "timer":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": fmt.Sprintf("unsupported entity kind %q (expected worker, thread, entry, or timer)", kind),
		})
		return
	}
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "entity id is required"})
		return
	}
	var body patchEntityMetaRequest
	if !decode(w, r, &body) {
		return
	}
	actor, actorStatus, err := s.resolveEntityMetaActor(r, body.Actor, false)
	if err != nil {
		writeJSON(w, actorStatus, map[string]any{"error": err.Error()})
		return
	}

	sp := s.sup
	sp.mu.Lock()
	curMeta, curProv, found := sp.entityMetaSnapshotLocked(kind, id)
	if !found {
		sp.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("%s %q not found", kind, id)})
		return
	}
	nextMeta, nextProv, protected, err := planEntityMetaPatch(curMeta, curProv, body.Set, body.Unset, actor)
	if err != nil {
		sp.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if len(protected) > 0 {
		if !body.Force {
			sp.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":          fmt.Sprintf("meta key(s) %s protected (written by human); pass force=true with approval_token to modify", strings.Join(protected, ", ")),
				"code":           "meta_human_protected",
				"protected_keys": protected,
			})
			return
		}
		tok := strings.TrimSpace(body.ApprovalToken)
		if tok == "" {
			sp.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":          "force=true on human-protected meta requires an active approval_token",
				"code":           "approval_required",
				"protected_keys": protected,
			})
			return
		}
		sp.mu.Unlock()
		if err := sp.consumeApprovalToken(tok, approvalActionAny, kind+":"+id); err != nil {
			writeJSON(w, approvalHTTPStatus(err), map[string]any{
				"error": err.Error(),
				"code":  approvalErrCode(err),
			})
			return
		}
		// Re-lock and re-plan after consuming approval token so concurrent
		// changes are respected cleanly.
		sp.mu.Lock()
		curMeta, curProv, found = sp.entityMetaSnapshotLocked(kind, id)
		if !found {
			sp.mu.Unlock()
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("%s %q not found", kind, id)})
			return
		}
		nextMeta, nextProv, _, err = planEntityMetaPatch(curMeta, curProv, body.Set, body.Unset, actor)
		if err != nil {
			sp.mu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if !sp.applyEntityMetaLocked(kind, id, nextMeta, nextProv) {
		sp.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("%s %q not found", kind, id)})
		return
	}
	sp.changedLocked()
	respMeta := cloneStringMap(nextMeta)
	respProv := cloneStringMap(nextProv)
	sp.mu.Unlock()

	resp := map[string]any{
		"ok":   true,
		"kind": kind,
		"id":   id,
	}
	if len(respMeta) > 0 {
		resp["meta"] = respMeta
	}
	if len(respProv) > 0 {
		resp["meta_provenance"] = respProv
	}
	writeJSON(w, http.StatusOK, resp)
}

func (sp *Super) entityMetaSnapshotLocked(kind, id string) (map[string]string, map[string]string, bool) {
	if sp == nil || sp.st == nil {
		return nil, nil, false
	}
	switch kind {
	case "worker":
		w := sp.st.Workers[id]
		if w == nil {
			return nil, nil, false
		}
		return cloneStringMap(w.Meta), cloneStringMap(w.MetaProvenance), true
	case "thread":
		th := sp.st.Threads[id]
		if th == nil {
			return nil, nil, false
		}
		return cloneStringMap(th.Meta), cloneStringMap(th.MetaProvenance), true
	case "entry":
		e := sp.entryByIDCachedLocked(id)
		if e == nil {
			return nil, nil, false
		}
		return cloneStringMap(e.Meta), cloneStringMap(e.MetaProvenance), true
	case "timer":
		for _, tm := range sp.st.Timers {
			if tm != nil && tm.ID == id {
				return cloneStringMap(tm.Meta), cloneStringMap(tm.MetaProvenance), true
			}
		}
		return nil, nil, false
	default:
		return nil, nil, false
	}
}

func (sp *Super) applyEntityMetaLocked(kind, id string, meta, prov map[string]string) bool {
	if sp == nil || sp.st == nil {
		return false
	}
	switch kind {
	case "worker":
		w := sp.st.Workers[id]
		if w == nil {
			return false
		}
		w.Meta = cloneStringMap(meta)
		w.MetaProvenance = cloneStringMap(prov)
		return true
	case "thread":
		th := sp.st.Threads[id]
		if th == nil {
			return false
		}
		th.Meta = cloneStringMap(meta)
		th.MetaProvenance = cloneStringMap(prov)
		return true
	case "entry":
		e := sp.entryByIDCachedLocked(id)
		if e == nil {
			return false
		}
		e.Meta = cloneStringMap(meta)
		e.MetaProvenance = cloneStringMap(prov)
		sp.persistEntryMutationLocked(e)
		return true
	case "timer":
		for _, tm := range sp.st.Timers {
			if tm != nil && tm.ID == id {
				tm.Meta = cloneStringMap(meta)
				tm.MetaProvenance = cloneStringMap(prov)
				return true
			}
		}
		return false
	default:
		return false
	}
}

func (s *Server) superQueryEntityMeta(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	key := strings.TrimSpace(q.Get("key"))
	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "key query parameter is required"})
		return
	}
	if err := validateEntityMetaKey(key, true); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	hasValue := q.Has("value")
	value := q.Get("value")
	kindFilter := strings.ToLower(strings.TrimSpace(q.Get("kind")))
	if kindFilter != "" && kindFilter != "worker" && kindFilter != "thread" && kindFilter != "entry" && kindFilter != "timer" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": fmt.Sprintf("unsupported kind %q (expected worker, thread, entry, or timer)", kindFilter),
		})
		return
	}

	matches := func(m map[string]string) bool {
		if len(m) == 0 {
			return false
		}
		v, ok := m[key]
		if !ok {
			return false
		}
		return !hasValue || v == value
	}

	workers := []string{}
	threads := []string{}
	entries := []string{}
	timers := []string{}

	sp := s.sup
	sp.mu.Lock()
	if kindFilter == "" || kindFilter == "worker" {
		for name, wk := range sp.st.Workers {
			if wk != nil && matches(wk.Meta) {
				workers = append(workers, name)
			}
		}
	}
	if kindFilter == "" || kindFilter == "thread" {
		for id, th := range sp.st.Threads {
			if th != nil && matches(th.Meta) {
				threads = append(threads, id)
			}
		}
	}
	if kindFilter == "" || kindFilter == "entry" {
		seen := map[string]bool{}
		for _, e := range sp.st.Entries {
			if e != nil && e.ID != "" && !seen[e.ID] && matches(e.Meta) {
				seen[e.ID] = true
				entries = append(entries, e.ID)
			}
		}
		for id, e := range sp.entryCache {
			if e != nil && !seen[id] && matches(e.Meta) {
				seen[id] = true
				entries = append(entries, id)
			}
		}
	}
	if kindFilter == "" || kindFilter == "timer" {
		for _, tm := range sp.st.Timers {
			if tm != nil && tm.ID != "" && matches(tm.Meta) {
				timers = append(timers, tm.ID)
			}
		}
	}
	sp.mu.Unlock()

	sort.Strings(workers)
	sort.Strings(threads)
	sort.Strings(entries)
	sort.Strings(timers)

	resp := map[string]any{
		"key": key,
	}
	if hasValue {
		resp["value"] = value
	}
	if kindFilter == "" || kindFilter == "worker" {
		resp["workers"] = workers
	}
	if kindFilter == "" || kindFilter == "thread" {
		resp["threads"] = threads
	}
	if kindFilter == "" || kindFilter == "entry" {
		resp["entries"] = entries
	}
	if kindFilter == "" || kindFilter == "timer" {
		resp["timers"] = timers
	}
	writeJSON(w, http.StatusOK, resp)
}

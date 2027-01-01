package collie

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// upFrontSize is what every session reads up front (excluding messages.md), in bytes:
// instructions.md, notes/index.md, tasks/index.md (and legacy memory.md until migrated).
// Individual memory/tasks/<slug>.md files are loaded on demand and audited per-file.
func (sp *Super) upFrontSize() int64 {
	var n int64
	add := func(p string) {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			n += fi.Size()
		}
	}
	dir := sp.memDir()
	add(filepath.Join(dir, "instructions.md"))
	add(filepath.Join(dir, "notes", "index.md"))
	add(filepath.Join(dir, "tasks", tasksIndexFile))
	add(filepath.Join(sp.routerDir(), "memory.md")) // the old single file, until migrated
	return n
}

type memFileStat struct {
	Path  string
	Kind  string // "up_front" | "task" | "note"
	Bytes int64
	Limit int64
}

type memoryBudgetReport struct {
	UpFrontBytes  int64
	UpFrontLimit  int64
	MessagesBytes int64
	OpenTasks     int
	UpFrontFiles  []memFileStat
	Oversized     []memFileStat
}

func (r memoryBudgetReport) HasViolations() bool {
	return r.UpFrontBytes > r.UpFrontLimit || len(r.Oversized) > 0
}

func formatMemoryKB(n int64) string {
	return fmt.Sprintf("%.1f KB", float64(n)/1024.0)
}

func (r memoryBudgetReport) formatUpFrontBreakdown() string {
	if len(r.UpFrontFiles) == 0 {
		return ""
	}
	parts := make([]string, 0, len(r.UpFrontFiles))
	for _, f := range r.UpFrontFiles {
		parts = append(parts, fmt.Sprintf("%s (%s)", f.Path, formatMemoryKB(f.Bytes)))
	}
	return strings.Join(parts, ", ")
}

func (r memoryBudgetReport) formatOversized() string {
	if len(r.Oversized) == 0 {
		return ""
	}
	parts := make([]string, 0, len(r.Oversized))
	for _, f := range r.Oversized {
		parts = append(parts, fmt.Sprintf("%s (%s > %s)", f.Path, formatMemoryKB(f.Bytes), formatMemoryKB(f.Limit)))
	}
	return strings.Join(parts, ", ")
}

func (r memoryBudgetReport) dreamStatsLine() string {
	var b strings.Builder
	fmt.Fprintf(&b, "- %s up-front %s / %s", dreamVolumePrefix, formatMemoryKB(r.UpFrontBytes), formatMemoryKB(r.UpFrontLimit))
	if r.UpFrontBytes > r.UpFrontLimit {
		b.WriteString(" (over budget)")
	}
	if bd := r.formatUpFrontBreakdown(); bd != "" {
		fmt.Fprintf(&b, " [%s]", bd)
	}
	fmt.Fprintf(&b, "; messages %s; open tasks %d", formatMemoryKB(r.MessagesBytes), r.OpenTasks)
	if len(r.Oversized) > 0 {
		fmt.Fprintf(&b, "; oversized: %s", r.formatOversized())
	}
	b.WriteString(".")
	return b.String()
}

func (r memoryBudgetReport) handoverWarningZH() string {
	var parts []string
	if r.UpFrontBytes > r.UpFrontLimit {
		parts = append(parts, fmt.Sprintf("前置记忆 %s 超过 %s 上限", formatMemoryKB(r.UpFrontBytes), formatMemoryKB(r.UpFrontLimit)))
	}
	if len(r.Oversized) > 0 {
		names := make([]string, 0, len(r.Oversized))
		for _, f := range r.Oversized {
			names = append(names, fmt.Sprintf("%s %s", f.Path, formatMemoryKB(f.Bytes)))
		}
		parts = append(parts, "超标文件："+strings.Join(names, "、"))
	}
	return strings.Join(parts, "；")
}

func isDreamStatsLine(l string) bool {
	for _, p := range []string{dreamVolumePrefix, dreamVolumePrefixZH} {
		if _, ok := trimDreamPrefix(l, p); ok {
			return true
		}
	}
	return false
}

// auditMemoryBudget computes up-front memory usage against upFrontBudget
// and checks every open task (>taskFileBudget) and top-level topic note (>noteFileBudget).
func (sp *Super) auditMemoryBudget() memoryBudgetReport {
	rep := memoryBudgetReport{
		UpFrontLimit:  upFrontBudget,
		MessagesBytes: sp.messagesSize(),
	}
	dir := sp.memDir()
	addUpFront := func(rel, abs string) {
		if fi, err := os.Stat(abs); err == nil && !fi.IsDir() {
			rep.UpFrontBytes += fi.Size()
			rep.UpFrontFiles = append(rep.UpFrontFiles, memFileStat{
				Path:  rel,
				Kind:  "up_front",
				Bytes: fi.Size(),
				Limit: upFrontBudget,
			})
		}
	}
	addUpFront("instructions.md", filepath.Join(dir, "instructions.md"))
	addUpFront("notes/index.md", filepath.Join(dir, "notes", "index.md"))
	addUpFront(tasksIndexRelPath, filepath.Join(dir, "tasks", tasksIndexFile))
	addUpFront("memory.md", filepath.Join(sp.routerDir(), "memory.md"))
	sort.Slice(rep.UpFrontFiles, func(i, j int) bool {
		if rep.UpFrontFiles[i].Bytes != rep.UpFrontFiles[j].Bytes {
			return rep.UpFrontFiles[i].Bytes > rep.UpFrontFiles[j].Bytes
		}
		return rep.UpFrontFiles[i].Path < rep.UpFrontFiles[j].Path
	})

	tasks := sp.openTasks()
	rep.OpenTasks = len(tasks)
	for _, name := range tasks {
		p := filepath.Join(dir, "tasks", name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Size() > taskFileBudget {
			rep.Oversized = append(rep.Oversized, memFileStat{
				Path:  "tasks/" + name,
				Kind:  "task",
				Bytes: fi.Size(),
				Limit: taskFileBudget,
			})
		}
	}

	if noteMatches, _ := filepath.Glob(filepath.Join(dir, "notes", "*.md")); len(noteMatches) > 0 {
		for _, p := range noteMatches {
			base := filepath.Base(p)
			if strings.EqualFold(base, "index.md") {
				continue
			}
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Size() > noteFileBudget {
				rep.Oversized = append(rep.Oversized, memFileStat{
					Path:  "notes/" + base,
					Kind:  "note",
					Bytes: fi.Size(),
					Limit: noteFileBudget,
				})
			}
		}
	}

	sort.Slice(rep.Oversized, func(i, j int) bool {
		if rep.Oversized[i].Bytes != rep.Oversized[j].Bytes {
			return rep.Oversized[i].Bytes > rep.Oversized[j].Bytes
		}
		return rep.Oversized[i].Path < rep.Oversized[j].Path
	})
	return rep
}

// writeDreamNoteMetadata inventories top-level topic notes without opening them.
func (sp *Super) writeDreamNoteMetadata(b *strings.Builder) {
	entries, err := os.ReadDir(filepath.Join(sp.memDir(), "notes"))
	if err != nil {
		return
	}
	wroteHeader := false
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || strings.HasPrefix(name, ".") ||
			!strings.EqualFold(filepath.Ext(name), ".md") || strings.EqualFold(name, "index.md") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if !wroteHeader {
			b.WriteString("\n\n## Topic note metadata\n\n")
			wroteHeader = true
		}
		fmt.Fprintf(b, "- %q | %d bytes | modified %s\n", "notes/"+name, info.Size(), info.ModTime().UTC().Format(time.RFC3339Nano))
	}
}

// messagesSize is the size of memory/messages.md (written automatically by the hub).
func (sp *Super) messagesSize() int64 {
	if fi, err := os.Stat(filepath.Join(sp.memDir(), "messages.md")); err == nil {
		return fi.Size()
	}
	return 0
}

// loadedSize is everything a session reads up front (upFrontSize + messages.md), in bytes.
func (sp *Super) loadedSize() int64 {
	return sp.upFrontSize() + sp.messagesSize()
}

func (sp *Super) legacyMemory() bool {
	return isFile(filepath.Join(sp.routerDir(), "memory.md"))
}

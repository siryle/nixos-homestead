package stackpier

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

const maxStackRevisions = 30

// StackRevision stores an immutable point-in-time snapshot of a managed stack's Compose and .env.
type StackRevision struct {
	ID            string `json:"id"`
	CreatedAt     string `json:"createdAt"`
	Reason        string `json:"reason"`
	Description   string `json:"description,omitempty"`
	Compose       string `json:"compose"`
	Env           string `json:"env,omitempty"`
	ComposeSHA256 string `json:"composeSha256"`
	EnvSHA256     string `json:"envSha256"`
	EnvKeys       int    `json:"envKeys"`
}

// StackRevisionView omits raw .env plaintext for safe listing.
type StackRevisionView struct {
	ID            string `json:"id"`
	CreatedAt     string `json:"createdAt"`
	Reason        string `json:"reason"`
	Description   string `json:"description,omitempty"`
	ComposeSHA256 string `json:"composeSha256"`
	EnvSHA256     string `json:"envSha256"`
	EnvKeys       int    `json:"envKeys"`
	ComposeLines  int    `json:"composeLines"`
}

// StackRevisionDiff describes line-by-line Compose changes and masked .env key changes.
type StackRevisionDiff struct {
	Stack       string   `json:"stack"`
	RevisionID  string   `json:"revisionId"`
	CreatedAt   string   `json:"createdAt"`
	Reason      string   `json:"reason"`
	ComposeDiff []string `json:"composeDiff"`
	EnvChanges  []string `json:"envChanges"`
	Same        bool     `json:"same"`
}

func (a *App) revisionFile(name string) (string, error) {
	if err := assertName(name); err != nil {
		return "", err
	}
	dir := filepath.Join(a.dataDir, "stack-revisions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, name+".json"), nil
}

func countEnvKeys(raw string) int {
	return len(parseEnvMap(raw))
}

func parseEnvMap(raw string) map[string]string {
	out := map[string]string{}
	for line := range strings.SplitSeq(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		k = strings.TrimSpace(strings.TrimPrefix(k, "export "))
		if !ok || k == "" {
			continue
		}
		out[k] = v
	}
	return out
}

func maskedEnvDiff(oldEnv, newEnv string) []string {
	a := parseEnvMap(oldEnv)
	b := parseEnvMap(newEnv)
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	var out []string
	for _, k := range sorted {
		va, oka := a[k]
		vb, okb := b[k]
		switch {
		case !oka && okb:
			out = append(out, "+ "+k+"=***（新增）")
		case oka && !okb:
			out = append(out, "- "+k+"=***（移除）")
		case va != vb:
			out = append(out, "~ "+k+"=***（值已变更）")
		}
	}
	return out
}

// lineDiff produces a concise LCS-based unified diff between oldText and newText.
func lineDiff(oldText, newText string) []string {
	a := strings.Split(strings.ReplaceAll(oldText, "\r\n", "\n"), "\n")
	b := strings.Split(strings.ReplaceAll(newText, "\r\n", "\n"), "\n")
	// Guard memory for unusually large files.
	if len(a) > 1500 || len(b) > 1500 {
		if oldText == newText {
			return nil
		}
		return []string{fmt.Sprintf("Compose 行数变化：%d → %d 行（文件过大，省略逐行对比）", len(a), len(b))}
	}
	m, n := len(a), len(b)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	type op struct {
		prefix byte
		text   string
	}
	var ops []op
	i, j := 0, 0
	for i < m && j < n {
		if a[i] == b[j] {
			ops = append(ops, op{' ', a[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			ops = append(ops, op{'-', a[i]})
			i++
		} else {
			ops = append(ops, op{'+', b[j]})
			j++
		}
	}
	for ; i < m; i++ {
		ops = append(ops, op{'-', a[i]})
	}
	for ; j < n; j++ {
		ops = append(ops, op{'+', b[j]})
	}
	// Keep 2 lines of context around each changed hunk.
	keep := make([]bool, len(ops))
	hasChange := false
	for idx, item := range ops {
		if item.prefix != ' ' {
			hasChange = true
			for k := max(0, idx-2); k <= min(len(ops)-1, idx+2); k++ {
				keep[k] = true
			}
		}
	}
	if !hasChange {
		return nil
	}
	var lines []string
	prevKept := true
	for idx, item := range ops {
		if !keep[idx] {
			prevKept = false
			continue
		}
		if !prevKept && len(lines) > 0 {
			lines = append(lines, "...")
		}
		lines = append(lines, string(item.prefix)+item.text)
		prevKept = true
	}
	return lines
}

func (a *App) loadRevisions(name string) ([]StackRevision, error) {
	file, err := a.revisionFile(name)
	if err != nil {
		return nil, err
	}
	var items []StackRevision
	if err := load(file, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (a *App) recordStackRevision(name, reason, description, compose, env string) error {
	file, err := a.revisionFile(name)
	if err != nil {
		return err
	}
	var items []StackRevision
	if err := load(file, &items); err != nil {
		return err
	}
	cHash := hash([]byte(compose))
	eHash := hash([]byte(env))
	if len(items) > 0 && items[0].ComposeSHA256 == cHash && items[0].EnvSHA256 == eHash && items[0].Description == description {
		return nil
	}
	rev := StackRevision{
		ID:            randomID(8),
		CreatedAt:     now(),
		Reason:        reason,
		Description:   description,
		Compose:       compose,
		Env:           env,
		ComposeSHA256: cHash,
		EnvSHA256:     eHash,
		EnvKeys:       countEnvKeys(env),
	}
	items = append([]StackRevision{rev}, items...)
	if len(items) > maxStackRevisions {
		items = items[:maxStackRevisions]
	}
	return persist(file, items)
}

func (a *App) listStackRevisions(_ http.ResponseWriter, r *http.Request) (any, error) {
	name := r.PathValue("name")
	if _, err := a.managedStack(name); err != nil {
		return nil, err
	}
	a.configMu.RLock()
	items, err := a.loadRevisions(name)
	a.configMu.RUnlock()
	if err != nil {
		return nil, err
	}
	views := make([]StackRevisionView, 0, len(items))
	for _, it := range items {
		views = append(views, StackRevisionView{
			ID:            it.ID,
			CreatedAt:     it.CreatedAt,
			Reason:        it.Reason,
			Description:   it.Description,
			ComposeSHA256: it.ComposeSHA256,
			EnvSHA256:     it.EnvSHA256,
			EnvKeys:       it.EnvKeys,
			ComposeLines:  len(strings.Split(strings.ReplaceAll(it.Compose, "\r\n", "\n"), "\n")),
		})
	}
	return views, nil
}

func (a *App) diffStackRevision(_ http.ResponseWriter, r *http.Request) (any, error) {
	name, id := r.PathValue("name"), r.PathValue("id")
	cur, err := a.managedStack(name)
	if err != nil {
		return nil, err
	}
	a.configMu.RLock()
	items, err := a.loadRevisions(name)
	a.configMu.RUnlock()
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(items, func(it StackRevision) bool { return it.ID == id })
	if idx < 0 {
		return nil, fail("版本不存在", 404)
	}
	target := items[idx]
	// Diff shows what restoring `target` would change relative to `cur`.
	cDiff := lineDiff(cur.Compose, target.Compose)
	eDiff := maskedEnvDiff(cur.Env, target.Env)
	return StackRevisionDiff{
		Stack:       name,
		RevisionID:  target.ID,
		CreatedAt:   target.CreatedAt,
		Reason:      target.Reason,
		ComposeDiff: cDiff,
		EnvChanges:  eDiff,
		Same:        len(cDiff) == 0 && len(eDiff) == 0 && cur.Description == target.Description,
	}, nil
}

func (a *App) rollbackStackRevision(_ http.ResponseWriter, r *http.Request) (any, error) {
	name, id := r.PathValue("name"), r.PathValue("id")
	var input struct {
		Confirm string `json:"confirm"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if input.Confirm != name {
		return nil, bad("请确认应用栈名称")
	}
	unlock, err := a.lockOperations(r.Context(), false)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if !a.tryClaimKey("stack:" + name) {
		return nil, fail("请等待当前任务完成后回滚", 409)
	}
	defer a.releaseKey("stack:" + name)

	cur, err := a.managedStack(name)
	if err != nil {
		return nil, err
	}
	a.configMu.RLock()
	items, err := a.loadRevisions(name)
	a.configMu.RUnlock()
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(items, func(it StackRevision) bool { return it.ID == id })
	if idx < 0 {
		return nil, fail("版本不存在", 404)
	}
	target := items[idx]
	entry := configEntry{Name: name, Description: target.Description, Compose: target.Compose, Env: target.Env}
	if err := validateConfigEntry(entry); err != nil {
		return nil, err
	}
	if _, err := a.backupConfig("版本回滚前 · "+name, func(string) {}, []string{name}); err != nil {
		return nil, err
	}
	a.configMu.Lock()
	_ = a.recordStackRevision(name, "回滚前快照", cur.Description, cur.Compose, cur.Env)
	if a.opts.Demo {
		a.mu.Lock()
		for i := range a.db.Demo.Stacks {
			if a.db.Demo.Stacks[i].Name == name {
				s := &a.db.Demo.Stacks[i]
				s.Compose = entry.Compose
				s.Env = entry.Env
				s.Description = entry.Description
				s.UpdatedAt = now()
			}
		}
		a.mu.Unlock()
	} else {
		folder, err := stackPath(a.stacksDir, name)
		if err != nil {
			a.configMu.Unlock()
			return nil, err
		}
		if err := writeStackFiles(folder, cur.ComposeFile, entry); err != nil {
			a.configMu.Unlock()
			return nil, err
		}
	}
	_ = a.recordStackRevision(name, "回滚至 "+id, entry.Description, entry.Compose, entry.Env)
	a.configMu.Unlock()
	a.engine.Invalidate()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.eventLocked("回滚应用栈配置", name+" → "+id, "success")
	return map[string]any{"ok": true, "revision": id, "compose": entry.Compose, "env": entry.Env, "description": entry.Description}, a.saveLocked()
}

// Snapshot exposes a read-only Docker/StackPier snapshot for host audit & migration preflight.
func (a *App) Snapshot(ctx context.Context) (Snapshot, error) {
	return a.snapshot(ctx)
}

// StackRevisionCount returns how many stacks currently have tracked revision histories.
func (a *App) StackRevisionSummary() (stacks int, totalRevisions int) {
	dir := filepath.Join(a.dataDir, "stack-revisions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		var items []StackRevision
		if err := load(filepath.Join(dir, ent.Name()), &items); err == nil && len(items) > 0 {
			stacks++
			totalRevisions += len(items)
		}
	}
	return stacks, totalRevisions
}

// RecentApplicationBundles returns metadata and file paths of recent application bundles up to maxTotalBytes.
func (a *App) RecentApplicationBundles(maxTotalBytes int64) []struct {
	Backup
	FilePath string
} {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []struct {
		Backup
		FilePath string
	}
	var total int64
	seenStack := map[string]bool{}
	for _, b := range a.db.Backups {
		if b.Kind != "application" {
			continue
		}
		key := b.AutomaticStack
		if key == "" {
			key = b.ID
		}
		if seenStack[key] {
			continue
		}
		_, file, err := a.getBackupLocked(b.ID)
		if err != nil {
			continue
		}
		if maxTotalBytes > 0 && total+b.Size > maxTotalBytes {
			continue
		}
		if _, err := os.Stat(file); err != nil {
			continue
		}
		seenStack[key] = true
		total += b.Size
		out = append(out, struct {
			Backup
			FilePath string
		}{Backup: b, FilePath: file})
	}
	return out
}

// ExportStackConfigs returns a copy of all managed stacks' Compose/Env/Description for cross-disk mirroring.
func (a *App) ExportStackConfigs() ([]configEntry, error) {
	a.configMu.RLock()
	defer a.configMu.RUnlock()
	if a.opts.Demo {
		a.mu.Lock()
		defer a.mu.Unlock()
		var out []configEntry
		for _, s := range a.db.Demo.Stacks {
			if s.Managed {
				out = append(out, configEntry{s.Name, s.Description, s.Compose, s.Env})
			}
		}
		return out, nil
	}
	projects, err := a.engine.listProjects(func(name string) (*Project, error) { return readManagedProject(a.stacksDir, name) })
	if projects == nil && err != nil {
		return nil, err
	}
	var out []configEntry
	for _, p := range projects {
		folder, pathErr := stackPath(a.stacksDir, p.Name)
		if pathErr != nil {
			continue
		}
		env, readErr := readEnv(folder)
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			continue
		}
		out = append(out, configEntry{Name: p.Name, Description: p.Description, Compose: p.Compose, Env: env})
	}
	return out, nil
}

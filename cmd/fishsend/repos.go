package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 多仓库支持：
//   仓库根文件夹（BackupReposBase，例如 D:\Download\fishsend）
//     ├─ nbackup\...                 ← 默认仓库（根文件夹本身）
//     └─ 仓库2\.yyrepo + nbackup\... ← 新增的仓库（根文件夹下的子文件夹）
// BackupRepo.Dir 始终指向当前选中的仓库目录；WebDAV hub 以它作为根，因此手机
// 仍然只需要访问 /nbackup/...，切换仓库只改电脑端的 hub 根目录。

type backupRepoView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Dir         string `json:"dir"`
	Active      bool   `json:"active"`
	IsDefault   bool   `json:"isDefault"`
	BackupCount int    `json:"backupCount"`
	AppCount    int    `json:"appCount"`
	SizeBytes   int64  `json:"sizeBytes"`
}

type repoNativeScan struct {
	Backups int
	Apps    int
	Size    int64
}

func scanNativeRepo(repoDir string) repoNativeScan {
	var sc repoNativeScan
	nb := filepath.Join(repoDir, "nbackup")
	pkgs, err := os.ReadDir(nb)
	if err != nil {
		return sc
	}
	for _, p := range pkgs {
		if !p.IsDir() {
			continue
		}
		snaps, err := os.ReadDir(filepath.Join(nb, p.Name()))
		if err != nil {
			continue
		}
		appsWithBackup := 0
		for _, s := range snaps {
			if !s.IsDir() {
				continue
			}
			b, err := os.ReadFile(filepath.Join(nb, p.Name(), s.Name(), "meta.json"))
			if err != nil {
				continue
			}
			var m struct {
				SizeBytes int64 `json:"sizeBytes"`
			}
			if json.Unmarshal(b, &m) != nil {
				continue
			}
			sc.Backups++
			sc.Size += m.SizeBytes
			appsWithBackup = 1
		}
		sc.Apps += appsWithBackup
	}
	return sc
}

func repoMarkerExists(repoDir string) bool {
	fi, err := os.Stat(filepath.Join(repoDir, ".yyrepo"))
	return err == nil && !fi.IsDir()
}

func (a *app) backupBaseDir() string {
	a.mu.Lock()
	base := strings.TrimSpace(a.cfg.BackupReposBase)
	active := strings.TrimSpace(a.cfg.BackupRepo.Dir)
	a.mu.Unlock()
	if base == "" {
		base = active
	}
	return filepath.Clean(base)
}

func (a *app) repoViews() map[string]any {
	a.mu.Lock()
	base := strings.TrimSpace(a.cfg.BackupReposBase)
	active := strings.TrimSpace(a.cfg.BackupRepo.Dir)
	a.mu.Unlock()
	if base == "" {
		base = active
	}
	base = filepath.Clean(base)
	active = filepath.Clean(active)
	views := make([]backupRepoView, 0, 4)
	add := func(id, name, dir string, isDefault bool) {
		sc := scanNativeRepo(dir)
		views = append(views, backupRepoView{
			ID: id, Name: name, Dir: dir, IsDefault: isDefault,
			Active:      strings.EqualFold(filepath.Clean(dir), active),
			BackupCount: sc.Backups, AppCount: sc.Apps, SizeBytes: sc.Size,
		})
	}
	// 默认仓库：根文件夹本身（已有原生备份都是这个结构）
	add("default", "默认仓库", base, true)
	if entries, err := os.ReadDir(base); err == nil {
		for _, e := range entries {
			if !e.IsDir() || strings.EqualFold(e.Name(), "nbackup") {
				continue
			}
			d := filepath.Join(base, e.Name())
			mk := repoMarkerExists(d)
			sc := scanNativeRepo(d)
			// 只把带仓库标记或确实有原生备份的子文件夹当作仓库，避免把 restic_repo 等旧目录算进来。
			if !mk && sc.Backups == 0 {
				continue
			}
			add("repo:"+e.Name(), e.Name(), d, false)
		}
	}
	// 如果当前选中的仓库不在上述列表中（例如用户手动配置过外部目录），也显示出来。
	found := false
	for _, v := range views {
		if v.Active {
			found = true
			break
		}
	}
	if !found && active != "" {
		add("active", filepath.Base(active), active, false)
		views[len(views)-1].Active = true
	}
	sort.SliceStable(views, func(i, j int) bool {
		if views[i].IsDefault != views[j].IsDefault {
			return views[i].IsDefault
		}
		return strings.ToLower(views[i].Name) < strings.ToLower(views[j].Name)
	})
	return map[string]any{"ok": true, "base": base, "active": active, "count": len(views), "repos": views}
}

// applyRepoDir 把当前使用的仓库切到 dir（hub 根目录随之改变），并写回配置。
func (a *app) applyRepoDir(dir string) error {
	a.mu.Lock()
	cur := a.cfg.BackupRepo
	cur.Dir = dir
	a.mu.Unlock()
	if err := a.applyBackupHub(cur); err != nil {
		return err
	}
	return a.saveConfig()
}

func (a *app) repoRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/backup/repos", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, a.repoViews())
	})

	mux.HandleFunc("/api/backup/repos/select", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, http.StatusMethodNotAllowed, "POST only")
			return
		}
		var in struct {
			Dir string `json:"dir"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		dir := filepath.Clean(strings.TrimSpace(in.Dir))
		if dir == "" || dir == "." {
			httpErr(w, 400, "缺少仓库目录")
			return
		}
		base := filepath.Clean(a.backupBaseDir())
		allowed := strings.EqualFold(dir, base)
		if !allowed && strings.EqualFold(filepath.Dir(dir), base) && (repoMarkerExists(dir) || scanNativeRepo(dir).Backups > 0) {
			allowed = true
		}
		if !allowed {
			httpErr(w, 400, "不是当前文件夹下的有效仓库")
			return
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			httpErr(w, 404, "仓库目录不存在")
			return
		}
		if err := os.MkdirAll(filepath.Join(dir, "nbackup"), 0o755); err != nil {
			httpErr(w, 500, "无法准备仓库目录："+err.Error())
			return
		}
		if err := a.applyRepoDir(dir); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		res := a.repoViews()
		res["status"] = a.hub.Status()
		writeJSON(w, res)
	})

	mux.HandleFunc("/api/backup/repos/new", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, http.StatusMethodNotAllowed, "POST only")
			return
		}
		var in struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		base := filepath.Clean(a.backupBaseDir())
		if err := os.MkdirAll(base, 0o755); err != nil {
			httpErr(w, 500, "仓库根文件夹不可用："+err.Error())
			return
		}
		name := strings.TrimSpace(in.Name)
		if name == "" {
			for i := 2; ; i++ {
				cand := fmt.Sprintf("仓库%d", i)
				if _, err := os.Stat(filepath.Join(base, cand)); os.IsNotExist(err) {
					name = cand
					break
				}
			}
		}
		if len([]rune(name)) > 40 {
			httpErr(w, 400, "仓库名称太长（最多 40 个字）")
			return
		}
		if name == "." || name == ".." || name == "nbackup" || strings.ContainsAny(name, `<>:"/\|?*`) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
			httpErr(w, 400, "仓库名称不合法，请不要包含 \\ / : * ? \" < > | 或以点结尾")
			return
		}
		target := filepath.Join(base, name)
		if fi, err := os.Stat(target); err == nil {
			if fi.IsDir() && repoMarkerExists(target) {
				httpErr(w, 409, "同名仓库已经存在")
			} else {
				httpErr(w, 409, "当前文件夹里已经有同名的文件夹，请换个名字")
			}
			return
		}
		if err := os.MkdirAll(filepath.Join(target, "nbackup"), 0o755); err != nil {
			httpErr(w, 500, "创建仓库目录失败："+err.Error())
			return
		}
		marker, _ := json.Marshal(map[string]any{"name": name, "createdAt": time.Now().UnixMilli()})
		if err := os.WriteFile(filepath.Join(target, ".yyrepo"), marker, 0o644); err != nil {
			_ = os.RemoveAll(target)
			httpErr(w, 500, "写入仓库标记失败："+err.Error())
			return
		}
		if err := a.applyRepoDir(target); err != nil {
			httpErr(w, 500, "切换到新仓库失败："+err.Error())
			return
		}
		res := a.repoViews()
		res["status"] = a.hub.Status()
		res["created"] = name
		writeJSON(w, res)
	})
}

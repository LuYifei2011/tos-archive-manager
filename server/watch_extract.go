package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"sort"
	"time"
	"unicode/utf8"

	"tos-archive-manager/codec"
)

type watchResult struct {
	Time   time.Time `json:"time"`
	Name   string    `json:"name"`
	Output string    `json:"output"`
	Error  string    `json:"error"`
}

type groupVersion struct {
	fingerprint string
	problem     string
}

type inboxState struct {
	previous  map[string]groupVersion
	attempted map[string]groupVersion
}

// Monitor only direct children. A group changes when any numbered volume
// changes, appears or disappears. The normal plan and extract operations
// additionally bind the content hashes of all volumes to the output layout.
func inboxVersions(r *http.Request, root, only string) (map[string]groupVersion, error) {
	files, err := list(r, root)
	if err != nil {
		return nil, err
	}
	if len(files) > 10000 {
		return nil, errors.New("监控目录超过 10,000 项")
	}
	members := map[string]File{}
	var names []string
	for _, f := range files {
		if f.Dir {
			continue
		}
		if f.Path != path.Join(root, f.Name) || !usableName(f.Name) {
			return nil, errors.New("监控目录返回无效的路径")
		}
		members[f.Name] = f
		names = append(names, f.Name)
	}
	versions := map[string]groupVersion{}
	for _, first := range names {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		if (only != "" && first != only) || !codec.Supported(first) {
			continue
		}
		if len(versions) >= maxArchives {
			return nil, errors.New("监控目录超过 128 个压缩包")
		}
		volumes, err := codec.Volumes(first, names)
		var problem string
		if err != nil {
			// Record the gap once. Filling it changes the error or yields
			// a complete group with a new fingerprint on the next scan.
			volumes = []string{first}
			problem = err.Error()
		}
		h := sha256.New()
		for _, v := range volumes {
			f := members[v]
			if f.Modified == "" || f.Size < 0 {
				problem = "无法取得分卷大小或修改时间"
			}
			fmt.Fprintf(h, "%q:%d:%q;", v, f.Size, f.Modified)
		}
		versions[first] = groupVersion{string(h.Sum(nil)), problem}
	}
	return versions, nil
}

func newInbox(r *http.Request, s watchSpec) (*inboxState, error) {
	baseline, err := inboxVersions(r, s.Source, "")
	if err != nil {
		return nil, err
	}
	i := &inboxState{attempted: map[string]groupVersion{}}
	if !s.IncludeExisting {
		i.attempted = baseline
	}
	return i, nil
}

func (a *api) scanInbox(r *http.Request, m *watcher, state *inboxState, status func(string)) error {
	var now map[string]groupVersion
	err := a.working(r.Context(), func() error {
		status("正在扫描压缩包")
		var err error
		now, err = inboxVersions(r, m.Source, "")
		return err
	})
	if err != nil {
		return err
	}
	a.mu.Lock()
	m.Checked = time.Now()
	a.mu.Unlock()
	for name := range state.attempted {
		if _, ok := now[name]; !ok {
			delete(state.attempted, name)
		}
	}
	waiting := 0
	var ready []string
	for name, v := range now {
		if state.attempted[name] == v {
			continue
		}
		if state.previous[name] == v {
			ready = append(ready, name)
		} else {
			waiting++
		}
	}
	state.previous = now
	sort.Strings(ready)
	for _, name := range ready {
		if m.Count >= m.Limit {
			break
		}
		res := watchResult{Name: name}
		// Release the shared worker slot after each package. A large
		// inbox should not lock out interactive work for an entire scan.
		err := a.working(r.Context(), func() error {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Hour)
			defer cancel()
			return a.extractInbox(r.WithContext(ctx), m.watchSpec, now[name], &res, status)
		})
		if errors.Is(err, errUnstable) {
			delete(state.previous, name)
			waiting++
			continue
		}
		if err != nil {
			res.Error = err.Error()
		}
		a.recordExtraction(m, res)
		if err != nil {
			return err
		} // shared service, publication or authorization failure
		state.attempted[name] = now[name]
	}
	if waiting > 0 {
		status(fmt.Sprintf("等待 %d 个包稳定", waiting))
	} else {
		status("等待新增或变更的压缩包")
	}
	return nil
}

func shortName(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

func (a *api) recordExtraction(m *watcher, res watchResult) {
	res.Time = time.Now()
	res.Error = shortName(res.Error, 8192)
	a.mu.Lock()
	defer a.mu.Unlock()
	if res.Error != "" {
		m.Failed++
	} else {
		m.Count++
		m.Last = res.Output
	}
	// tasks snapshots share this slice. Never mutate a published backing
	// array, even after dropping the oldest result.
	m.Results = append([]watchResult{res}, m.Results[:min(len(m.Results), 19)]...)
}

// Return a fatal error only for failures outside an individual archive.
// In particular an ambiguous TOS write must not be retried automatically.
func (a *api) extractInbox(r *http.Request, s watchSpec, v groupVersion, res *watchResult, status func(string)) error {
	if !validLeaf(res.Name) {
		res.Error = "压缩包名称无效"
		return nil
	}
	if v.problem != "" {
		res.Error = v.problem
		return nil
	}
	work, err := os.MkdirTemp(a.temp, "job-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	filename := shortName(archiveBase(res.Name), 225) + "-" + time.Now().Format("20060102-150405") + "-" + rand.Text()[:6]
	in := Input{
		Parent: s.Parent, Name: filename, Conflict: "rename",
		Sources: []Source{{Path: path.Join(s.Source, res.Name)}},
	}
	progress := func(msg string) { status(res.Name + " · " + msg) }
	for _, action := range []string{"plan", "extract"} {
		result, err := operate(r, action, in, work, progress)
		if err != nil {
			return err
		}
		p := result.([]Plan)[0]
		if p.Error != "" {
			res.Error = p.Error
			return nil
		}
		if len(p.Entries) == 0 {
			res.Error = "压缩包没有可提取的内容"
			return nil
		}
		if action == "plan" {
			// The group might have changed while queued or during planning.
			// Recheck metadata, then require the exact planned bytes again.
			latest, err := inboxVersions(r, s.Source, res.Name)
			if err != nil {
				return err
			}
			if latest[res.Name] != v {
				return errUnstable
			}
			in.Sources[0].Stamp = p.Stamp
			in.Sources[0].Token = p.Token
		}
	}
	res.Output = filename
	return nil
}

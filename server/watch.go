package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

type watchSpec struct {
	Mode            string `json:"mode"`
	IncludeExisting bool   `json:"includeExisting"`
	Source          string `json:"source"`
	Parent          string `json:"parent"`
	Interval        int    `json:"interval"`
	Limit           int    `json:"limit"`
}
type watchInfo struct {
	watchSpec
	Failed  int           `json:"failed"`
	Results []watchResult `json:"results"`
	ID      string        `json:"id"`
	Last    string        `json:"last"`
	Count   int           `json:"count"`
	Message string        `json:"message"`
	Stopped bool          `json:"stopped"`
	Checked time.Time     `json:"checked"`
}
type watcher struct {
	watchInfo
	cancel context.CancelFunc
	owner  string
}
type signature struct {
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Dir      bool   `json:"dir,omitempty"`
}
type tree map[string]signature
type changeSet struct {
	Added   []string `json:"added"`
	Changed []string `json:"changed"`
	Removed []string `json:"removed"`
}

func changes(old, cur tree) changeSet {
	d := changeSet{[]string{}, []string{}, []string{}}
	for p, s := range cur {
		if t, ok := old[p]; !ok {
			d.Added = append(d.Added, p)
		} else if t != s {
			d.Changed = append(d.Changed, p)
		}
	}
	for p := range old {
		if _, ok := cur[p]; !ok {
			d.Removed = append(d.Removed, p)
		}
	}
	sort.Strings(d.Added)
	sort.Strings(d.Changed)
	sort.Strings(d.Removed)
	return d
}

func scan(r *http.Request, root string) (tree, error) {
	out := tree{}
	var walk func(string) error
	var bytes int64
	walk = func(p string) error {
		if r.Context().Err() != nil {
			return r.Context().Err()
		}
		fs, err := list(r, p)
		if err != nil {
			return err
		}
		for _, f := range fs {
			if len(out) >= 10000 || len(f.Path) > 2048 {
				return errors.New("监控目录超过 10000 项或路径过长")
			}
			rel := strings.TrimPrefix(f.Path, root+"/")
			if rel == f.Path || path.Dir(f.Path) != p {
				return errors.New("目录发生变化")
			}
			if f.Dir {
				out[rel] = signature{Dir: true}
				if err := walk(f.Path); err != nil {
					return err
				}
			} else {
				if f.Size < 0 || f.Size > (16<<30)-bytes {
					return errors.New("监控目录超过 16 GiB")
				}
				bytes += f.Size
				if f.Modified == "" {
					return errors.New("无法取得文件修改时间")
				}
				out[rel] = signature{Size: f.Size, Modified: f.Modified}
			}
		}
		return nil
	}
	return out, walk(root)
}
func containsPath(root, p string) bool {
	p = nameKey(path.Clean(p)) + "/"
	root = nameKey(path.Clean(root)) + "/"
	return strings.HasPrefix(p, root)
}
func (a *api) startWatch(r *http.Request, owner string, s watchSpec) (any, error) {
	if s.Mode == "" {
		s.Mode = "archive"
	}
	if s.Mode != "archive" && s.Mode != "extract" {
		return nil, errors.New("未知的监控模式")
	}
	if s.Interval < 10 || s.Interval > 86400 || s.Limit < 1 || s.Limit > 100 || !path.IsAbs(s.Source) || !path.IsAbs(s.Parent) || path.Clean(s.Source) != s.Source || path.Clean(s.Parent) != s.Parent || containsPath(s.Source, s.Parent) {
		return nil, errors.New("请选择监控目录以外的保存位置，并检查间隔和次数")
	}
	if _, err := list(r, s.Parent); err != nil {
		return nil, err
	}
	var inbox *inboxState
	if s.Mode == "extract" {
		var err error
		inbox, err = newInbox(r, s)
		if err != nil {
			return nil, err
		}
	} else if _, err := list(r, s.Source); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	active := 0
	for _, m := range a.watches {
		if m.Stopped {
			continue
		}
		if containsPath(m.Source, s.Parent) || containsPath(s.Source, m.Parent) || nameKey(m.Source) == nameKey(s.Source) {
			return nil, errors.New("目录已在监控中，或保存位置与其他监控来源重叠")
		}
		active++
	}
	if active >= 6 || len(a.watches) >= 100 {
		return nil, errors.New("监控数量达到上限")
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	m := &watcher{watchInfo: watchInfo{watchSpec: s, ID: rand.Text(), Message: "等待初次扫描", Results: []watchResult{}}, owner: owner, cancel: cancel}
	a.watches[m.ID] = m
	go a.watchLoop(r.Clone(ctx), m, inbox)
	return m.ID, nil
}

var errUnstable = errors.New("目录仍在变化")

// published advances only after the snapshot AND its manifest have been published together.
type stability struct{ published, pending tree }

func (s *stability) observe(now tree) bool {
	if s.published != nil && maps.Equal(s.published, now) {
		s.pending = nil
		return false
	}
	ready := s.pending != nil && maps.Equal(s.pending, now)
	s.pending = now
	return ready
}
func (a *api) watchLoop(r *http.Request, m *watcher, inbox *inboxState) {
	state := stability{}
	previousHash := ""
	finish := "已停止"
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		m.cancel()
		m.cancel = nil
		m.Stopped = true
		m.Message = finish
		time.AfterFunc(24*time.Hour, func() { a.mu.Lock(); defer a.mu.Unlock(); delete(a.watches, m.ID) })
	}()
	status := func(msg string) { a.mu.Lock(); m.Message = msg; a.mu.Unlock() }
	snapshot := func() error {
		status("正在扫描")
		now, err := scan(r, m.Source)
		if err != nil {
			return err
		}
		a.mu.Lock()
		m.Checked = time.Now()
		a.mu.Unlock()
		if !state.observe(now) {
			if state.pending == nil {
				status("目录无变化")
			} else {
				status("等待下一次扫描确认稳定")
			}
			return nil
		}
		status("正在创建快照")
		work, err := os.MkdirTemp(a.temp, "job-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(work)
		d := changes(state.published, now)
		name := "snapshot-" + time.Now().Format("20060102-150405") + "-" + m.ID[:6]
		in := Input{Sources: []Source{{Path: m.Source, Alias: path.Base(m.Source)}}, Parent: m.Parent, Name: name, Format: "zip"}
		currentHash := ""
		_, err = createWithHook(r, in, work, status, func(dir string) error {
			f, e := os.Open(path.Join(dir, name+".zip"))
			if e != nil {
				return e
			}
			defer f.Close()
			h := sha256.New()
			if _, e := io.Copy(h, checkedReader{r.Context(), f}); e != nil {
				return e
			}
			currentHash = fmt.Sprintf("%x", h.Sum(nil))
			current, e := scan(r, m.Source)
			if e != nil {
				return e
			}
			if !maps.Equal(now, current) {
				return errUnstable
			}
			doc, e := json.MarshalIndent(map[string]any{"version": 1, "archive": name + ".zip", "sha256": currentHash, "previousSha256": previousHash, "root": path.Base(m.Source), "previous": m.Last, "time": time.Now(), "entries": now, "changes": d}, "", "  ")
			if e != nil {
				return e
			}
			return os.WriteFile(path.Join(dir, "manifest.json"), doc, 0600)
		})
		if err != nil {
			return err
		}
		previousHash = currentHash
		state.published = now
		state.pending = nil
		a.mu.Lock()
		m.Last = name
		m.Count++
		a.mu.Unlock()
		status(fmt.Sprintf("新增 %d · 修改 %d · 移除 %d", len(d.Added), len(d.Changed), len(d.Removed)))
		return nil
	}
	for {
		var err error
		if inbox != nil {
			err = a.scanInbox(r, m, inbox, status)
		} else {
			err = a.working(r.Context(), snapshot)
		}
		if r.Context().Err() != nil {
			if err != nil && !errors.Is(err, context.Canceled) {
				finish += " · " + err.Error()
			}
			return
		}
		if errors.Is(err, errUnstable) {
			state.pending = nil
			status("目录仍在变化，重新扫描")
		} else if err != nil {
			finish = "已停止 · " + err.Error()
			return
		}
		if m.Count >= m.Limit {
			finish = "已达到快照数量上限"
			if inbox != nil {
				finish = "已达到解压数量上限"
			}
			return
		}
		select {
		case <-time.After(time.Duration(m.Interval) * time.Second):
		case <-r.Context().Done():
			return
		}
	}
}

// A manifest is user-controlled. It may describe the adjacent snapshot only.
// It records integrity, not authenticity, and cannot authorize a path.
type snapshotInfo struct {
	Root           string    `json:"root"`
	PreviousSHA256 string    `json:"previousSha256"`
	Version        int       `json:"version"`
	Archive        string    `json:"archive"`
	SHA256         string    `json:"sha256"`
	Previous       string    `json:"previous"`
	Changes        changeSet `json:"changes"`
}
type report struct {
	snapshotInfo
	Match    bool    `json:"match"`
	Recovery *Source `json:"recovery,omitempty"`
}

func verifySnapshot(r *http.Request, p string) (report, error) {
	var v report
	manifest, err := openInput(r, path.Join(path.Dir(p), "manifest.json"))
	if err != nil {
		return v, err
	}
	defer manifest.Close()
	if json.NewDecoder(io.LimitReader(manifest, 64<<20)).Decode(&v.snapshotInfo) != nil || v.Version != 1 || v.Archive != path.Base(p) || len(v.SHA256) != 64 || len(v.Changes.Added)+len(v.Changes.Changed)+len(v.Changes.Removed) > 20000 {
		return v, errors.New("变更清单无效或不属于这个压缩包")
	}
	f, e := openInput(r, p)
	if e != nil {
		return v, e
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(checkedReader{r.Context(), f}, (18<<30)+1))
	if e != nil || n > (18<<30) {
		return v, errors.New("无法完整读取快照")
	}
	v.Match = fmt.Sprintf("%x", h.Sum(nil)) == v.SHA256
	if v.Match {
		v.Recovery = v.recoverFrom(p)
	}
	return v, nil
}

// Only a named sibling of the same monitor can be suggested for recovery.
// The stamp forces both preflight and extraction to re-check its contents.
var snapshotName = regexp.MustCompile(`^snapshot-[0-9]{8}-[0-9]{6}-[A-Z2-7]{6}$`)

func (v snapshotInfo) recoverFrom(p string) *Source {
	this, prev := path.Base(path.Dir(p)), v.Previous
	if !validLeaf(v.Root) || len(v.PreviousSHA256) != 64 || !snapshotName.MatchString(this) || !snapshotName.MatchString(prev) || prev == this || prev[len(prev)-6:] != this[len(this)-6:] || this+".zip" != v.Archive {
		return nil
	}
	items := []string{}
	for _, group := range [][]string{v.Changes.Changed, v.Changes.Removed} {
		for _, entry := range group {
			if !validRelative(entry) {
				return nil
			}
			items = append(items, path.Join(v.Root, entry))
		}
	}
	if len(items) == 0 {
		return nil
	}
	name := prev + ".zip"
	src := path.Join(path.Dir(path.Dir(p)), prev, name)
	return &Source{Path: src, Stamp: sourceStamp(src, "auto", []string{name}, []string{v.PreviousSHA256}), Items: items}
}

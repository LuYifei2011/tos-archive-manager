package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"sync"
	"time"

	"tos-archive-manager/codec"
)

type jobInfo struct {
	ID      string    `json:"id"`
	Action  string    `json:"action"`
	Started time.Time `json:"started"`
	Title   string    `json:"title"`
	Message string    `json:"message"`
	Done    bool      `json:"done"`
	Error   string    `json:"error,omitempty"`
}
type job struct {
	jobInfo
	owner  string
	cancel context.CancelFunc
	result any
	work   string
}
type api struct {
	mu      sync.Mutex
	jobs    map[string]*job
	watches map[string]*watcher
	slots   chan struct{}
	temp    string
	dev     bool
}

func newAPI(tempDir string, dev bool) http.Handler {
	return &api{temp: tempDir, dev: dev, jobs: map[string]*job{}, watches: map[string]*watcher{}, slots: make(chan struct{}, 2)}
}

type request struct {
	Action string    `json:"action"`
	Path   string    `json:"path"`
	ID     string    `json:"id"`
	Input  Input     `json:"input"`
	Watch  watchSpec `json:"watch"`
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != "POST" {
		http.Error(w, "POST required", 405)
		return
	}
	var q request
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&q) != nil {
		http.Error(w, "请求格式错误或内容过大", 400)
		return
	}
	owner := session(r)
	if owner == "" {
		http.Error(w, "请重新登录", 401)
		return
	}
	result, err := a.dispatch(r, owner, q)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(409)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	if f, ok := result.(Artifact); ok {
		file, e := os.Open(f.Path)
		if e != nil {
			http.Error(w, "文件已过期", 410)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
		w.Header().Set("X-File-Name", url.PathEscape(f.Name))
		http.ServeContent(w, r, "", time.Time{}, file)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

func (a *api) dispatch(r *http.Request, owner string, q request) (any, error) {
	switch path.Base(r.URL.Path) {
	case "list":
		entries, err := list(r, q.Path)
		if err != nil {
			return nil, err
		}
		type fileItem struct {
			File
			Archive bool `json:"archive"`
		}
		files := make([]fileItem, 0, len(entries))
		for _, e := range entries {
			files = append(files, fileItem{e, !e.Dir && codec.Supported(e.Name)})
		}
		return map[string]any{"entries": files, "dev": a.dev}, nil
	case "run":
		switch q.Action {
		case "verify", "inspect", "preview", "download", "plan", "extract", "create":
		default:
			return nil, errors.New("未知操作")
		}
		if len(q.Input.Sources) == 0 {
			return nil, errors.New("未选择来源")
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		active, retained := 0, 0
		for _, j := range a.jobs {
			if !j.Done {
				active++
			} else if j.result != nil {
				retained++
			}
		}
		if active >= 6 || retained >= 16 || len(a.jobs) >= 500 {
			return nil, errors.New("任务过多，请稍后再试")
		}
		title := q.Input.Name
		if title == "" {
			title = path.Base(q.Input.Sources[0].Path)
		}
		if len(title) > 255 {
			return nil, errors.New("名称过长")
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Hour)
		j := &job{jobInfo: jobInfo{ID: rand.Text(), Action: q.Action, Started: time.Now(), Title: title, Message: "等待执行"}, owner: owner, cancel: cancel}
		a.jobs[j.ID] = j
		go a.runJob(r.Clone(ctx), j, q.Input)
		return j.ID, nil
	case "status", "cancel", "result", "release":
		a.mu.Lock()
		defer a.mu.Unlock()
		j := a.jobs[q.ID]
		if j == nil || j.owner != owner {
			return nil, errors.New("任务不存在或已过期")
		}
		switch path.Base(r.URL.Path) {
		case "cancel":
			if !j.Done {
				j.cancel()
			}
		case "result":
			if !j.Done || j.result == nil {
				return nil, errors.New("结果不可用或已过期")
			}
			return j.result, nil
		case "release":
			if j.Done {
				j.clear()
			}
		}
		return j.jobInfo, nil
	case "tasks":
		a.mu.Lock()
		defer a.mu.Unlock()
		jobs := []jobInfo{}
		watches := []watchInfo{}
		for _, j := range a.jobs {
			if j.owner == owner {
				jobs = append(jobs, j.jobInfo)
			}
		}
		sort.Slice(jobs, func(i, k int) bool { return jobs[i].Started.After(jobs[k].Started) })
		for _, m := range a.watches {
			if m.owner == owner {
				watches = append(watches, m.watchInfo)
			}
		}
		sort.Slice(watches, func(i, k int) bool { return watches[i].ID < watches[k].ID })
		return map[string]any{"jobs": jobs, "watches": watches}, nil
	case "watch":
		return a.startWatch(r, owner, q.Watch)
	case "stop":
		a.mu.Lock()
		defer a.mu.Unlock()
		m := a.watches[q.ID]
		if m == nil || m.owner != owner {
			return nil, errors.New("监控不存在")
		}
		if m.Stopped {
			delete(a.watches, q.ID)
		} else {
			m.cancel()
		}
		return true, nil
	}
	return nil, errors.New("未知接口")
}

func (j *job) clear() {
	j.result = nil
	if j.work != "" {
		os.RemoveAll(j.work)
		j.work = ""
	}
}
func (a *api) working(ctx context.Context, f func() error) (err error) {
	select {
	case a.slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() {
		<-a.slots
		if recover() != nil {
			err = errors.New("处理异常，请检查压缩包和目录")
		}
	}()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return f()
}

func (a *api) runJob(r *http.Request, j *job, in Input) {
	var result any
	var dir string
	progress := func(s string) { a.mu.Lock(); j.Message = s; a.mu.Unlock() }
	err := a.working(r.Context(), func() error {
		progress("正在处理")
		var err error
		dir, err = os.MkdirTemp(a.temp, "job-")
		if err != nil {
			return err
		}
		if j.Action == "verify" {
			result, err = verifySnapshot(r, in.Sources[0].Path)
			return err
		}
		result, err = operate(r, j.Action, in, dir, progress)
		return err
	})
	if _, ok := result.(Artifact); (!ok || err != nil) && dir != "" {
		os.RemoveAll(dir)
		dir = ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	j.cancel()
	j.cancel = nil
	j.Done = true
	if err != nil {
		j.Error = err.Error()
		if errors.Is(err, context.Canceled) {
			j.Error = "已取消"
		}
	} else {
		j.result = result
		j.work = dir
		j.Message = "已完成"
		if verification, ok := result.(report); ok {
			if verification.Match {
				j.Message = "SHA-256 与清单一致"
			} else {
				j.Message = "SHA-256 不匹配，请检查文件与清单"
			}
		}
		if catalogs, ok := result.([]Catalog); ok {
			failed := 0
			for _, c := range catalogs {
				if c.Error != "" {
					failed++
				}
			}
			j.Message = fmt.Sprintf("已读取 %d 个包，失败 %d 个", len(catalogs)-failed, failed)
		}
		if plans, ok := result.([]Plan); ok && j.Action == "plan" {
			failed := 0
			for _, p := range plans {
				if p.Error != "" {
					failed++
				}
			}
			j.Message = fmt.Sprintf("可提取 %d 个包，失败 %d 个", len(plans)-failed, failed)
		}
		if plans, ok := result.([]Plan); ok && j.Action == "extract" {
			j.Message = "未写入文件"
			for _, p := range plans {
				if p.Error == "" {
					for _, e := range p.Entries {
						if e.Target != "" {
							j.Message = path.Join(in.Parent, in.Name)
							break
						}
					}
				}
			}
			for _, p := range plans {
				if p.Error != "" {
					j.Message += " · " + path.Base(p.Path) + "：" + p.Error
				}
			}
		}
		if j.Action == "create" {
			j.Message = path.Join(in.Parent, in.Name)
		}
		time.AfterFunc(5*time.Minute, func() { a.mu.Lock(); defer a.mu.Unlock(); j.clear() })
	}
	time.AfterFunc(30*time.Minute, func() { a.mu.Lock(); defer a.mu.Unlock(); delete(a.jobs, j.ID) })
}

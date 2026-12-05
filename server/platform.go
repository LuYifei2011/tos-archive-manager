package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tosapp "github.com/LuYifei2011/tos-app-kit/go"
	nasfiles "github.com/LuYifei2011/tos-app-kit/go/files"
	"golang.org/x/sys/unix"
)

const devShare = "/Volume1/ArchiveOutput"
const stagePrefix = ".archive-manager-"

type File struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Dir      bool   `json:"dir"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

type gateway struct {
	api                    http.Handler
	files                  http.Handler
	client                 *http.Client
	devRoot, devHost, work string
	static                 http.Handler
}
type accessKey struct{}
type access struct {
	gate  *gateway
	owner string
	roots []File
}

func withDevRoot(r *http.Request, root string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), accessKey{}, &access{
		gate: &gateway{devRoot: root}, owner: "dev",
		roots: []File{{Name: path.Base(devShare), Path: devShare, Dir: true}},
	}))
}
func accessFor(r *http.Request) *access { return r.Context().Value(accessKey{}).(*access) }
func session(r *http.Request) string    { return accessFor(r).owner }

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if g.devRoot != "" && r.Host != g.devHost {
		tosapp.WriteJSON(w, 403, map[string]string{"error": "开发模式只接受本机 127.0.0.1"})
		return
	}
	endpoint := tosapp.StripAppPrefix(r.URL.Path, appID)
	if !strings.HasPrefix(endpoint, "/api/") {
		if g.devRoot != "" {
			g.static.ServeHTTP(w, r)
		} else {
			http.NotFound(w, r)
		}
		return
	}
	if !tosapp.SameOrigin(r) {
		tosapp.WriteJSON(w, 403, map[string]string{"error": "请求来源不匹配"})
		return
	}
	if g.devRoot != "" {
		g.api.ServeHTTP(w, withDevRoot(r, g.devRoot))
		return
	}
	cred, err := tosapp.ReadCredentials(r)
	if err != nil {
		tosapp.WriteJSON(w, 401, map[string]string{"error": "请重新登录 TOS 后打开应用"})
		return
	}
	// App Kit authenticates against homeList even for job status and results.
	var d nasfiles.Directory
	if status, err := g.query(r, "list", "", &d); err != nil {
		tosapp.WriteJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	a := &access{gate: g, owner: cred.SessionHash(), roots: platformEntries(d.Entries)}
	g.api.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), accessKey{}, a)))
}

// Use the same App Kit HTTP contract for resource checks and browsing.
// No files handler is published outside this application.
func (g *gateway) query(r *http.Request, action, p string, out any) (int, error) {
	req := r.Clone(r.Context())
	req.URL.Path = "/api/files/" + action
	req.URL.RawQuery = url.Values{"path": {p}}.Encode()
	req.Method = http.MethodGet
	req.Body = nil
	w := httptest.NewRecorder()
	g.files.ServeHTTP(w, req)
	switch w.Code {
	case 200:
		if json.Unmarshal(w.Body.Bytes(), out) == nil {
			return 200, nil
		}
		return 502, errors.New("TOS 文件服务返回格式异常")
	case 401:
		return 401, errors.New("登录失效，请重新登录 TOS")
	case 404:
		return 404, errors.New("文件或目录不存在")
	case 413:
		return 413, errors.New("目录超过 50,000 项，请缩小范围")
	case 400, 403, 409:
		return w.Code, errors.New("TOS 不允许访问此路径，或目录在读取期间发生变化")
	default:
		return 502, errors.New("TOS 文件服务暂时不可用")
	}
}

func platformEntries(entries []nasfiles.Entry) []File {
	out := make([]File, 0, len(entries))
	for _, e := range entries {
		if !usableName(path.Base(e.Path)) {
			continue
		}
		f := File{Path: e.Path, Name: e.Name, Dir: e.Kind == "directory", Modified: e.ModifiedAt}
		if e.Size != nil {
			f.Size = *e.Size
		}
		out = append(out, f)
	}
	return out
}

func usableName(name string) bool {
	return utf8.ValidString(name) && name != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/\\") && strings.IndexFunc(name, unicode.IsControl) < 0 &&
		!strings.HasPrefix(name, "@") && !strings.HasPrefix(name, stagePrefix) && !strings.EqualFold(name, "#recycle")
}

func (a *access) location(p string) (string, error) {
	for _, part := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		if !usableName(part) {
			return "", errors.New("路径无效或受保护")
		}
	}
	for _, root := range a.roots {
		if p == root.Path || strings.HasPrefix(p, root.Path+"/") {
			if a.gate.devRoot != "" {
				return a.gate.devRoot + strings.TrimPrefix(p, root.Path), nil
			}
			return p, nil
		}
	}
	return "", errors.New("路径不在当前用户的共享目录内")
}

func list(r *http.Request, p string) ([]File, error) {
	a := accessFor(r)
	if p == "" {
		return a.roots, nil
	}
	loc, err := a.location(p)
	if err != nil {
		return nil, err
	}
	if a.gate.devRoot == "" {
		var d nasfiles.Directory
		if _, err := a.gate.query(r, "list", p, &d); err != nil {
			return nil, err
		}
		return platformEntries(d.Entries), nil
	}
	dir, err := pinPath(loc, true)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	items, err := dir.Readdirnames(50001)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(items) > 50000 {
		return nil, errors.New("目录超过 50,000 项")
	}
	out := []File{}
	for _, name := range items {
		var st unix.Stat_t
		if !usableName(name) || unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
			continue
		}
		kind := st.Mode & unix.S_IFMT
		if kind != unix.S_IFDIR && kind != unix.S_IFREG {
			continue
		}
		out = append(out, File{Path: path.Join(p, name), Name: name, Dir: kind == unix.S_IFDIR, Size: st.Size, Modified: time.Unix(st.Mtim.Sec, st.Mtim.Nsec).UTC().Format(time.RFC3339Nano)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// All ancestors and the leaf are opened relative to pinned descriptors.
// O_NONBLOCK prevents a FIFO from hanging the worker before the type check.
func pinPath(filename string, directory bool) (*os.File, error) {
	fd, err := unix.Open("/", unix.O_DIRECTORY|unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimPrefix(filename, "/"), "/")
	for i, part := range parts {
		flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_NOCTTY
		if directory || i < len(parts)-1 {
			flags |= unix.O_DIRECTORY
		}
		next, err := unix.Openat(fd, part, flags, 0)
		unix.Close(fd)
		if err != nil {
			return nil, fmt.Errorf("无法访问 %s，请检查应用账号权限和路径（不支持符号链接）: %w", part, err)
		}
		fd = next
	}
	f := os.NewFile(uintptr(fd), filename)
	if !directory {
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			f.Close()
			return nil, errors.New("只支持普通文件")
		}
	}
	return f, nil
}

func checkPinned(f *os.File, loc string, dir bool) error {
	next, err := pinPath(loc, dir)
	if err != nil {
		return err
	}
	defer next.Close()
	a, err := f.Stat()
	if err != nil {
		return err
	}
	b, err := next.Stat()
	if err != nil || !os.SameFile(a, b) {
		return errors.New("路径在操作期间发生变化，请刷新重试")
	}
	return nil
}

func openInput(r *http.Request, p string) (*os.File, error) {
	a := accessFor(r)
	loc, err := a.location(p)
	if err != nil {
		return nil, err
	}
	if a.gate.devRoot == "" {
		return openTOS(r, p)
	}
	return pinPath(loc, false)
}

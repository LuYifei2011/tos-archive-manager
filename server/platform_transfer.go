package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	random "math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	tosapp "github.com/LuYifei2011/tos-app-kit/go"
	nasfiles "github.com/LuYifei2011/tos-app-kit/go/files"
)

// Never derive the upstream host from request headers. The platform client
// disables environment proxies and redirects, and uses no shared cookie jar.
func platformRequest(r *http.Request, method, resource, ctype string, body io.Reader) (*http.Response, error) {
	cred, err := tosapp.ReadCredentials(r)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(r.Context(), method, "http://127.0.0.1:8181/v2/fileManage/"+resource, body)
	if err != nil {
		return nil, err
	}
	if err = cred.Apply(req.Header); err != nil {
		return nil, err
	}
	if user, err := r.Cookie("userName"); err == nil {
		req.AddCookie(user)
	}
	req.Header.Set("Accept-Encoding", "identity")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := accessFor(r).gate.client.Do(req)
	if err != nil {
		if err = r.Context().Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("与 TOS 文件服务的连接中断")
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("TOS 文件接口返回 HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

// Mutating requests must never be retried on ambiguous responses.
func platformPost(r *http.Request, resource, ctype string, body io.Reader, data any) error {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	resp, err := platformRequest(r.WithContext(ctx), "POST", resource, ctype, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var v struct {
		Login *bool           `json:"is_login"`
		Code  bool            `json:"code"`
		Num   int             `json:"code_num"`
		Data  json.RawMessage `json:"data"`
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil || len(b) > 1<<20 || json.Unmarshal(b, &v) != nil {
		return fmt.Errorf("TOS %s 返回格式异常", resource)
	}
	if !v.Code || v.Num != 0 || v.Login == nil || !*v.Login {
		return fmt.Errorf("TOS %s 未确认成功（代码 %d），请检查目录写权限、剩余空间和登录状态", resource, v.Num)
	}
	if data != nil && json.Unmarshal(v.Data, data) != nil {
		return fmt.Errorf("TOS %s 返回数据不完整", resource)
	}
	return nil
}
func platformJSON(r *http.Request, resource string, body any) error {
	data, e := json.Marshal(body)
	if e != nil {
		return e
	}
	return platformPost(r, resource, "application/json", bytes.NewReader(data), nil)
}

func platformStat(r *http.Request, p, kind string) (*nasfiles.Entry, error) {
	var s nasfiles.StatResult
	if _, err := accessFor(r).gate.query(r, "stat", p, &s); err != nil {
		return nil, err
	}
	if s.Entry == nil || s.Entry.Kind != kind || s.Entry.Path != p {
		return nil, fmt.Errorf("TOS 未找到此%s: %s", map[string]string{"directory": "目录", "file": "文件"}[kind], p)
	}
	if kind == "file" && s.Entry.Size == nil {
		return nil, errors.New("TOS 没有返回文件大小")
	}
	return s.Entry, nil
}

// Exact size and attachment checks prevent error responses with HTTP 200
// (JSON or a login page) being used as input files.
func streamTOS(r *http.Request, p string, size int64, out io.Writer) error {
	resp, err := platformRequest(r, "GET", "fileDownload?paths="+strings.ReplaceAll(url.QueryEscape(p), "+", "%20"), "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	t := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.Header.Get("Content-Disposition") == "" && (strings.Contains(t, "json") || strings.Contains(t, "html")) {
		return errors.New("TOS 下载未返回文件，请检查读取权限和会话")
	}
	if resp.ContentLength >= 0 && resp.ContentLength != size {
		return errors.New("TOS 下载大小与源文件不一致")
	}
	n, err := io.Copy(out, io.LimitReader(resp.Body, size+1))
	if err != nil {
		return fmt.Errorf("TOS 文件传输失败: %w", err)
	}
	if n != size {
		return errors.New("TOS 下载长度错误或源文件发生变化")
	}
	return nil
}

func receiveInput(r *http.Request, src string, out io.Writer, remaining *int64, digest io.Writer, dst string) error {
	if _, err := accessFor(r).location(src); err != nil {
		return err
	}
	stat, e := platformStat(r, src, "file")
	if e != nil {
		return e
	}
	size := *stat.Size
	if size > *remaining {
		return errors.New("本次读取超过容量限制，请分批操作")
	}
	*remaining -= size
	if digest != nil {

		out = io.MultiWriter(out, digest)
	}
	if e = streamTOS(r, src, size, out); e != nil {
		return e
	}
	after, e := platformStat(r, src, "file")
	if e != nil {
		return e
	}
	if *after.Size != size || after.ModifiedAt != stat.ModifiedAt {
		return errors.New("文件在下载期间变化，请重试")
	}
	if dst != "" && digest == nil && stat.ModifiedAt != "" {
		if modified, e := time.Parse(time.RFC3339, stat.ModifiedAt); e == nil {
			// Snapshot verification uses an unlinked file; only creation needs mtime.
			if err := os.Chtimes(dst, modified, modified); err != nil {
				return err
			}
		}
	}
	return nil
}

// Most operations stream directly into their private job files. Snapshot
// verification needs an open handle only; unlink the scratch file immediately.
func openTOS(r *http.Request, p string) (*os.File, error) {
	f, err := os.CreateTemp(accessFor(r).gate.work, "job-")
	if err != nil {
		return nil, err
	}
	err = os.Remove(f.Name())
	limit := int64(18 << 30)
	if path.Base(p) == "manifest.json" {
		limit = 64 << 20
	}
	if err == nil {
		err = receiveInput(r, p, f, &limit, nil, "")
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func downloadInput(r *http.Request, src, dst string, remaining *int64, digest io.Writer) error {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = receiveInput(r, src, f, remaining, digest, dst)
	return errors.Join(err, f.Close())
}

// Serialize this service's check-and-rename commits. TOS does not document
// atomic no-replace semantics against other file clients.
var commitMu sync.Mutex

func publishTOS(r *http.Request, stagedDir, parent, name string, progress func(string)) (err error) {
	if err = checkDestination(r, Input{Name: name, Parent: parent}); err != nil {
		return err
	}
	src, err := os.OpenRoot(stagedDir)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp := path.Join(parent, stagePrefix+rand.Text())
	// Retain partial results on failure. The API has no conditional delete and
	// another client could have replaced or edited the staging directory.
	defer func() {
		if err != nil {
			err = fmt.Errorf("%v。请在 TOS 文件管理中核对 %s 和 %s（显示隐藏文件）", err, tmp, path.Join(parent, name))
		}
	}()
	err = fs.WalkDir(src.FS(), ".", func(rel string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = r.Context().Err(); e != nil {
			return e
		}
		if rel != "." && !validRelative(rel) {
			return errors.New("输出名称无效")
		}
		target := path.Join(tmp, rel)
		if d.IsDir() {
			if e := platformJSON(r, "CreateFolder", map[string]any{"path": target, "type": 2, "back_up": 0}); e != nil {
				return e
			}
			_, e := platformStat(r, target, "directory")
			return e
		}
		if !d.Type().IsRegular() {
			return errors.New("只允许发布普通文件")
		}
		f, e := src.Open(rel)
		if e != nil {
			return e
		}
		defer f.Close()
		return uploadFile(r, target, f, progress)
	})
	if err != nil {
		return err
	}
	commitMu.Lock()
	defer commitMu.Unlock()
	if _, err = platformStat(r, tmp, "directory"); err != nil {
		return err
	}
	if err = checkDestination(r, Input{Name: name, Parent: parent}); err != nil {
		return err
	}
	if err = platformJSON(r, "folderRename", map[string]string{"path": tmp, "r_name": name}); err != nil {
		return err
	}
	_, err = platformStat(r, path.Join(parent, name), "directory")
	return err
}

func uploadFile(r *http.Request, p string, f *os.File, progress func(string)) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	size := st.Size()
	want := sha256.New()
	if size == 0 {
		if err = platformJSON(r, "CreateFolder", map[string]any{"path": p, "type": 1, "back_up": 0}); err != nil {
			return err
		}
	} else {
		crc := crc32.NewIEEE()
		task := random.Int64N(1<<53-1) + 1 // exact integer for TOS/JS, per file
		block := make([]byte, min(5<<20, size))
		for pos := int64(0); pos < size; {
			progress(fmt.Sprintf("上传 %d%% · %s", 100*pos/size, path.Base(p)))
			chunk := block[:min(int64(len(block)), size-pos)]
			if _, err = io.ReadFull(f, chunk); err != nil {
				return err
			}
			crc.Write(chunk)
			want.Write(chunk)
			if err = uploadChunk(r, p, chunk, st, task, pos, crc.Sum32()); err != nil {
				return err
			}
			pos += int64(len(chunk))
		}
	}
	// A successful chunk acknowledgement doesn't prove that assembly is
	// complete. Read back the whole output through the same user's file API.
	progress("回读核验 · " + path.Base(p))
	remote, err := platformStat(r, p, "file")
	if err != nil {
		return err
	}
	if *remote.Size != size {
		return fmt.Errorf("上传后大小不匹配: %s", path.Base(p))
	}
	got := sha256.New()
	if err = streamTOS(r, p, size, got); err != nil {
		return err
	}
	if !bytes.Equal(want.Sum(nil), got.Sum(nil)) {
		return fmt.Errorf("上传后 SHA-256 核验失败: %s", path.Base(p))
	}
	return nil
}

func uploadChunk(r *http.Request, p string, chunk []byte, st fs.FileInfo, task, pos int64, checksum uint32) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	// Match the TOS desktop's single-file upload parameters. Upload
	// policy 3 is skip. Never select the overwrite policy.
	fields := map[string]any{
		"filename": path.Base(p), "dir": path.Dir(p), "block_size": len(chunk),
		"offset": pos, "task_id": task, "file_size": st.Size(), "task_size": st.Size() - pos,
		"last_mod_time": st.ModTime().Unix(),
		"block_hash":    fmt.Sprintf("%08x", crc32.ChecksumIEEE(chunk)), "is_task_center": false,
		"folder_counts": 1, "folder_path": "", "upload_operation_type": 3, "index": 1, "auto_create_dir": false,
	}
	if pos+int64(len(chunk)) == st.Size() {
		fields["file_hash"] = fmt.Sprintf("%08x", checksum)
	}
	check, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	var decision struct {
		Upload *int `json:"upload"`
	}
	if err = platformPost(r, "upload/check", "application/json", bytes.NewReader(check), &decision); err != nil {
		return err
	}
	if decision.Upload == nil {
		return errors.New("TOS 没有返回分块上传状态")
	}
	switch *decision.Upload {
	case 0:
		return nil // Already present, still verified by read-back.
	case 1:
	default:
		return errors.New("TOS 拒绝上传此分块")
	}
	for k, v := range fields {
		if err := w.WriteField(k, fmt.Sprint(v)); err != nil {
			return err
		}
	}
	part, err := w.CreateFormFile("file", path.Base(p))
	if err != nil {
		return err
	}
	if _, err = part.Write(chunk); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	var accepted json.RawMessage
	if err = platformPost(r, "upload", w.FormDataContentType(), &buf, &accepted); err != nil {
		return err
	}
	if len(accepted) == 0 || string(accepted) == "false" || string(accepted) == "null" {
		return errors.New("TOS 未确认收到此分块")
	}
	return nil
}

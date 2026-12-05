package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"

	"tos-archive-manager/codec"
)

const (
	maxArchives = 128
	maxEntries  = 50000
	maxBytes    = int64(16 << 30)
	maxNames    = 16 << 20
	maxDownload = 512 << 20
	maxPreview  = 12 << 20
)

type Source struct {
	Path     string   `json:"path"`
	Encoding string   `json:"encoding"`
	Password string   `json:"password"`
	Stamp    string   `json:"stamp"`
	Token    string   `json:"token"`
	Alias    string   `json:"alias"`
	Items    []string `json:"items"`
}

type Input struct {
	codec.Options
	Sources     []Source `json:"sources"`
	Parent      string   `json:"parent"`
	Name        string   `json:"name"`
	Format      string   `json:"format"`
	Password    string   `json:"password"`
	VolumeBytes int64    `json:"volumebytes"`
	Group       bool     `json:"group"`
	Strip       bool     `json:"strip"`
	Conflict    string   `json:"conflict"`
}

type Catalog struct {
	Path    string        `json:"path"`
	Stamp   string        `json:"stamp"`
	Error   string        `json:"error"`
	Entries []codec.Entry `json:"entries"`
}

type Mapping struct {
	Path     string `json:"path"`
	Target   string `json:"target"`
	Size     int64  `json:"size"`
	Dir      bool   `json:"dir"`
	Conflict bool   `json:"conflict"`
}

type Plan struct {
	Path    string    `json:"path"`
	Stamp   string    `json:"stamp"`
	Token   string    `json:"token"`
	Wrapper string    `json:"wrapper"`
	Error   string    `json:"error"`
	Entries []Mapping `json:"entries"`
}

type Artifact struct{ Path, Name string }

// All paths passed to a codec are private job paths. Re-read and hash every
// volume on each operation so cached selections cannot match a replaced file.
func copyInput(r *http.Request, src, dst string, remaining *int64, digest io.Writer) error {
	if accessFor(r).gate.devRoot == "" {
		return downloadInput(r, src, dst, remaining, digest)
	}
	if err := r.Context().Err(); err != nil {
		return err
	}
	f, err := openInput(r, src)
	if err != nil {
		return err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return errors.New("无法读取普通文件")
	}
	if before.Size() > *remaining {
		return errors.New("本次读取超过 16 GiB，请分批操作")
	}
	*remaining -= before.Size()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("无法创建临时文件，请检查名称和磁盘空间")
	}
	var w io.Writer = out
	if digest != nil {

		w = io.MultiWriter(out, digest)
	}
	_, err = io.CopyN(w, checkedReader{r.Context(), f}, before.Size())
	closeErr := out.Close()
	if err != nil || closeErr != nil {
		return errors.New("无法完整复制文件，请检查源文件和磁盘空间")
	}
	after, err := f.Stat()
	if err != nil || after.Size() != before.Size() || !before.ModTime().Equal(after.ModTime()) {
		return errors.New("复制期间源文件发生变化，请重试")
	}
	if digest == nil {
		return os.Chtimes(dst, before.ModTime(), before.ModTime())
	}
	return nil
}

type checkedReader struct {
	ctx context.Context
	r   io.Reader
}

func (cr checkedReader) Read(b []byte) (int, error) {
	if err := cr.ctx.Err(); err != nil {
		return 0, err
	}
	return cr.r.Read(b)
}

func checkDestination(r *http.Request, in Input) error {
	if !validLeaf(in.Name) || !path.IsAbs(in.Parent) || path.Clean(in.Parent) != in.Parent {
		return errors.New("请选择 NAS 目录，填写有效的新目录名")
	}
	entries, err := list(r, in.Parent)
	if err != nil {
		return err
	}
	k := nameKey(in.Name)
	for _, entry := range entries {
		if nameKey(entry.Name) == k {
			return errors.New("目标已存在，请更换新目录名")
		}
	}
	return nil
}

type batch struct {
	action, work, output            string
	input                           Input
	layout                          *layout
	remainingInput, remainingOutput int64
	entries, nameBytes              int
	siblingDir                      string
	siblings                        []string
}

func (b *batch) stage(r *http.Request, s Source, dir string) (string, error) {
	first, parent := path.Base(s.Path), path.Dir(s.Path)
	if !path.IsAbs(s.Path) || path.Clean(s.Path) != s.Path || !codec.Supported(first) {
		return "", errors.New("请选择压缩包或第一个分卷")
	}
	if parent != b.siblingDir {
		entries, err := list(r, parent)
		if err != nil {
			return "", err
		}
		b.siblings = nil
		for _, e := range entries {
			if !e.Dir {
				b.siblings = append(b.siblings, e.Name)
			}
		}
		b.siblingDir = parent
	}
	volumes, err := codec.Volumes(first, b.siblings)
	if err != nil {
		return "", err
	}
	hashes := make([]string, 0, len(volumes))
	for _, v := range volumes {
		sum := sha256.New()
		if !validLeaf(v) {
			return "", errors.New("分卷名无效")
		}
		if err := copyInput(r, path.Join(parent, v), filepath.Join(dir, v), &b.remainingInput, sum); err != nil {
			return "", fmt.Errorf("%s：%w", v, err)
		}
		hashes = append(hashes, hex.EncodeToString(sum.Sum(nil)))
	}
	return sourceStamp(s.Path, s.Encoding, volumes, hashes), nil
}

// Bind an ordered list of volume digests to its path and filename encoding.
// A monitor can also pin recovery to the digest of a previous ZIP.
func sourceStamp(p, encoding string, names, hashes []string) string {
	sum := sha256.New()
	json.NewEncoder(sum).Encode([]any{p, encoding, names, hashes})
	return hex.EncodeToString(sum.Sum(nil))
}

// process reads one archive at a time. Failed sources never leave partial files
// in the shared output. Once a plan is approved, later archives keep its name
// reservations even if the codec encounters corruption during extraction.
func (b *batch) process(r *http.Request, s Source, catalog *Catalog, plan *Plan) error {
	tmp, err := os.MkdirTemp(b.work, "source-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	src := filepath.Join(tmp, "in")
	if err = os.Mkdir(src, 0700); err != nil {
		return err
	}
	stamp, err := b.stage(r, s, src)
	if err != nil {
		return err
	}
	if b.action != "inspect" && (s.Stamp != "" || b.action != "plan") && s.Stamp != stamp {
		return errors.New("压缩包或编码已变化，请重新浏览并预览")
	}
	a, err := codec.Open(r.Context(), filepath.Join(src, path.Base(s.Path)), s.Password, s.Encoding)
	if err != nil {
		return err
	}
	defer a.Close()
	count, names, err := validateTree(a.Entries)
	if err != nil {
		return err
	}
	if b.entries+count > maxEntries || b.nameBytes+names > maxNames {
		return errors.New("本批目录或文件名数量超限，请分批操作")
	}
	b.entries += count
	b.nameBytes += names
	if b.action == "inspect" {
		catalog.Stamp = stamp
		catalog.Entries = a.Entries
		return nil
	}
	selected, err := selection(a.Entries, s.Items)
	if err != nil {
		return err
	}
	if b.action == "preview" && (len(selected) != 1 || selected[0].Dir) {
		return errors.New("请选择一个文件预览")
	}
	mark := len(b.layout.added)
	approved := false
	defer func() {
		if !approved {
			b.layout.rollback(mark)
		}
	}()
	plan.Wrapper = wrapperName(a.Entries)
	options := b.input
	// When a download groups sources by archive name, reuse an identical
	// top-level folder so the ZIP contains "work/a", not "work/work/a".
	if b.action == "download" && options.Group && plan.Wrapper == archiveBase(s.Path) {
		options.Strip = true
	}
	rows, err := b.layout.mapSelection(s, options, plan.Wrapper, selected)
	if err != nil {
		return err
	}
	remaining := b.remainingOutput
	for _, row := range rows {
		if row.Target == "" || row.Dir {
			continue
		}
		if row.Size > remaining {
			switch b.action {
			case "download":
				return errors.New("选中的文件超过 512 MiB，请分批下载或提取到 NAS")
			case "preview":
				return errors.New("文件超过 12 MiB，请下载后查看")
			default:
				return errors.New("提取总量超过 16 GiB，请分批操作")
			}
		}
		remaining -= row.Size
	}
	// A content stamp pins the input. A separate digest pins this source's
	// exact output, independently of unrelated archives in the same batch.
	h := sha256.New()
	if err := json.NewEncoder(h).Encode([]any{stamp, b.input.Parent, b.input.Name, rows}); err != nil {
		return err
	}
	token := hex.EncodeToString(h.Sum(nil))
	if b.action == "extract" && token != s.Token {
		return errors.New("提取方案已变化，请重新预览")
	}
	approved = true
	b.remainingOutput = remaining
	if b.action != "plan" {
		if err := stageSelection(r.Context(), a, rows, tmp, b.output); err != nil {
			return err
		}
	}
	plan.Entries, plan.Stamp, plan.Token = rows, stamp, token
	return nil
}

var errAssemble = errors.New("无法合并临时文件，本批未发布")

func stageSelection(ctx context.Context, a *codec.Archive, rows []Mapping, tmp, output string) error {
	// Numbered private names prevent the codec from writing to member paths.
	targets := make(map[string]string)
	for i, row := range rows {
		if row.Target != "" && !row.Dir {
			targets[row.Path] = filepath.Join(tmp, fmt.Sprintf("entry-%d", i))
		}
	}
	if len(targets) > 0 {
		if err := a.Extract(ctx, targets); err != nil {
			return err
		}
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if row.Target == "" {
			continue
		}
		dest := filepath.Join(output, row.Target)
		dir := dest
		if !row.Dir {
			dir = filepath.Dir(dest)
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return errAssemble
		}
		if !row.Dir {
			if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
				return errAssemble
			}
			if err := os.Rename(targets[row.Path], dest); err != nil {
				return errAssemble
			}
		}
	}
	return nil
}

func operate(r *http.Request, action string, in Input, work string, progress func(string)) (any, error) {
	switch action {
	case "create":
		return createWithHook(r, in, work, progress, nil)
	case "plan", "extract":
		if err := checkDestination(r, in); err != nil {
			return nil, err
		}
	case "preview":
		if len(in.Sources) != 1 {
			return nil, errors.New("请选择一个文件预览")
		}
	case "inspect", "download":
	default:
		return nil, errors.New("不支持的操作")
	}
	if len(in.Sources) == 0 || len(in.Sources) > maxArchives {
		return nil, errors.New("请选择 1 至 128 个压缩包")
	}
	if in.Conflict == "" {
		in.Conflict = "rename"
	}
	if in.Conflict != "rename" && in.Conflict != "skip" {
		return nil, errors.New("没有选择有效的冲突处理方式")
	}
	b := batch{action: action, input: in, work: work, output: filepath.Join(work, "output"), layout: newLayout(), remainingInput: maxBytes, remainingOutput: maxBytes}
	if action == "preview" || action == "download" {
		// Downloads always include every selection and preserve its source.
		b.input.Conflict = "rename"
		b.input.Group = len(in.Sources) > 1
		b.input.Strip = false
		b.remainingOutput = maxDownload
		if action == "preview" {
			b.remainingOutput = maxPreview
		}
	}
	catalogs, plans := make([]Catalog, len(in.Sources)), make([]Plan, len(in.Sources))
	var count int
	var only Mapping
	seen := map[string]bool{}
	for i, s := range in.Sources {
		if s.Encoding == "" {
			s.Encoding = "auto"
		}
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		if seen[s.Path] {
			return nil, errors.New("请移除重复的压缩包")
		}
		seen[s.Path] = true
		progress(fmt.Sprintf("%d / %d · %s", i+1, len(in.Sources), path.Base(s.Path)))
		catalogs[i] = Catalog{Path: s.Path, Entries: []codec.Entry{}}
		plans[i] = Plan{Path: s.Path, Entries: []Mapping{}}
		err := b.process(r, s, &catalogs[i], &plans[i])
		if err != nil {
			if action == "preview" || action == "download" || errors.Is(err, errAssemble) {
				return nil, fmt.Errorf("%s：%w", path.Base(s.Path), err)
			}
			catalogs[i].Error, plans[i].Error = err.Error(), err.Error()
			continue
		}
		for _, row := range plans[i].Entries {
			if row.Target != "" {
				count++
				only = row
			}
		}
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	switch action {
	case "inspect":
		return catalogs, nil
	case "extract":
		if count > 0 {
			progress("正在写入 NAS")
			if err := publish(r, b.output, in.Parent, in.Name, progress); err != nil {
				return nil, err
			}
		}
		return plans, nil
	case "plan":
		return plans, nil
	default:
		if count == 0 {
			return nil, errors.New("没有可下载的项目")
		}
		if count == 1 && !only.Dir {
			return Artifact{Path: filepath.Join(b.output, only.Target), Name: path.Base(only.Path)}, nil
		}
		progress("正在生成下载包")
		name := "选中文件.zip"
		dest := filepath.Join(work, name)
		if _, err := codec.Create(r.Context(), b.output, dest, "", 0); err != nil {
			return nil, err
		}
		if f, err := os.Stat(dest); err != nil || f.Size() > maxDownload {
			return nil, errors.New("无法生成 512 MiB 以内的下载包，请分批下载")
		}
		os.RemoveAll(b.output)
		return Artifact{Path: dest, Name: name}, nil
	}
}

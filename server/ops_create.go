package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"

	"tos-archive-manager/codec"
)

type createItem struct {
	source File
	target string
}

// Resolve all selections through their TOS parent listings. Group requests by
// parent so selecting thousands of files doesn't repeat a paginated listing.
func createItems(r *http.Request, sources []Source) ([]createItem, error) {
	if len(sources) == 0 || len(sources) > maxEntries {
		return nil, errors.New("请选择 1 至 50,000 个来源")
	}
	roots, err := list(r, "")
	if err != nil {
		return nil, err
	}
	found := map[string]File{}
	for _, root := range roots {
		found[root.Path] = root
	}
	parents := map[string]map[string]bool{}
	for _, s := range sources {
		if !path.IsAbs(s.Path) || path.Clean(s.Path) != s.Path {
			return nil, errors.New("来源路径无效")
		}
		if _, ok := found[s.Path]; ok {
			continue
		}
		p := path.Dir(s.Path)
		if parents[p] == nil {
			parents[p] = map[string]bool{}
		}
		parents[p][s.Path] = true
	}
	for p, requested := range parents {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		files, err := list(r, p)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if requested[f.Path] {
				found[f.Path] = f
			}
		}
	}
	var items []createItem
	tree := subtree{newLayout(), "error", map[string]resolved{".": {}}}
	total := int64(0)
	enqueue := func(f File, alias string) error {
		if !validRelative(alias) {
			return fmt.Errorf("无效的包内路径：%s", alias)
		}
		if _, err := tree.entry(alias, f.Dir); err != nil {
			return err
		}
		if len(items) >= maxEntries {
			return errors.New("本批来源超过 50,000 项")
		}
		if !f.Dir && f.Size > 0 {
			if f.Size > maxBytes-total {
				return errors.New("本批打包量超过 16 GiB")
			}
			total += f.Size
		}
		items = append(items, createItem{f, alias})
		return nil
	}
	for _, s := range sources {
		f, ok := found[s.Path]
		if !ok {
			return nil, fmt.Errorf("来源不存在或不可访问：%s", s.Path)
		}
		name := s.Alias
		if name == "" {
			name = path.Base(s.Path)
		}
		if err := enqueue(f, name); err != nil {
			return nil, err
		}
	}
	for i := 0; i < len(items); i++ {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		item := items[i]
		if !item.source.Dir {
			continue
		}
		children, err := list(r, item.source.Path)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if !validLeaf(child.Name) || child.Path != path.Join(item.source.Path, child.Name) {
				return nil, errors.New("无法打包无效或受保护的路径")
			}
			if err := enqueue(child, path.Join(item.target, child.Name)); err != nil {
				return nil, err
			}
		}
	}
	return items, nil
}

func createWithHook(r *http.Request, in Input, work string, progress func(string), beforePublish func(string) error) ([]string, error) {
	if err := in.Options.Validate(in.Format, in.Password, in.VolumeBytes); err != nil {
		return nil, err
	}
	filename := in.Name + "." + in.Format
	if !validLeaf(filename) || (in.VolumeBytes != 0 && !validLeaf(filename+".001")) || in.VolumeBytes < 0 || in.VolumeBytes > maxBytes {
		return nil, errors.New("压缩包名称或分卷大小无效")
	}
	if err := checkDestination(r, in); err != nil {
		return nil, err
	}
	progress("正在整理包内目录")
	items, err := createItems(r, in.Sources)
	if err != nil {
		return nil, err
	}
	src := filepath.Join(work, "input")
	out := filepath.Join(work, "output")
	for _, p := range []string{src, out} {
		if err := os.Mkdir(p, 0700); err != nil {
			return nil, err
		}
	}
	remaining := maxBytes
	for i, item := range items {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		progress(fmt.Sprintf("%d / %d · %s", i+1, len(items), item.target))
		target := filepath.Join(src, item.target)
		dir := target
		if !item.source.Dir {
			dir = filepath.Dir(target)
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		if !item.source.Dir {
			if err := copyInput(r, item.source.Path, target, &remaining, nil); err != nil {
				return nil, fmt.Errorf("%s：%w", item.source.Path, err)
			}
		}
	}
	if in.Verify {
		progress("正在压缩并校验内容")
	} else {
		progress("正在压缩")
	}
	paths, err := codec.CreateWithOptions(r.Context(), src, filepath.Join(out, filename), in.Password, in.VolumeBytes, in.Options)
	if err != nil {
		return nil, err
	}
	if err := os.RemoveAll(src); err != nil {
		return nil, err
	}
	if beforePublish != nil {
		if err := beforePublish(out); err != nil {
			return nil, err
		}
	}
	progress("正在写入 NAS")
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	if err := publish(r, out, in.Parent, in.Name, progress); err != nil {
		return nil, err
	}
	for i, p := range paths {
		paths[i] = path.Join(in.Parent, in.Name, filepath.Base(p))
	}
	return paths, nil
}

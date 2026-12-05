package main

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"tos-archive-manager/codec"
)

func validLeaf(s string) bool {
	return usableName(s) && len(s) <= 255 && !strings.Contains(s, ":")
}

func validRelative(p string) bool {
	if len(p) > 2048 || strings.Count(p, "/") >= 64 {
		return false
	}
	for _, s := range strings.Split(p, "/") {
		if !validLeaf(s) {
			return false
		}
	}
	return true
}

func nameKey(s string) string { return norm.NFC.String(cases.Fold().String(s)) }

// Include implicit directories in both limits. The browser also materializes
// these when building the tree.
func validateTree(entries []codec.Entry) (int, int, error) {
	seen := map[string]bool{}
	names := 0
	for _, e := range entries {
		if !validRelative(e.Path) || e.Size < 0 {
			return 0, 0, errors.New("包内含有无效或受保护的路径")
		}
		dir := e.Dir
		for p := e.Path; p != "."; p = path.Dir(p) {
			if isDir, ok := seen[p]; ok {
				if !dir || !isDir {
					return 0, 0, fmt.Errorf("包内路径重复：%s", p)
				}
				break
			}
			seen[p] = dir
			names += len(p)
			if len(seen) > maxEntries || names > maxNames {
				return 0, 0, errors.New("压缩包的目录或文件名数量超限")
			}
			dir = true
		}
	}
	return len(seen), names, nil
}

func selection(all []codec.Entry, items []string) ([]codec.Entry, error) {
	if items == nil {
		return all, nil
	}
	if len(items) == 0 || len(items) > maxEntries {
		return nil, errors.New("请选择文件或目录")
	}
	requested := make(map[string]bool, len(items))
	for _, name := range items {
		requested[name] = false
	}
	out := make([]codec.Entry, 0, len(items))
	for _, e := range all {
		chosen := false
		for p := e.Path; p != "."; p = path.Dir(p) {
			if _, ok := requested[p]; ok {
				requested[p] = true
				chosen = true
			}
		}
		if chosen {
			out = append(out, e)
		}
	}
	for _, found := range requested {
		if !found {
			return nil, errors.New("部分选项已不存在，请重新选择")
		}
	}
	return out, nil
}

func wrapperName(entries []codec.Entry) string {
	var sole string
	hasChild := false
	for _, e := range entries {
		first, _, nested := strings.Cut(e.Path, "/")
		if sole != "" && first != sole {
			return ""
		}
		if nested {
			hasChild = true
		} else if !e.Dir {
			return ""
		}
		sole = first
	}
	if !hasChild {
		return ""
	}
	return sole
}

var archiveSuffix = regexp.MustCompile(`(?i)(\.(zip|7z)(\.001)?|(\.part0*1)?\.rar|\.tar(\.(gz|bz2|xz|zst))?|\.t?(gz|bz2|xz|zst))$`)

func archiveBase(p string) string {
	raw := path.Base(p)
	base := archiveSuffix.ReplaceAllString(raw, "")
	if !validLeaf(base) {
		return raw
	}
	return base
}

type node struct {
	path string
	dir  bool
}
type layout struct {
	used  map[string]node
	added []string
	next  map[string]int
	names int
}

func newLayout() *layout { return &layout{used: map[string]node{}, next: map[string]int{}} }

func (l *layout) rollback(mark int) {
	for _, key := range l.added[mark:] {
		l.names -= len(l.used[key].path)
		delete(l.used, key)
	}
	l.added = l.added[:mark]
	clear(l.next)
}

type resolved struct {
	target   string
	conflict bool
}

func (l *layout) reserve(parent resolved, leaf, policy string, dir, merge bool) (resolved, error) {
	if parent.target == "" && parent.conflict {
		return parent, nil
	}
	wanted := path.Join(parent.target, leaf)
	key := nameKey(wanted)
	target := wanted
	if old, exists := l.used[key]; exists {
		if dir && merge && old.dir && old.path == wanted {
			return resolved{target, parent.conflict}, nil
		}
		switch policy {
		case "error":
			return resolved{}, fmt.Errorf("包内路径冲突：%s", wanted)
		case "skip":
			return resolved{"", true}, nil
		case "rename":
			ext := path.Ext(leaf)
			if dir || ext == leaf {
				ext = ""
			}
			stem := strings.TrimSuffix(leaf, ext)
			for n := max(l.next[key], 2); ; n++ {
				target = path.Join(parent.target, fmt.Sprintf("%s (%d)%s", stem, n, ext))
				k := nameKey(target)
				if _, exists := l.used[k]; !exists {
					l.next[key] = n + 1
					key = k
					break
				}
			}
		}
	}
	if !validRelative(target) {
		return resolved{}, errors.New("目标路径无效或过长，请减少目录层级或缩短名称")
	}
	if len(l.used) >= maxEntries || l.names+len(target) > maxNames {
		return resolved{}, errors.New("本批输出目录或文件名数量超限")
	}
	l.used[key] = node{target, dir}
	l.added = append(l.added, key)
	l.names += len(target)
	return resolved{target, parent.conflict || target != wanted}, nil
}

// At a directory collision all children must use the same replacement path.
// Folders with identical spelling can be merged unless they group whole sources.
type subtree struct {
	layout *layout
	policy string
	dirs   map[string]resolved
}

func (t *subtree) entry(p string, dir bool) (resolved, error) {
	if dir {
		if known, ok := t.dirs[p]; ok {
			return known, nil
		}
	}
	parent, err := t.entry(path.Dir(p), true)
	if err != nil {
		return resolved{}, err
	}
	target, err := t.layout.reserve(parent, path.Base(p), t.policy, dir, true)
	if err == nil && dir {
		t.dirs[p] = target
	}
	return target, err
}

func (l *layout) mapSelection(s Source, in Input, wrapper string, selected []codec.Entry) ([]Mapping, error) {
	rows := make([]Mapping, 0, len(selected))
	if len(selected) == 0 {
		return rows, nil
	}
	var prefix resolved
	if in.Group {
		var err error
		prefix, err = l.reserve(resolved{}, archiveBase(s.Path), in.Conflict, true, false)
		if err != nil {
			return nil, err
		}
	}
	t := subtree{l, in.Conflict, map[string]resolved{".": prefix}}
	for _, e := range selected {
		p := e.Path
		if in.Strip && wrapper != "" {
			if p == wrapper {
				continue
			}
			p = strings.TrimPrefix(p, wrapper+"/")
		}
		r, err := t.entry(p, e.Dir)
		if err != nil {
			return nil, err
		}
		rows = append(rows, Mapping{Path: e.Path, Target: r.target, Size: e.Size, Dir: e.Dir, Conflict: r.conflict})
	}
	return rows, nil
}

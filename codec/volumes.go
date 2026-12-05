package codec

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	maxBytes   int64 = 16 << 30
	maxEntries       = 50000
	maxParts         = 512
)

var partRAR = regexp.MustCompile(`(?i)^(.*\.part)([0-9]+)\.rar$`)

func format(name string) string {
	name = strings.ToLower(name)
	switch {
	case strings.HasSuffix(name, ".7z"), strings.HasSuffix(name, ".7z.001"):
		return "7z"
	case strings.HasSuffix(name, ".zip"), strings.HasSuffix(name, ".zip.001"):
		return "zip"
	case strings.HasSuffix(name, ".rar"):
		if m := partRAR.FindStringSubmatch(name); m != nil {
			if n, _ := strconv.Atoi(m[2]); n != 1 {
				return ""
			}
		}
		return "rar"
	case strings.HasSuffix(name, ".tar"):
		return "tar"
	case strings.HasSuffix(name, ".tar.gz"), strings.HasSuffix(name, ".tgz"):
		return "tar.gz"
	case strings.HasSuffix(name, ".tar.bz2"), strings.HasSuffix(name, ".tbz2"):
		return "tar.bz2"
	case strings.HasSuffix(name, ".tar.xz"), strings.HasSuffix(name, ".txz"):
		return "tar.xz"
	case strings.HasSuffix(name, ".tar.zst"), strings.HasSuffix(name, ".tzst"):
		return "tar.zst"
	case strings.HasSuffix(name, ".gz"), strings.HasSuffix(name, ".xz"), strings.HasSuffix(name, ".bz2"), strings.HasSuffix(name, ".zst"):
		return filepath.Ext(name)[1:]
	default:
		return ""
	}
}

func Supported(name string) bool {
	return format(name) != ""
}

// Volumes returns the first volume and contiguous siblings. Only basenames from
// the caller's authorized directory listing can be returned.
func Volumes(first string, siblings []string) ([]string, error) {
	if first != filepath.Base(first) || !Supported(first) {
		return nil, errors.New("请选择支持的压缩包或其第一个分卷")
	}
	parts := []string{first}
	var prefix, suffix string
	var width, start int
	switch {
	case strings.HasSuffix(first, ".001"):
		prefix, width, start = first[:len(first)-3], 3, 2
	case format(first) == "rar":
		if m := partRAR.FindStringSubmatch(first); m != nil {
			prefix, suffix, width, start = m[1], first[len(first)-4:], len(m[2]), 2
		} else {
			prefix, width = first[:len(first)-2], 2
		}
	default:
		return parts, nil
	}
	found := make(map[int]string)
	for _, s := range siblings {
		if s == first || !strings.HasPrefix(s, prefix) || !strings.HasSuffix(s, suffix) ||
			len(s) < len(prefix)+len(suffix)+width {
			continue
		}
		digits := s[len(prefix) : len(s)-len(suffix)]
		n, err := strconv.Atoi(digits)
		if err != nil || n < start || fmt.Sprintf("%0*d", width, n) != digits {
			continue
		}
		if n-start >= maxParts-1 {
			return nil, errors.New("分卷数量超过 512")
		}
		found[n] = s
	}
	for i := start; i < start+len(found); i++ {
		s, ok := found[i]
		if !ok {
			return nil, fmt.Errorf("缺少分卷 %s%0*d%s", prefix, width, i, suffix)
		}
		parts = append(parts, s)
	}
	return parts, nil
}

// concat implements random access on byte-split .zip.001 and .7z.001 without
// allocating another archive-sized copy. RAR uses its own volume protocol.
type concat struct {
	files []*os.File
	ends  []int64
	size  int64
}

func (v *concat) Close() {
	for _, f := range v.files {
		f.Close()
	}
}

func (v *concat) ReadAt(p []byte, off int64) (n int, err error) {
	if off < 0 {
		return 0, io.EOF
	}
	for len(p) > 0 {
		i := sort.Search(len(v.ends), func(i int) bool { return v.ends[i] > off })
		if i == len(v.ends) {
			return n, io.EOF
		}
		start := int64(0)
		if i > 0 {
			start = v.ends[i-1]
		}
		k, err := v.files[i].ReadAt(p[:min(int64(len(p)), v.ends[i]-off)], off-start)
		n += k
		if err != nil {
			return n, err
		}
		p = p[k:]
		off += int64(k)
	}
	return n, nil
}

func (v *concat) load(first string) error {
	dir := filepath.Dir(first)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var siblings []string
	for _, e := range entries {
		siblings = append(siblings, e.Name())
	}
	names, err := Volumes(filepath.Base(first), siblings)
	if err != nil {
		return err
	}
	for _, name := range names {
		p := filepath.Join(dir, name)
		st, err := os.Lstat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return errors.New("压缩包或分卷不存在、为空或不是普通文件")
		}
		if st.Size() > maxBytes-v.size {
			return errors.New("压缩包总大小超过 16 GiB")
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		v.files = append(v.files, f)
		v.size += st.Size()
		v.ends = append(v.ends, v.size)
	}
	return nil
}

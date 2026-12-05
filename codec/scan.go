package codec

import (
	"archive/tar"
	"compress/bzip2"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"
	"github.com/nwaples/rardecode/v2"
	"github.com/unxed/sevenzip"
	"github.com/unxed/xz"
	"github.com/unxed/xz/lzma"
	"golang.org/x/text/unicode/norm"
)

type index struct {
	digests   map[string][32]byte
	entries   []Entry
	names     map[string]bool
	targets   map[string]string
	total     int64
	nameBytes int
}

func (i *index) add(name string, mode fs.FileMode, size int64) (string, error) {
	if t := mode.Type(); t != 0 && t != fs.ModeDir {
		return "", errors.New("压缩包包含链接或特殊文件")
	}
	for strings.HasPrefix(name, "./") {
		name = name[2:]
	}
	if mode.IsDir() {
		if size != 0 {
			return "", errors.New("目录条目长度无效")
		}
		if name == "." || name == "" {
			return "", nil
		}
		name = strings.TrimSuffix(name, "/")
	}
	if !utf8.ValidString(name) || strings.ContainsRune(name, utf8.RuneError) {
		return "", errors.New("文件名无法解码，请切换文件名编码")
	}
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, `\:`) ||
		strings.IndexFunc(name, unicode.IsControl) >= 0 || len(name) > 2048 || strings.Count(name, "/") >= 64 {
		return "", errors.New("包含不安全或过长的文件路径")
	}
	for _, p := range strings.Split(name, "/") {
		if len(p) > 255 {
			return "", errors.New("文件名超过 255 字节")
		}
	}
	if size < 0 || size > maxBytes-i.total {
		return "", errors.New("解压后总大小未知或超过 16 GiB")
	}
	i.nameBytes += len(name)
	if len(i.entries) >= maxEntries || i.nameBytes > 8<<20 {
		return "", errors.New("超过 50,000 条目或文件名总长度超过 8 MiB")
	}
	k := norm.NFC.String(name)
	if _, ok := i.names[k]; ok {
		return "", errors.New("包含重复的文件路径")
	}
	i.names[k] = mode.IsDir()
	i.total += size
	i.entries = append(i.entries, Entry{Path: name, Size: size, Dir: mode.IsDir()})
	if mode.IsDir() {
		return "", nil
	}
	if i.digests != nil {
		return name, nil
	}
	target := i.targets[name]
	delete(i.targets, name)
	return target, nil
}

func (i *index) validate() error {
	if len(i.targets) > 0 {
		return errors.New("所选文件不在压缩包中")
	}
	for name := range i.names {
		for p := path.Dir(name); p != "."; p = path.Dir(p) {
			if dir, ok := i.names[p]; ok && !dir {
				return errors.New("压缩包有同名文件和目录")
			}
		}
	}
	return nil
}

func scan(r request) ([]Entry, error) {
	v := new(concat)
	defer v.Close()
	if err := v.load(r.First); err != nil {
		return nil, err
	}
	idx := &index{names: make(map[string]bool), targets: r.Targets, digests: r.digests, entries: []Entry{}}
	var err error
	switch typ := format(filepath.Base(r.First)); typ {
	case "zip":
		err = idx.zip(v, r)
	case "7z":
		err = idx.seven(v, r)
	case "rar":
		err = idx.rar(r)
	default:
		err = idx.stream(v, typ)
	}
	if err != nil {
		return nil, err
	}
	if err = idx.validate(); err != nil {
		return nil, err
	}
	if r.Targets != nil {
		return nil, nil
	}
	return idx.entries, nil
}

func newFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}

// Drain one byte beyond the advertised size to detect wrong lengths and force
// EOF-based integrity checks. Never retain the staged file after failure.
func (i *index) save(target string, r io.Reader, size int64, crc *uint32) error {
	if i.digests != nil {
		// Verification uses no extraction targets and never writes a second copy.
		want, ok := i.digests[target]
		h := sha256.New()
		c := crc32.NewIEEE()
		n, err := io.Copy(io.MultiWriter(h, c), io.LimitReader(r, size+1))
		if !ok || err != nil || n != size || (crc != nil && c.Sum32() != *crc) || [32]byte(h.Sum(nil)) != want {
			return errors.New("压缩后内容校验失败：" + target)
		}
		return nil
	}
	f, err := newFile(target)
	if err != nil {
		return errors.New("不能创建临时文件，请检查剩余空间和重名")
	}
	var w io.Writer = f
	h := crc32.NewIEEE()
	if crc != nil {
		w = io.MultiWriter(w, h)
	}
	n, err := io.Copy(w, io.LimitReader(r, size+1))
	err = errors.Join(err, f.Close())
	if err != nil || n != size || (crc != nil && h.Sum32() != *crc) {
		os.Remove(target)
		return errors.New("读取或校验失败，请检查压缩包、分卷、密码及剩余空间")
	}
	return nil
}

// Multi-threaded 7-Zip emits independently compressed LZMA2 chunks.
// Decode sequentially so a large solid file cannot queue whole uncompressed
// chunks in memory. Hiding ReaderAt disables the upstream parallel fast path.
type lzmaStream struct {
	io.ReadCloser
	source io.Closer
}

func (r lzmaStream) Close() error { return errors.Join(r.ReadCloser.Close(), r.source.Close()) }
func readLZMA2(props []byte, _ uint64, sources []io.ReadCloser) (io.ReadCloser, error) {
	if len(props) != 1 || len(sources) != 1 {
		return nil, errors.New("无效的 LZMA2 数据")
	}
	size, err := lzma.DecodeDictCap(props[0])
	if err != nil || size > 256<<20 {
		return nil, errors.New("LZMA2 字典无效或超过 256 MiB")
	}
	reader, err := (lzma.Reader2Config{DictCap: int(size)}).NewReader2(struct{ io.Reader }{sources[0]})
	if err != nil {
		return nil, err
	}
	return lzmaStream{reader, sources[0]}, nil
}

func (i *index) seven(v *concat, r request) error {
	sevenzip.RegisterDecompressor([]byte{0x21}, readLZMA2)
	if r.checkEncrypted {
		if _, err := sevenzip.NewReaderWithPassword(v, v.size, ""); err == nil {
			return errors.New("7z 目录未加密")
		}
	}
	s, err := sevenzip.NewReaderWithPassword(v, v.size, r.Password)
	if err != nil {
		return errors.New("无法读取 7z 目录，请检查密码、分卷和文件完整性")
	}
	for _, f := range s.File {
		size := int64(f.UncompressedSize)
		t, err := i.add(f.Name, f.Mode(), size)
		if err != nil {
			return err
		}
		if t == "" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return errors.New("无法打开 7z 条目，请检查密码及压缩方式")
		}
		err = errors.Join(i.save(t, rc, size, &f.CRC32), rc.Close())
		if err != nil {
			return err
		}
	}
	return nil
}

func (i *index) rar(r request) error {
	root, err := os.OpenRoot(filepath.Dir(r.First))
	if err != nil {
		return err
	}
	defer root.Close()
	opts := []rardecode.Option{rardecode.FileSystem(root.FS()), rardecode.Password(r.Password), rardecode.MaxDictionarySize(128 << 20)}
	name := filepath.Base(r.First)
	bad := errors.New("无法读取 RAR，请检查密码和分卷，字典不能超过 128 MiB")
	visit := func(f *rardecode.FileHeader) (string, error) {
		if f.LinkType != 0 || f.UnKnownSize {
			return "", errors.New("不支持含链接或未声明大小的 RAR")
		}
		return i.add(f.Name, f.Mode(), f.UnPackedSize)
	}
	if len(i.targets) == 0 {
		files, err := rardecode.List(name, opts...)
		if err != nil {
			return bad
		}
		for _, f := range files {
			if _, err := visit(&f.FileHeader); err != nil {
				return err
			}
		}
		return nil
	}
	rc, err := rardecode.OpenReader(name, opts...)
	if err != nil {
		return bad
	}
	defer rc.Close()
	for {
		f, err := rc.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return bad
		}
		t, err := visit(f)
		if err != nil {
			return err
		}
		if t != "" {
			if err := i.save(t, rc, f.UnPackedSize, nil); err != nil {
				return err
			}
		}
	}
}

func (i *index) stream(v *concat, typ string) error {
	var stream io.Reader = io.NewSectionReader(v, 0, v.size)
	bad := errors.New("无法读取压缩流，文件可能损坏或超出大小限制")
	switch strings.TrimPrefix(typ, "tar.") {
	case "zst":
		z, err := zstd.NewReader(stream, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return bad
		}
		defer z.Close()
		stream = z
	case "gz":
		g, err := gzip.NewReader(stream)
		if err != nil {
			return bad
		}
		defer g.Close()
		stream = g
	case "bz2":
		stream = bzip2.NewReader(stream)
	case "xz":
		x, err := xz.NewReader(stream)
		if err != nil {
			return bad
		}
		stream = x
	}
	if typ != "tar" && !strings.HasPrefix(typ, "tar.") {
		// Ignore names carried by the stream. Derive the entry solely from the
		// authorized basename and measure it while checking the complete stream.
		file := filepath.Base(v.files[0].Name())
		name := strings.TrimSuffix(file, filepath.Ext(file))
		target, err := i.add(name, 0600, 0)
		if err != nil {
			return err
		}
		var w io.Writer = io.Discard
		var out *os.File
		if target != "" {
			out, err = newFile(target)
			if err != nil {
				return err
			}
			w = out
		}
		n, err := io.Copy(w, io.LimitReader(stream, maxBytes+1))
		if out != nil {
			err = errors.Join(err, out.Close())
		}
		if err != nil || n > maxBytes {
			if out != nil {
				os.Remove(target)
			}
			return bad
		}
		i.entries[0].Size = n
		return nil
	}
	// TAR headers, padding and skipped entries are subject to this limit too.
	lim := &io.LimitedReader{R: stream, N: maxBytes + 128<<20}
	tr := tar.NewReader(lim)
	for {
		f, err := tr.Next()
		if err == io.EOF {
			// TAR end markers can precede the gzip/xz/bzip2 stream checksum.
			if _, err = io.Copy(io.Discard, lim); err != nil || lim.N == 0 {
				return bad
			}
			return nil
		}
		if err != nil {
			return bad
		}
		switch f.Typeflag {
		case tar.TypeXGlobalHeader:
			continue
		case tar.TypeReg, tar.TypeDir:
		default:
			return errors.New("TAR 包含链接或特殊文件")
		}
		t, err := i.add(f.Name, f.FileInfo().Mode(), f.Size)
		if err != nil {
			return err
		}
		if t != "" {
			if err = i.save(t, tr, f.Size, nil); err != nil {
				return err
			}
		}
	}
}

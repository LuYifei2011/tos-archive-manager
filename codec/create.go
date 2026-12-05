package codec

import (
	"archive/zip"
	"bufio"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	encrypted "github.com/yeka/zip"
)

// Bounded output for TAR and the Unicode-password ZIP writer.
type volumes struct {
	dest      string
	split     bool
	size, off int64
	files     []*os.File
}

func (v *volumes) Write(p []byte) (int, error) {
	if v.off+int64(len(p)) > maxBytes {
		return 0, errors.New("生成的压缩包超过 16 GiB")
	}
	n := 0
	for len(p) > 0 {
		i := int(v.off / v.size)
		offset := v.off % v.size
		if i >= maxParts {
			return n, errors.New("超过 512 卷，请增大分卷大小")
		}
		for len(v.files) <= i {
			path := v.dest
			if v.split {
				path = fmt.Sprintf("%s.%03d", path, len(v.files)+1)
			}
			f, err := newFile(path)
			if err != nil {
				return n, err
			}
			v.files = append(v.files, f)
		}
		k, err := v.files[i].WriteAt(p[:min(int64(len(p)), v.size-offset)], offset)
		n += k
		v.off += int64(k)
		if err != nil {
			return n, err
		}
		p = p[k:]
	}
	return n, nil
}

type addHeader func(name string, info fs.FileInfo) (io.Writer, error)

func writerFor(out io.Writer, typ, password, level string) (addHeader, io.Closer, error) {
	method := uint16(zip.Deflate)
	if level == "store" {
		method = zip.Store
	}
	if typ != "zip" {
		return tarWriter(out, typ, level)
	}
	w := encrypted.NewWriter(out)
	return func(name string, info fs.FileInfo) (io.Writer, error) {
		f := &encrypted.FileHeader{Name: name, Flags: 0x800}
		f.SetModTime(info.ModTime())
		if info.IsDir() {
			f.Name += "/"
			f.SetMode(fs.ModeDir | 0755)
		} else {
			f.Method = method
			f.SetPassword(password)
			f.SetEncryptionMethod(encrypted.AES256Encryption)
		}
		item, err := w.CreateHeader(f)
		// AES Store emits its salt on the first write, even for an empty file.
		if err == nil && !info.IsDir() && method == zip.Store && info.Size() == 0 {
			_, err = item.Write(nil)
		}
		return item, err
	}, w, nil
}

func create(r request) ([]string, error) {
	if r.VolumeBytes < 0 || r.VolumeBytes > maxBytes {
		return nil, errors.New("分卷大小无效")
	}
	if rel, err := filepath.Rel(r.Source, r.Destination); err != nil || filepath.IsLocal(rel) {
		return nil, errors.New("压缩包不能放入打包源目录")
	}
	v := &volumes{dest: r.Destination, size: r.VolumeBytes, split: r.VolumeBytes > 0}
	if !v.split {
		v.size = maxBytes
	}
	out := bufio.NewWriterSize(v, 128<<10)
	typ := format(r.Destination)
	if err := r.Options.Validate(typ, r.Password, r.VolumeBytes); err != nil {
		return nil, err
	}
	external := (typ == "zip" || typ == "7z") && !unicodeZIP(typ, r.Password)
	var add addHeader
	var writer io.Closer
	var err error
	if !external {
		add, writer, err = writerFor(out, typ, r.Password, r.Compression)
		if err != nil {
			return nil, err
		}
	}
	idx := &index{names: make(map[string]bool)}
	var digests map[string][32]byte
	if r.Verify {
		digests = make(map[string][32]byte)
	}
	src := os.DirFS(r.Source)
	err = fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		size := info.Size()
		if info.IsDir() {
			size = 0
		}
		if _, err := idx.add(name, info.Mode(), size); err != nil {
			return err
		}
		var w io.Writer = io.Discard
		if external && !r.Verify {
			return nil
		}
		if !external {
			w, err = add(name, info)
		}
		if err != nil || info.IsDir() {
			return err
		}
		f, err := src.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if r.Verify {
			w = io.MultiWriter(w, h)
		}
		n, err := io.Copy(w, io.LimitReader(f, size+1))
		if r.Verify {
			digests[name] = [32]byte(h.Sum(nil))
		}
		if err == nil && n != size {
			return errors.New("源文件大小变化")
		}
		return err
	})
	if err == nil {
		err = idx.validate()
	}
	var paths []string
	if err == nil && external {
		paths, err = encode7zip(r, typ)
	} else if err == nil {
		err = writer.Close()
		if err == nil {
			err = out.Flush()
		}
	}
	for _, f := range v.files {
		paths = append(paths, f.Name())
		if e := f.Close(); err == nil {
			err = e
		}
	}
	if err == nil {
		// Catch encoder or split-boundary errors before the caller publishes
		// any volumes. With digests, also decode and check every file.
		got, checkErr := scan(request{checkEncrypted: r.Password != "", digests: digests, First: paths[0], Password: r.Password})
		// 7-Zip orders directories and files differently from WalkDir.
		compare := func(a, b Entry) int { return strings.Compare(a.Path, b.Path) }
		slices.SortFunc(got, compare)
		slices.SortFunc(idx.entries, compare)
		if checkErr != nil {
			err = fmt.Errorf("生成的压缩包未通过核对：%w", checkErr)
		} else if !slices.Equal(got, idx.entries) {
			err = errors.New("生成的压缩包目录未通过核对")
		}
	}
	if err != nil {
		for _, path := range paths {
			os.Remove(path)
		}
		return nil, fmt.Errorf("打包失败：%w", err)
	}
	return paths, nil
}

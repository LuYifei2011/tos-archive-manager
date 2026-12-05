package codec

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"unicode"

	"github.com/klauspost/compress/zstd"
	"github.com/unxed/xz"
)

// The zero value preserves the defaults for downloads and snapshot jobs.
type Options struct {
	Dictionary  int    `json:"dictionary"`
	Threads     int    `json:"threads"`
	NonSolid    bool   `json:"nonsolid"`
	Compression string `json:"compression"`
	Verify      bool   `json:"verify"`
}

func (o Options) Validate(format, password string, part int64) error {
	if format != "zip" && format != "7z" && (password != "" || part != 0) {
		return errors.New("只有 ZIP 和 7z 支持加密和分卷")
	}
	level := o.Compression
	if len(password) > 256 || strings.IndexFunc(password, unicode.IsControl) >= 0 {
		return errors.New("密码最多 256 字节，不能包含换行或控制字符")
	}
	if unicodeZIP(format, password) && (o.Threads != 0 || level != "" && level != "store") {
		return errors.New("ZIP 使用非 ASCII 密码时，请选标准或仅存储，并使用默认线程")
	}
	if (format != "7z" || level == "store") && (o.NonSolid || o.Dictionary != 0) {
		return errors.New("只有压缩的 7z 支持固实模式和字典")
	}
	switch o.Dictionary {
	case 0, 1, 2, 4, 8, 16:
	default:
		return errors.New("无效的 7z 字典大小")
	}
	if o.Threads != 0 && ((format != "7z" && format != "zip") || level == "store" || o.Threads != 1 && o.Threads != 2 && o.Threads != 4) {
		return errors.New("线程设置与格式不兼容")
	}
	if o.Threads == 4 && o.Dictionary > 4 {
		return errors.New("4 线程请使用不超过 4 MiB 的字典")
	}
	valid := level == ""
	switch format {
	case "zip", "7z", "tar.gz":
		valid = valid || (format != "tar.gz" && level == "store") || (format == "7z" && level == "independent") || (len(level) == 1 && level[0] >= '1' && level[0] <= '9')
	case "tar.xz":
		valid = valid || level == "1" || level == "4" || level == "16"
	case "tar.zst":
		valid = valid || level == "fast" || level == "better" || level == "best"
	case "tar":
	default:
		return errors.New("不支持创建此格式")
	}
	if !valid {
		return errors.New("所选压缩参数与格式或加密方式不兼容")
	}
	return nil
}

type tarOutput struct {
	*tar.Writer
	outer io.Closer
}

func (w tarOutput) Close() error {
	err := w.Writer.Close()
	if w.outer != nil {
		err = errors.Join(err, w.outer.Close())
	}
	return err
}

func tarWriter(out io.Writer, typ, level string) (addHeader, io.Closer, error) {
	var outer io.WriteCloser
	var err error
	n, _ := strconv.Atoi(level)
	switch typ {
	case "tar.gz":
		if n == 0 {
			n = gzip.DefaultCompression
		}
		outer, err = gzip.NewWriterLevel(out, n)
	case "tar.xz":
		outer, err = (xz.WriterConfig{DictCap: n << 20}).NewWriter(out)
	case "tar.zst":
		speed := map[string]zstd.EncoderLevel{"": zstd.SpeedDefault, "fast": zstd.SpeedFastest, "better": zstd.SpeedBetterCompression, "best": zstd.SpeedBestCompression}
		outer, err = zstd.NewWriter(out, zstd.WithEncoderLevel(speed[level]), zstd.WithEncoderConcurrency(1), zstd.WithLowerEncoderMem(true))
	}
	if err != nil {
		return nil, nil, err
	}
	if outer != nil {
		out = outer
	}
	w := tar.NewWriter(out)
	return func(name string, info fs.FileInfo) (io.Writer, error) {
		h := &tar.Header{Name: name, Size: info.Size(), Mode: 0644, Typeflag: tar.TypeReg, ModTime: info.ModTime()}
		if info.IsDir() {
			h.Size = 0
			h.Mode = 0755
			h.Typeflag = tar.TypeDir
		}
		return w, w.WriteHeader(h)
	}, tarOutput{w, outer}, nil
}

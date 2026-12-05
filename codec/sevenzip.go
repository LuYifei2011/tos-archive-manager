package codec

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// The production service never searches PATH or the source directory.
func sevenZipPath() string {
	if runtime.GOOS == "darwin" {
		if _, err := os.Stat("/opt/homebrew/bin/7zz"); err == nil {
			return "/opt/homebrew/bin/7zz"
		}
		return "/usr/local/bin/7zz"
	}
	return "/usr/local/archive-manager/bin/7zzs"
}

func unicodeZIP(typ, password string) bool {
	return typ == "zip" && strings.IndexFunc(password, func(r rune) bool { return r > 126 }) >= 0
}

// Only private staging paths and validated options enter argv. Pass "." as
// the entire file selection so names starting with @ or - remain ordinary data.
func encode7zip(r request, typ string) ([]string, error) {
	tmp, err := os.MkdirTemp(filepath.Dir(r.Destination), ".encode-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	dest := filepath.Join(tmp, "payload."+typ)
	level := r.Compression
	if level == "" || level == "independent" {
		level = "5"
	}
	if level == "store" {
		level = "0"
	}
	threads := r.Threads
	if threads == 0 {
		threads = 2
	}
	args := []string{"a", "-t" + typ, "-mx=" + level, "-mmt=" + strconv.Itoa(threads), "-sccUTF-8", "-spd", "-bsp0", "-bd", "-sse"}
	if typ == "7z" && level != "0" {
		dict := r.Dictionary
		if dict == 0 {
			dict = 8
			if threads == 4 {
				dict = 4
			}
		}
		args = append(args, fmt.Sprintf("-m0=LZMA2:d=%dm", dict), "-mf=off")
		if r.NonSolid || r.Compression == "independent" {
			args = append(args, "-ms=off")
		} else {
			args = append(args, "-ms=on")
		}
	}
	if typ == "zip" {
		args = append(args, "-mcu=on")
	}
	if r.Password != "" {
		args = append(args, "-p")
		if typ == "zip" {
			args = append(args, "-mem=AES256")
		} else {
			args = append(args, "-mhe=on")
		}
	}
	if r.VolumeBytes > 0 {
		size := fmt.Sprintf("-v%db", r.VolumeBytes)
		args = append(args, size)
		// The last -v size repeats indefinitely. Cap the number of tiny
		// volumes by directing any overflow to a large, rejected final part.
		if r.VolumeBytes < maxBytes/maxParts {
			for k := 1; k < maxParts; k++ {
				args = append(args, size)
			}
			args = append(args, "-v16g")
		}
	}
	cmd := exec.Command(sevenZipPath(), append(args, "--", dest, ".")...)
	cmd.Dir = r.Source
	cmd.Env = []string{"LC_ALL=C.UTF-8", "TMPDIR=" + tmp}
	if r.Password != "" {
		cmd.Stdin = strings.NewReader(r.Password + "\n")
	}
	if err = cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("7-Zip 打包失败（%d），请检查空间或减小字典和线程数", exit.ExitCode())
		}
		return nil, errors.New("无法启动应用自带的 7-Zip，请检查安装包")
	}
	files, err := os.ReadDir(tmp)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 || len(files) > maxParts {
		return nil, errors.New("没有生成压缩包或超过 512 卷，请增大分卷大小")
	}
	paths := make([]string, 0, len(files))
	for n, file := range files {
		suffix := ""
		if r.VolumeBytes > 0 {
			suffix = fmt.Sprintf(".%03d", n+1)
		}
		if file.Name() != filepath.Base(dest)+suffix || !file.Type().IsRegular() {
			return paths, errors.New("7-Zip 分卷或输出文件异常")
		}
		// No replacement of an existing destination. tmp is on the same volume.
		path := r.Destination + suffix
		if err := os.Link(dest+suffix, path); err != nil {
			return paths, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

func publish(r *http.Request, stagedDir, parent, name string, progress func(string)) error {
	if !usableName(name) {
		return errors.New("输出目录名无效")
	}
	a := accessFor(r)
	loc, err := a.location(parent)
	if err != nil {
		return err
	}
	if a.gate.devRoot == "" {
		return publishTOS(r, stagedDir, parent, name, progress)
	}
	// Everything below is used exclusively for the loopback test environment.
	dir, err := pinPath(loc, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	fd := int(dir.Fd())
	var info unix.Stat_t
	if err = unix.Fstatat(fd, name, &info, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return fmt.Errorf("输出目录已存在，请更换名称: %s", name)
	} else if !errors.Is(err, unix.ENOENT) {
		return err
	}

	tmp := stagePrefix + rand.Text()
	if err = unix.Mkdirat(fd, tmp, 0700); err != nil {
		if errors.Is(err, unix.EROFS) || errors.Is(err, unix.EACCES) {
			return errors.New("本地目录不可写")
		}
		return err
	}
	defer unix.Unlinkat(fd, tmp, unix.AT_REMOVEDIR)

	wrapper, err := unix.Openat(fd, tmp, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(wrapper)
	if err = unix.Fstat(wrapper, &info); err != nil {
		return err
	}
	if info.Mode&0777 != 0700 || int(info.Uid) != os.Geteuid() {
		return errors.New("无法在目标目录创建私有暂存区")
	}
	root, err := os.OpenRoot(path.Join(loc, tmp))
	if err != nil {
		return err
	}
	defer root.Close()
	anchor, err := root.Open(".")
	if err != nil {
		return err
	}
	var anchored unix.Stat_t
	err = unix.Fstat(int(anchor.Fd()), &anchored)
	anchor.Close()
	if err != nil || info.Dev != anchored.Dev || info.Ino != anchored.Ino {
		return errors.New("输出目录已变化")
	}
	if err = root.Mkdir("result", 0755); err != nil {
		return err
	}
	defer root.RemoveAll("result")
	if err = copyOutput(r.Context(), stagedDir, root); err != nil {
		return err
	}

	if err = checkPinned(dir, loc, true); err != nil {
		return err
	}
	if err = r.Context().Err(); err != nil {
		return err
	}
	if err = renameNoReplace(wrapper, "result", fd, name); err != nil {
		return fmt.Errorf("无法发布目录（禁止覆盖已有项目）: %w", err)
	}
	return nil
}

func copyOutput(ctx context.Context, source string, dest *os.Root) error {
	src, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer src.Close()
	buffer := make([]byte, 128*1024)
	return fs.WalkDir(src.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if !usableName(d.Name()) {
			return fmt.Errorf("不允许输出受保护或无效的名称: %q", d.Name())
		}
		target := "result/" + p
		if d.IsDir() {
			return dest.Mkdir(target, 0755)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("拒绝输出非普通文件: %s", p)
		}
		in, err := src.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := dest.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		_, err = io.CopyBuffer(struct{ io.Writer }{out}, checkedReader{ctx, in}, buffer)
		if err == nil {
			err = out.Sync()
		}
		return errors.Join(err, out.Close())
	})
}

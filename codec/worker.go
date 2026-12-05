// Package codec processes immutable, private staging files. The caller must
// authorize NAS paths separately and discard the entire staging area on error.
package codec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

type Entry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Dir  bool   `json:"dir"`
}

type Archive struct {
	Entries []Entry
	request request
}

type request struct {
	checkEncrypted bool
	Options
	digests                   map[string][32]byte
	First, Encoding, Password string
	Targets                   map[string]string
	Source, Destination       string
	VolumeBytes               int64
}

type result struct {
	Entries []Entry
	Files   []string
	Error   string
}

// A short-lived copy of this executable contains third-party decoders, their
// key caches and any panics. Credentials travel over stdin only. Closing the
// request can terminate even an uncooperative decoder.
const workerFlag = "--archive-codec"

func init() {
	if len(os.Args) != 2 || os.Args[1] != workerFlag {
		return
	}
	if runtime.GOOS == "linux" {
		// RLIMIT_DATA also covers anonymous writable mappings on Linux.
		var lim syscall.Rlimit
		if syscall.Getrlimit(syscall.RLIMIT_DATA, &lim) != nil {
			os.Exit(1)
		}
		lim.Cur = min(lim.Cur, 512<<20)
		if syscall.Setrlimit(syscall.RLIMIT_DATA, &lim) != nil {
			os.Exit(1)
		}
	}
	var req request
	if json.NewDecoder(io.LimitReader(os.Stdin, 128<<20)).Decode(&req) != nil {
		os.Exit(1)
	}
	var res result
	var err error
	if req.Source != "" {
		res.Files, err = create(req)
	} else {
		res.Entries, err = scan(req)
	}
	if err != nil {
		res = result{Error: err.Error()}
	}
	if json.NewEncoder(os.Stdout).Encode(res) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func run(ctx context.Context, r request) (result, error) {
	var res result
	if len(r.Password) > 256 {
		return res, errors.New("密码超过 256 字节")
	}
	exe, err := os.Executable()
	if err != nil {
		return res, err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return res, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, workerFlag)
	// Cancel the worker and its 7-Zip child together, including on timeout.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.Env = []string{"GOMAXPROCS=1", "GOMEMLIMIT=256MiB", "GORACE=atexit_sleep_ms=0"}
	cmd.Stdin = bytes.NewReader(data)
	var b bytes.Buffer
	cmd.Stdout = &b
	err = cmd.Run()
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if err != nil || json.Unmarshal(b.Bytes(), &res) != nil {
		return res, errors.New("归档进程退出，请检查压缩包是否完整及设备可用内存")
	}
	if res.Error != "" {
		return res, errors.New(res.Error)
	}
	return res, nil
}

func Open(ctx context.Context, first, password, encoding string) (*Archive, error) {
	req := request{First: first, Password: password, Encoding: encoding}
	res, err := run(ctx, req)
	if err != nil {
		return nil, err
	}
	return &Archive{Entries: res.Entries, request: req}, nil
}

func (a *Archive) Close() error {
	a.request = request{}
	return nil
}

// Extract writes ONLY caller-provided new files in a private staging area.
// No archive name is passed to os.OpenFile.
func (a *Archive) Extract(ctx context.Context, targets map[string]string) error {
	req := a.request
	if req.First == "" {
		return errors.New("压缩包已关闭")
	}
	if len(targets) == 0 {
		return nil
	}
	for _, target := range targets {
		if !filepath.IsAbs(target) {
			return errors.New("解压路径无效")
		}
	}
	req.Targets = targets
	_, err := run(ctx, req)
	return err
}

func Create(ctx context.Context, srcDir, destPath, password string, volumeBytes int64) ([]string, error) {
	return CreateWithOptions(ctx, srcDir, destPath, password, volumeBytes, Options{})
}

func CreateWithOptions(ctx context.Context, srcDir, destPath, password string, volumeBytes int64, opts Options) ([]string, error) {
	if !filepath.IsAbs(srcDir) || !filepath.IsAbs(destPath) {
		return nil, errors.New("打包路径无效")
	}
	res, err := run(ctx, request{Options: opts, Source: srcDir, Destination: destPath, Password: password, VolumeBytes: volumeBytes})
	return res.Files, err
}

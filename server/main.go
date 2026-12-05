package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	tosapp "github.com/LuYifei2011/tos-app-kit/go"
	nasfiles "github.com/LuYifei2011/tos-app-kit/go/files"
)

const appID = "archive-manager"

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	devFlag := flag.Bool("dev", false, "development server (requires --files-root)")
	root := flag.String("files-root", "", "enable loopback development mode, pointing to a disposable test directory")
	port := flag.Uint("port", 18948, "loopback development port")
	flag.Parse()
	dev := *devFlag || *root != ""
	var listener net.Listener
	var err error
	var work string
	if dev {
		if *root == "" {
			return errors.New("pass --files-root with a test directory")
		}
		*root, err = filepath.Abs(*root)
		if err != nil {
			return err
		}
		*root, err = filepath.EvalSymlinks(*root)
		if err != nil {
			return err
		}
		if *root == "/" {
			return errors.New("development root must be a specific directory")
		}
		fi, errStat := os.Stat(*root)
		if errStat != nil || !fi.IsDir() {
			return errors.New("not a directory")
		}
		work, err = os.MkdirTemp("", appID+"-dev-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(work)
		listener, err = tosapp.ListenLoopback(fmt.Sprintf("127.0.0.1:%d", *port))
	} else {
		if err = tosapp.RequireNonRoot(); err != nil {
			return err
		}
		listener, err = tosapp.SystemdListener()
		if err != nil {
			return err
		}
		work, err = prepareWork("/usr/local/" + appID + "/data")
	}
	if err != nil {
		return err
	}
	defer listener.Close()
	files, err := nasfiles.NewHandler(nasfiles.Options{AppID: appID, MaxEntries: 50000})
	if err != nil {
		return err
	}
	defer files.Close()
	client := tosapp.NewPlatformClient()
	client.Timeout = 2 * time.Hour // Large streamed downloads. Connecting and receiving headers have independent deadlines.
	handler := &gateway{
		api: newAPI(work, dev), files: files, client: client, work: work,
		devRoot: *root, devHost: listener.Addr().String(), static: http.FileServer(http.Dir("web")),
	}
	server := tosapp.NewHTTPServer(handler)
	server.WriteTimeout = 2 * time.Hour
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("%s on %s (development=%t)", appID, listener.Addr(), dev)
	return tosapp.Serve(ctx, server, listener, tosapp.ServeOptions{})
}

func prepareWork(data string) (string, error) {
	if err := tosapp.CheckDataDirectory(data); err != nil {
		return "", err
	}
	// TOS can symlink the installation path to a data volume. Only the
	// application-specific work subdirectory may be reclaimed at startup.
	work := filepath.Join(data, "work")
	if err := os.Mkdir(work, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	st, err := os.Lstat(work)
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode().Perm() != 0700 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return "", errors.New("work must be a private directory owned by archive-manager")
	}
	entries, err := os.ReadDir(work)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "job-") {
			if err := os.RemoveAll(filepath.Join(work, e.Name())); err != nil {
				return "", err
			}
		}
	}
	return work, nil
}

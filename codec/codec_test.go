package codec

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func put(t *testing.T, name string, data []byte) {
	t.Helper()
	check(t, os.WriteFile(name, data, 0600))
}

func selected(t *testing.T, a *Archive, key, want string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "result")
	check(t, a.Extract(t.Context(), map[string]string{key: path}))
	got, err := os.ReadFile(path)
	check(t, err)
	if string(got) != want {
		t.Fatalf("%s: expected %q, got %q", key, want, got)
	}
}

func TestEncryptedByteSplits(t *testing.T) {
	src := t.TempDir()
	check(t, os.MkdirAll(filepath.Join(src, "合同", "空目录"), 0700))
	put(t, filepath.Join(src, "合同", "报价.txt"), []byte("2026: 58 元"))
	put(t, filepath.Join(src, "合同", "empty"), nil)
	put(t, filepath.Join(src, "invoice.txt"), []byte("another row"))
	const password = "pass-123"
	for _, ext := range []string{"7z", "zip"} {
		t.Run(ext, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "backup."+ext)
			paths, err := Create(t.Context(), src, out, password, 96)
			check(t, err)
			if len(paths) < 3 {
				t.Fatal(paths)
			}
			a, err := Open(t.Context(), paths[0], password, "auto")
			check(t, err)
			defer a.Close()
			if len(a.Entries) != 5 {
				t.Fatal(a.Entries)
			}
			selected(t, a, "合同/报价.txt", "2026: 58 元")
			selected(t, a, "合同/empty", "")
			if ext == "7z" {
				if _, err := Open(t.Context(), paths[0], "", "auto"); err == nil {
					t.Fatal("encrypted filenames visible")
				}
			} else {
				b, err := Open(t.Context(), paths[0], "wrong", "auto")
				check(t, err)
				defer b.Close()
				if err := b.Extract(t.Context(), map[string]string{"invoice.txt": filepath.Join(t.TempDir(), "bad")}); err == nil {
					t.Fatal("accepted wrong password")
				}
			}
			// Check encrypted volumes with the installed 7-Zip reader too.
			if bin, err := exec.LookPath("7zz"); err == nil {
				cmd := exec.Command(bin, "t", paths[0])
				cmd.Stdin = strings.NewReader(password + "\n")
				if data, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("7zz: %v: %s", err, data)
				}
			}
			check(t, os.Remove(paths[1]))
			if _, err := Open(t.Context(), paths[0], password, "auto"); err == nil {
				t.Fatal("missing middle volume accepted")
			}
		})
	}
}

func TestZIPEncodingAndUnsafeNames(t *testing.T) {
	fn := filepath.Join(t.TempDir(), "legacy.zip")
	makeZip := func(name string, mode fs.FileMode) {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		h := &zip.FileHeader{Name: name, NonUTF8: true}
		h.SetMode(mode)
		w, err := z.CreateHeader(h)
		check(t, err)
		_, err = w.Write([]byte("ABC"))
		check(t, err)
		check(t, z.Close())
		put(t, fn, b.Bytes())
	}
	makeZip("\xd6\xd0\xce\xc4.txt", 0644)
	a, err := Open(t.Context(), fn, "", "gb18030")
	check(t, err)
	selected(t, a, "中文.txt", "ABC")
	a.Close()
	b, err := Open(t.Context(), fn, "", "cp437")
	check(t, err)
	if b.Entries[0].Path == "中文.txt" {
		t.Fatal("encoding change ignored")
	}
	b.Close()
	for _, bad := range []string{"../escape", "C:\\drive", "/absolute", "a/../b", "line\nbreak"} {
		makeZip(bad, 0644)
		if _, err := Open(t.Context(), fn, "", "auto"); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	makeZip("shortcut", fs.ModeSymlink|0777)
	if _, err := Open(t.Context(), fn, "", "auto"); err == nil {
		t.Fatal("accepted link")
	}
}

func TestRejectsCorruptAESAuthenticationCode(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "file"), []byte("data"))
	fn := filepath.Join(t.TempDir(), "a.zip")
	_, err := Create(t.Context(), dir, fn, "pass", 0)
	check(t, err)
	data, err := os.ReadFile(fn)
	check(t, err)
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	check(t, err)
	f := z.File[0]
	off, err := f.DataOffset()
	check(t, err)
	// Deflate can still return the full plaintext if only the tag changed.
	data[off+int64(f.CompressedSize64)-1] ^= 1
	put(t, fn, data)
	a, err := Open(t.Context(), fn, "pass", "auto")
	check(t, err)
	defer a.Close()
	if err := a.Extract(t.Context(), map[string]string{"file": filepath.Join(t.TempDir(), "data")}); err == nil {
		t.Fatal("tampered archive was accepted")
	}
}

func TestCompressedTarChecksTrailer(t *testing.T) {
	var b bytes.Buffer
	g := gzip.NewWriter(&b)
	z := tar.NewWriter(g)
	check(t, z.WriteHeader(&tar.Header{Name: "./report.txt", Size: 3, Mode: 0600}))
	_, err := z.Write([]byte("abc"))
	check(t, err)
	check(t, z.Close())
	check(t, g.Close())
	fn := filepath.Join(t.TempDir(), "a.tgz")
	data := b.Bytes()
	put(t, fn, data)
	a, err := Open(t.Context(), fn, "", "auto")
	check(t, err)
	selected(t, a, "report.txt", "abc")
	a.Close()
	data[len(data)-8] ^= 1
	put(t, fn, data)
	if _, err := Open(t.Context(), fn, "", "auto"); err == nil {
		t.Fatal("corrupt gzip CRC was accepted")
	}
}

func TestRAR(t *testing.T) {
	a, err := Open(t.Context(), "testdata/notes.rar", "", "auto")
	check(t, err)
	defer a.Close()
	selected(t, a, "notes.txt", "From RAR\n")
}

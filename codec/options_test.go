package codec

import (
	"archive/zip"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreationOptions(t *testing.T) {
	src := t.TempDir()
	check(t, os.MkdirAll(filepath.Join(src, "交付", "空"), 0700))
	text := strings.Repeat("中文数据\n", 1024)
	put(t, filepath.Join(src, "交付", "付款.txt"), []byte(text))
	put(t, filepath.Join(src, "empty"), nil)
	put(t, filepath.Join(src, "other"), []byte("other"))
	for _, tc := range []struct{ format, level, password string }{
		{"zip", "store", ""}, {"zip", "9", ""}, {"zip", "9", "pw"}, {"7z", "store", "测试"}, {"zip", "store", "pw"}, {"7z", "independent", "pw"},
		{"tar", "", ""}, {"tar.gz", "1", ""}, {"tar.xz", "16", ""}, {"tar.zst", "best", ""},
	} {
		t.Run(tc.format+tc.level+tc.password, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out."+tc.format)
			_, err := CreateWithOptions(t.Context(), src, out, tc.password, 0, Options{Compression: tc.level, Verify: true})
			check(t, err)
			a, err := Open(t.Context(), out, tc.password, "auto")
			check(t, err)
			defer a.Close()
			selected(t, a, "交付/付款.txt", text)
			if tc.format == "zip" && tc.password == "" && tc.level == "store" {
				z, err := zip.OpenReader(out)
				check(t, err)
				defer z.Close()
				for _, f := range z.File {
					if f.Method != zip.Store {
						t.Fatal(f.Name)
					}
				}
			}
			if bin, err := exec.LookPath("7zz"); err == nil {
				cmd := exec.Command(bin, "t", out)
				cmd.Stdin = strings.NewReader(tc.password + "\n")
				if data, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("7zz: %v: %s", err, data)
				}
			}
		})
	}
}

func TestRejectUnsafeOptionsAndWrongDigest(t *testing.T) {
	src := t.TempDir()
	put(t, filepath.Join(src, "item"), []byte("data"))
	out := filepath.Join(t.TempDir(), "out.tar")
	if _, err := CreateWithOptions(t.Context(), src, out, "pw", 0, Options{}); err == nil {
		t.Fatal("silently dropped password")
	}
	_, err := Create(t.Context(), src, out, "", 0)
	check(t, err)
	_, err = scan(request{First: out, digests: map[string][32]byte{"item": sha256.Sum256([]byte("DATA"))}})
	if err == nil {
		t.Fatal("accepted modified content")
	}
}

func TestSingleStreams(t *testing.T) {
	for _, ext := range []string{"gz", "bz2", "xz", "zst"} {
		data, err := os.ReadFile("testdata/notes.txt." + ext)
		check(t, err)
		file := filepath.Join(t.TempDir(), "单文件.txt."+ext)
		put(t, file, data)
		a, err := Open(t.Context(), file, "", "auto")
		check(t, err)
		selected(t, a, "单文件.txt", "单文件解压成功\n")
		a.Close()
		put(t, file, data[:len(data)-1])
		if _, err := Open(t.Context(), file, "", "auto"); err == nil {
			t.Fatalf("accepted truncated %s", ext)
		}
	}
}

// Leading dashes, @ and wildcard characters must stay literal even though
// the native encoder accepts switches, list files and glob patterns.
func Test7ZipStaging(t *testing.T) {
	src := t.TempDir()
	for _, name := range []string{"-pwrong", "@list", "*", " .hidden", "中文.csv"} {
		put(t, filepath.Join(src, name), []byte("data"))
	}
	for _, tc := range []struct {
		ext, pass string
		options   Options
	}{
		{"7z", "中文口令", Options{Compression: "9", Dictionary: 1, Threads: 4, NonSolid: true, Verify: true}},
		{"zip", "  test !@-  ", Options{Compression: "1", Threads: 2, Verify: true}},
		{"zip", "中文口令", Options{Verify: true}},
	} {
		out := filepath.Join(t.TempDir(), "@test."+tc.ext)
		_, err := CreateWithOptions(t.Context(), src, out, tc.pass, 0, tc.options)
		check(t, err)
		a, err := Open(t.Context(), out, tc.pass, "auto")
		check(t, err)
		selected(t, a, "@list", "data")
		a.Close()
	}
}

func Test7ZipRejectsInvalidParameters(t *testing.T) {
	for _, o := range []Options{
		{Dictionary: 1024}, {Dictionary: 8, Threads: 4}, {Threads: -1}, {Compression: "9 -pbad"},
	} {
		if o.Validate("7z", "", 0) == nil {
			t.Fatal("invalid options accepted", o)
		}
	}
	if (Options{}).Validate("zip", "pw\nmore", 0) == nil {
		t.Fatal("multiline password accepted")
	}
}

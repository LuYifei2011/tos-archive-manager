package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func testArchive(t *testing.T, root, name string, members ...string) Source {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for i := 0; i < len(members); i += 2 {
		w, err := z.CreateHeader(&zip.FileHeader{Name: members[i], Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(members[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, name), buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return Source{Path: devShare + "/" + name, Encoding: "auto"}
}
func opTest(t *testing.T) (*http.Request, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return withDevRoot(httptest.NewRequest("POST", "/api/start", nil), root), root
}
func invoke(t *testing.T, r *http.Request, op string, in Input) any {
	t.Helper()
	result, err := operate(r, op, in, t.TempDir(), func(string) {})
	if err != nil {
		t.Fatalf("%s: %v", op, err)
	}
	return result
}
func approvedPlan(t *testing.T, r *http.Request, in Input) []Plan {
	t.Helper()
	result := invoke(t, r, "plan", in).([]Plan)
	for i, p := range result {
		if p.Error != "" || p.Token == "" {
			t.Fatalf("plan: %+v", p)
		}
		in.Sources[i].Stamp = p.Stamp
		in.Sources[i].Token = p.Token
	}
	return result
}
func expectContent(t *testing.T, p, want string) {
	t.Helper()
	got, err := os.ReadFile(p)
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v", p, got, err)
	}
}
func expectAbsent(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected path: %s (%v)", p, err)
	}
}

func TestSelectedWrappedDirectoriesAndFileCollisions(t *testing.T) {
	r, root := opTest(t)
	a := testArchive(t, root, "a.zip", "a/REPORT.txt", "one", "a/images", "image index")
	b := testArchive(t, root, "b.zip", "b/report.txt", "two", "b/images/photo", "image", "b/images/empty/", "", "b/other", "excluded")
	b.Items = []string{"b/report.txt", "b/images"}
	in := Input{Parent: devShare, Name: "result", Strip: true, Sources: []Source{a, b}}
	preview := approvedPlan(t, r, in)
	if preview[1].Wrapper != "b" || len(preview[1].Entries) != 3 {
		t.Fatal(preview[1])
	}
	for _, row := range preview[1].Entries {
		if !row.Conflict {
			t.Fatalf("unreported collision: %+v", row)
		}
	}
	expectAbsent(t, root+"/result")
	invoke(t, r, "extract", in)
	expectContent(t, root+"/result/REPORT.txt", "one")
	expectContent(t, root+"/result/report (2).txt", "two")
	expectContent(t, root+"/result/images", "image index")
	expectContent(t, root+"/result/images (2)/photo", "image")
	st, err := os.Stat(root + "/result/images (2)/empty")
	if err != nil || !st.IsDir() {
		t.Fatal("missing empty directory", err)
	}
	expectAbsent(t, root+"/result/other")
}

func TestChangedArchiveAndChangedPlanCannotPublishUnseenFiles(t *testing.T) {
	r, root := opTest(t)
	in := Input{Parent: devShare, Name: "result", Sources: []Source{
		testArchive(t, root, "a.zip", "a", "old"),
		testArchive(t, root, "b.zip", "b", "chosen", "hidden", "unseen"),
		testArchive(t, root, "c.zip", "c", "ok"),
	}}
	in.Sources[1].Items = []string{"b"}
	approvedPlan(t, r, in)
	st, err := os.Stat(root + "/a.zip")
	if err != nil {
		t.Fatal(err)
	}
	testArchive(t, root, "a.zip", "a", "new")
	if err := os.Chtimes(root+"/a.zip", st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	in.Sources[1].Items = nil
	result := invoke(t, r, "extract", in).([]Plan)
	if result[0].Error == "" || result[1].Error == "" || result[2].Error != "" {
		t.Fatal(result)
	}
	expectAbsent(t, root+"/result/a")
	expectAbsent(t, root+"/result/b")
	expectAbsent(t, root+"/result/hidden")
	expectContent(t, root+"/result/c", "ok")
}

func TestLateIntegrityFailureDoesNotLeavePartialSource(t *testing.T) {
	r, root := opTest(t)
	a := testArchive(t, root, "a.zip", "first", "good", "second", "broken payload")
	data, err := os.ReadFile(root + "/a.zip")
	if err != nil {
		t.Fatal(err)
	}
	data[bytes.Index(data, []byte("broken payload"))] ^= 1
	if err := os.WriteFile(root+"/a.zip", data, 0600); err != nil {
		t.Fatal(err)
	}
	b := testArchive(t, root, "b.zip", "first", "next")
	in := Input{Parent: devShare, Name: "result", Sources: []Source{a, b}}
	approvedPlan(t, r, in)
	result := invoke(t, r, "extract", in).([]Plan)
	if result[0].Error == "" || result[1].Error != "" {
		t.Fatal(result)
	}
	expectAbsent(t, root+"/result/first")
	expectAbsent(t, root+"/result/second")
	expectContent(t, root+"/result/first (2)", "next")
}

func readZIP(t *testing.T, p string) map[string]string {
	t.Helper()
	z, err := zip.OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	out := map[string]string{}
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(data)
	}
	return out
}

func TestDownloadRetainsOriginWithoutLeakingOtherFiles(t *testing.T) {
	r, root := opTest(t)
	in := Input{Sources: []Source{
		testArchive(t, root, "甲.zip", "note.txt", "alpha", "other.txt", "private"),
		testArchive(t, root, "乙.zip", "乙/note.txt", "beta"),
	}}
	for i, p := range invoke(t, r, "inspect", in).([]Catalog) {
		in.Sources[i].Items = []string{"note.txt"}
		in.Sources[i].Stamp = p.Stamp
	}
	in.Sources[1].Items = []string{"乙/note.txt"}
	a := invoke(t, r, "download", in).(Artifact)
	files := readZIP(t, a.Path)
	if len(files) != 2 || files["甲/note.txt"] != "alpha" || files["乙/note.txt"] != "beta" {
		t.Fatal(files)
	}
}

func TestCreateOrganizesMultipleSourcesAndRejectsInvalidAliases(t *testing.T) {
	r, root := opTest(t)
	if err := os.Mkdir(root+"/one", 0700); err != nil {
		t.Fatal(err)
	}
	for p, v := range map[string]string{"one/a": "a", "b": "b"} {
		if err := os.WriteFile(root+"/"+p, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	in := Input{Name: "bundle", Parent: devShare, Format: "zip", Sources: []Source{
		{Path: devShare + "/one", Alias: "work"},
		{Path: devShare + "/b"},
	}}
	for _, alias := range []string{"work/A", "../b"} {
		in.Sources[1].Alias = alias
		if _, err := operate(r, "create", in, t.TempDir(), func(string) {}); err == nil {
			t.Fatal("accepted alias", alias)
		}
		expectAbsent(t, root+"/bundle")
	}
	in.Sources[1].Alias = "work/renamed"
	invoke(t, r, "create", in)
	files := readZIP(t, root+"/bundle/bundle.zip")
	if len(files) != 2 || files["work/a"] != "a" || files["work/renamed"] != "b" {
		t.Fatal(files)
	}
}

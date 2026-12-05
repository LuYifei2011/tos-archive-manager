package main

import (
	"bytes"
	"net/http"
	"os"
	"testing"
)

func inboxTest(t *testing.T, existing bool, limit int) (*api, *http.Request, *watcher, string) {
	t.Helper()
	r, root := opTest(t)
	for _, p := range []string{"/in", "/out", "/in/subfolder"} {
		if err := os.Mkdir(root+p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	a := newAPI(t.TempDir(), true).(*api)
	m := &watcher{watchInfo: watchInfo{watchSpec: watchSpec{
		Mode: "extract", Source: devShare + "/in", Parent: devShare + "/out", Limit: limit, Interval: 10, IncludeExisting: existing,
	}}}
	return a, r, m, root
}

func scans(t *testing.T, a *api, r *http.Request, m *watcher) func() {
	t.Helper()
	i, err := newInbox(r, m.watchSpec)
	if err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := a.scanInbox(r, m, i, func(string) {}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExtractMonitorSkipsBaselineAndPublishesChangedVersionsSeparately(t *testing.T) {
	a, r, m, root := inboxTest(t, false, 3)
	testArchive(t, root, "in/notes.zip", "draft/notes.txt", "old")
	scan := scans(t, a, r, m)
	testArchive(t, root, "in/subfolder/inner.zip", "notes.txt", "ignored")
	scan()
	scan()
	if len(m.Results) != 0 {
		t.Fatal("processed initial or nested files", m.Results)
	}

	testArchive(t, root, "in/notes.zip", "draft/notes.txt", "initial")
	scan()
	testArchive(t, root, "in/notes.zip", "draft/notes.txt", "first complete")
	scan()
	if len(m.Results) != 0 {
		t.Fatal("processed unstable file", m.Results)
	}
	scan()
	first := m.Last
	scan()
	if first == "" || m.Count != 1 || m.Failed != 0 {
		t.Fatal(m.Results)
	}
	snapshot := m.Results
	testArchive(t, root, "in/notes.zip", "draft/notes.txt", "new version")
	scan()
	scan()
	if m.Count != 2 || first == m.Last || snapshot[0].Output != first {
		t.Fatal(m.Results)
	}
	expectContent(t, root+"/out/"+first+"/draft/notes.txt", "first complete")
	expectContent(t, root+"/out/"+m.Last+"/draft/notes.txt", "new version")
	if readZIP(t, root+"/in/notes.zip")["draft/notes.txt"] != "new version" {
		t.Fatal("original archive changed")
	}
}

func TestExtractMonitorContinuesAfterFailureAndRetriesCompletedVolumes(t *testing.T) {
	a, r, m, root := inboxTest(t, true, 2)
	testArchive(t, root, "src.zip", "data.txt", "joined")
	buf, err := os.ReadFile(root + "/src.zip")
	if err != nil {
		t.Fatal(err)
	}
	put := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(root+"/in/"+name, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("a.zip.001", buf[:30])
	put("a.zip.003", buf[60:])
	put("b.zip", bytes.Replace(buf, []byte("joined"), []byte("broken"), 1))
	testArchive(t, root, "in/c.zip", "c", "c")
	scan := scans(t, a, r, m)
	scan()
	scan()
	scan()
	if m.Failed != 2 || m.Count != 1 || m.Results[0].Name != "c.zip" {
		t.Fatal(m.Results)
	}
	expectContent(t, root+"/out/"+m.Last+"/c", "c")
	put("a.zip.002", buf[30:60])
	testArchive(t, root, "in/d.zip", "overquota", "skip")
	scan()
	if m.Count != 1 {
		t.Fatal("volume not yet stable")
	}
	scan()
	if m.Count != 2 || m.Failed != 2 || m.Results[0].Name != "a.zip.001" {
		t.Fatal(m.Results)
	}
	expectContent(t, root+"/out/"+m.Last+"/data.txt", "joined")
	files, err := os.ReadDir(root + "/out")
	if err != nil || len(files) != 2 {
		t.Fatalf("partial or over-quota output: %v, %v", files, err)
	}
}

func TestExtractMonitorRefusesInaccessibleAndOverlappingSources(t *testing.T) {
	a, r, m, _ := inboxTest(t, false, 3)
	for _, src := range []string{"/Volume9/private", devShare, devShare + "/out"} {
		s := m.watchSpec
		s.Source = src
		if _, err := a.startWatch(r, session(r), s); err == nil {
			t.Fatal("accepted", src)
		}
	}
}

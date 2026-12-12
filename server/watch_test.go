package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"testing"
)

func TestIgnoreTransientChangesBetweenSnapshots(t *testing.T) {
	old := tree{"report": {Size: 100}}
	mid := tree{"report": {Size: 200}}
	updated := tree{"report": {Size: 300}}
	s := stability{published: old}
	// An edit reverted before the second scan must not publish. A later edit
	// must wait for its own confirmation, including after intermediate writes.
	if s.observe(mid) || s.observe(old) || s.observe(mid) || s.observe(updated) || !s.observe(updated) {
		t.Fatal("expected only the stable new version to be ready")
	}
}

func TestRecoveryRejectsReplacedPreviousSnapshot(t *testing.T) {
	r, root := opTest(t)
	const prev = "snapshot-20261205-080000-A23BCD"
	const next = "snapshot-20261205-081000-A23BCD"
	zip := func(n, v string) (Source, string) {
		if err := os.MkdirAll(path.Join(root, n), 0700); err != nil {
			t.Fatal(err)
		}
		name := n + "/" + n + ".zip"
		s := testArchive(t, root, name, "doc/a.txt", v)
		b, e := os.ReadFile(path.Join(root, name))
		if e != nil {
			t.Fatal(e)
		}
		return s, fmt.Sprintf("%x", sha256.Sum256(b))
	}
	_, oldHash := zip(prev, "v1")
	current, newHash := zip(next, "v2")
	doc := snapshotInfo{Version: 1, Archive: next + ".zip", Previous: prev, Root: "doc", SHA256: newHash, PreviousSHA256: oldHash, Changes: changeSet{Changed: []string{"a.txt"}}}
	b, e := json.Marshal(doc)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path.Join(root, next, "manifest.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
	verify := func() (report, string) {
		t.Helper()
		a := newAPI(t.TempDir(), true).(*api)
		j := &job{jobInfo: jobInfo{Action: "verify"}, cancel: func() {}}
		a.runJob(r, j, Input{Sources: []Source{current}})
		v, ok := j.result.(report)
		if !ok || j.Error != "" || !j.Done {
			t.Fatalf("missing verification report: %+v", j.jobInfo)
		}
		return v, j.Message
	}
	v, matched := verify()
	if !v.Match || v.Recovery == nil {
		t.Fatalf("%+v", v)
	}
	zip(prev, "xx")
	in := Input{Sources: []Source{*v.Recovery}, Parent: devShare, Name: "restore"}
	if plans := invoke(t, r, "plan", in).([]Plan); plans[0].Error == "" {
		t.Fatal("wrong previous snapshot accepted")
	}
	zip(next, "yy")
	v, mismatched := verify()
	if v.Match || v.Recovery != nil {
		t.Fatalf("incorrect recovery after corruption: %+v", v)
	}
	if matched == mismatched {
		t.Fatalf("task history hides the verification outcome: %q", matched)
	}
}

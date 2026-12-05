package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"

	tosapp "github.com/LuYifei2011/tos-app-kit/go"
	nasfiles "github.com/LuYifei2011/tos-app-kit/go/files"
)

func platformTestRequest() *http.Request {
	r := httptest.NewRequest("POST", "http://example.test/v2/proxy/archive-manager/api/result", nil)
	r.Header.Set("Cookie", "TMSESSNAME=one; X-Csrf-Token=two; userName=user; unrelated=private")
	r.Header.Set("X-Csrf-Token", "two")
	return r
}

func TestResultRequiresLivePlatformSession(t *testing.T) {
	g := &gateway{files: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }),
		api: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("expired session received job data") })}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, platformTestRequest())
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}

type mockTransfer func(*http.Request) (*http.Response, error)

func (f mockTransfer) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The share exists only at the fake file service. Check both normal multipart
// assembly across a chunk boundary and a same-length corruption after transfer.
func TestPlatformPublishVerifiesBeforeRename(t *testing.T) {
	const parent = "/Volume2/项目"
	const leaf = "文件 + 1.txt"
	content := bytes.Repeat([]byte{42}, (5<<20)+5)
	stage := t.TempDir()
	if e := os.WriteFile(path.Join(stage, leaf), content, 0600); e != nil {
		t.Fatal(e)
	}
	for _, corrupt := range []bool{false, true} {
		var assembled bytes.Buffer
		var tmp string
		committed := false
		g := &gateway{client: tosapp.NewPlatformClient()}
		g.files = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := r.URL.Query().Get("path")
			switch path.Base(r.URL.Path) {
			case "list":
				tosapp.WriteJSON(w, 200, nasfiles.Directory{Entries: []nasfiles.Entry{}})
			case "stat":
				e := nasfiles.Entry{Path: p, Name: path.Base(p), Kind: "directory"}
				if e.Name == leaf {
					size := int64(assembled.Len())
					e.Kind = "file"
					e.Size = &size
				}
				tosapp.WriteJSON(w, 200, nasfiles.StatResult{Entry: &e})
			default:
				t.Fatal("unexpected query")
			}
		})
		g.client.Transport = mockTransfer(func(r *http.Request) (*http.Response, error) {
			cred, e := tosapp.ReadCredentials(r)
			if e != nil || cred.SessionHash() == "" || r.URL.Host != "127.0.0.1:8181" || strings.Contains(r.Header.Get("Cookie"), "private") {
				t.Fatal("unexpected transfer identity/destination")
			}
			data := []byte(`{"is_login":true,"code":true,"code_num":0}`)
			switch path.Base(r.URL.Path) {
			case "CreateFolder":
				var body struct {
					Path string
					Type int
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil || body.Type != 2 || path.Dir(body.Path) != parent || body.Path == parent+"/done" {
					t.Fatal("premature publish")
				}
				tmp = body.Path
			case "check":
				if !strings.HasSuffix(r.URL.Path, "/upload/check") {
					t.Fatal("unexpected transfer")
				}
				data = []byte(`{"is_login":true,"code":true,"data":{"upload":1}}`)
			case "upload":
				data = []byte(`{"is_login":true,"code":true,"data":true}`)
				offset := r.FormValue("offset")
				if r.FormValue("filename") != leaf || r.FormValue("dir") != tmp || r.FormValue("upload_operation_type") != "3" ||
					(assembled.Len() == 0 && offset != "0") || (assembled.Len() > 0 && offset != "5242880") {
					t.Fatal("bad chunk routing")
				}
				// Independent CRC32 values for 5 MiB + 5 copies of "*".
				if offset == "0" && r.FormValue("block_hash") != "c9cdd278" ||
					offset != "0" && (r.FormValue("block_hash") != "03d6492a" || r.FormValue("file_hash") != "c566fa22") {
					t.Fatal("bad checksum")
				}
				f, _, err := r.FormFile("file")
				if err != nil {
					t.Fatal(err)
				}
				io.Copy(&assembled, f)
				f.Close()
			case "fileDownload":
				if r.URL.Query().Get("paths") != tmp+"/"+leaf || !bytes.Equal(assembled.Bytes(), content) {
					t.Fatal("bad assembly")
				}
				data = assembled.Bytes()
				if corrupt {
					data[0] = 1
				}
			case "folderRename":
				var body map[string]string
				if json.NewDecoder(r.Body).Decode(&body) != nil || body["path"] != tmp || body["r_name"] != "done" {
					t.Fatal("wrong rename")
				}
				committed = true
			default:
				t.Fatalf("unexpected resource %s", r.URL.Path)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data))}, nil
		})
		r := platformTestRequest()
		r = r.WithContext(context.WithValue(r.Context(), accessKey{}, &access{gate: g, roots: []File{{Path: parent}}}))
		err := publish(r, stage, parent, "done", func(string) {})
		if corrupt && (err == nil || committed || !strings.Contains(err.Error(), tmp)) {
			t.Fatal("corrupt upload not retained for recovery", err)
		}
		if !corrupt && (err != nil || !committed) {
			t.Fatal("good transfer failed", err)
		}
	}
}

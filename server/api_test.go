package main

import (
	"context"
	"net/http/httptest"
	"testing"
)

func TestSessionCannotRetrieveOrCancelOthersJobs(t *testing.T) {
	a := newAPI(t.TempDir(), true).(*api)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.jobs["pending"] = &job{owner: "one", cancel: cancel}
	a.jobs["ready"] = &job{jobInfo: jobInfo{Done: true}, owner: "one", result: Artifact{Path: "private"}}
	for _, tc := range []struct{ route, id string }{{"result", "ready"}, {"cancel", "pending"}} {
		r := httptest.NewRequest("POST", "/api/"+tc.route, nil)
		if v, err := a.dispatch(r, "two", request{ID: tc.id}); err == nil || v != nil || ctx.Err() != nil {
			t.Fatalf("cross-session %s", tc.route)
		}
	}
	r := httptest.NewRequest("POST", "/api/cancel", nil)
	if _, err := a.dispatch(r, "one", request{ID: "pending"}); err != nil {
		t.Fatal(err)
	}
	err := a.working(ctx, func() error { t.Fatal("cancelled work started"); return nil })
	if err != context.Canceled {
		t.Fatal(err)
	}
}

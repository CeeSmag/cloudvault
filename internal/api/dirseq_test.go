package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"cloudvault/internal/storage"
)

// dirSeqOf reads dir_seq and the epoch from GET /api/fs/properties.
func dirSeqOf(t *testing.T, e *feedEnv, path string) (seq int64, epoch string) {
	t.Helper()
	rec := e.ok("GET", "/api/fs/properties?path="+path, "")
	m := jsonBody(t, rec.Body.String())
	v, ok := m["dir_seq"].(float64)
	if !ok {
		t.Fatalf("properties of %s has no dir_seq: %s", path, rec.Body.String())
	}
	return int64(v), rec.Header().Get("X-CloudVault-Epoch")
}

func dirHeaders(seq int64, epoch string) map[string]string {
	h := map[string]string{"If-Dir-Seq": strconv.FormatInt(seq, 10)}
	if epoch != "" {
		h["If-Dir-Epoch"] = epoch
	}
	return h
}

func TestDirSeq_PropertiesReportItAndTheWriteRoutesEnforceIt(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/mkdir", `{"path":"/proj/src/deep"}`)
	e.newFile("/", "note.txt", "n")

	seq, epoch := dirSeqOf(t, e, "/proj")
	if len(epoch) != 32 {
		t.Fatalf("epoch header = %q", epoch)
	}
	if fileSeq, _ := dirSeqOf(t, e, "/note.txt"); fileSeq == 0 {
		t.Fatal("a file has a dir_seq too")
	}

	// unchanged folder: the trash goes through
	e.ok("POST", "/api/fs/mkdir", `{"path":"/proj2"}`) // elsewhere
	// someone adds a file deep inside
	e.newFile("/proj/src/deep", "late.txt", "late")

	for name, call := range map[string]func() *httptest.ResponseRecorder{
		"trash": func() *httptest.ResponseRecorder {
			return e.do("POST", "/api/fs/trash", `{"path":"/proj"}`, dirHeaders(seq, epoch))
		},
		"permanent": func() *httptest.ResponseRecorder {
			return e.do("POST", "/api/fs/trash", `{"path":"/proj","permanent":true}`, dirHeaders(seq, epoch))
		},
		"delete": func() *httptest.ResponseRecorder {
			return e.do("POST", "/api/fs/delete", `{"path":"/proj"}`, dirHeaders(seq, epoch))
		},
		"rename": func() *httptest.ResponseRecorder {
			return e.do("POST", "/api/fs/rename", `{"src":"/proj","dest":"/proj-new"}`, dirHeaders(seq, epoch))
		},
		"cut": func() *httptest.ResponseRecorder {
			return e.do("POST", "/api/fs/cut", `{"src":"/proj","dest":"/proj-moved"}`, dirHeaders(seq, ""))
		},
	} {
		rec := call()
		if rec.Code != http.StatusPreconditionFailed {
			t.Fatalf("%s with a stale number: HTTP %d %s", name, rec.Code, rec.Body.String())
		}
		expectCode(t, rec, http.StatusPreconditionFailed, "dir_changed")
	}
	if !e.store.ItemExists("/proj/src/deep/late.txt") || e.store.ItemExists("/proj-new") || e.store.ItemExists("/proj-moved") {
		t.Fatal("a refused request changed something")
	}

	// read again: the same requests now pass
	seq2, epoch2 := dirSeqOf(t, e, "/proj")
	if seq2 <= seq {
		t.Fatalf("dir_seq did not move: %d -> %d", seq, seq2)
	}
	rec := e.do("POST", "/api/fs/rename", `{"src":"/proj","dest":"/proj-new"}`, dirHeaders(seq2, epoch2))
	if rec.Code != http.StatusOK {
		t.Fatalf("rename with a fresh number: HTTP %d %s", rec.Code, rec.Body.String())
	}
	seq3, epoch3 := dirSeqOf(t, e, "/proj-new")
	item := jsonBody(t, e.do("POST", "/api/fs/trash", `{"path":"/proj-new"}`, dirHeaders(seq3, epoch3)).Body.String())
	if item["success"] != true {
		t.Fatalf("trash with a fresh number: %v", item)
	}
}

func TestDirSeq_HeaderRulesAndOtherEpoch(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/mkdir", `{"path":"/a"}`)
	seq, _ := dirSeqOf(t, e, "/a")

	expectCode(t, e.do("POST", "/api/fs/trash", `{"path":"/a"}`, map[string]string{"If-Dir-Seq": "abc"}), http.StatusBadRequest, "invalid_request")
	expectCode(t, e.do("POST", "/api/fs/trash", `{"path":"/a"}`, map[string]string{"If-Dir-Seq": "-1"}), http.StatusBadRequest, "invalid_request")
	expectCode(t, e.do("POST", "/api/fs/cut", `{"paths":["/a"],"dest":"/"}`, dirHeaders(seq, "")), http.StatusBadRequest, "")
	// a number read in another epoch is not trusted
	expectCode(t, e.do("POST", "/api/fs/trash", `{"path":"/a"}`, dirHeaders(seq, "00000000000000000000000000000000")), http.StatusPreconditionFailed, "dir_changed")
	if !e.store.ItemExists("/a") {
		t.Fatal("a refused request changed something")
	}
	// no header, no check
	e.ok("POST", "/api/fs/trash", `{"path":"/a"}`)
}

func TestDirSeq_BatchOperationsCanCarryIt(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/mkdir", `{"path":"/a/b"}`)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/c"}`)
	seqA, epoch := dirSeqOf(t, e, "/a")
	seqC, _ := dirSeqOf(t, e, "/c")
	e.newFile("/a/b", "x.txt", "x") // /a changed, /c did not

	ans, _ := e.batch(fmt.Sprintf(`{"ops":[
	  {"id":"1","op":"trash","path":"/a","if_dir_seq":%d,"if_dir_epoch":%q},
	  {"id":"2","op":"trash","path":"/c","if_dir_seq":%d,"if_dir_epoch":%q},
	  {"id":"3","op":"rename","src":"/a","dest":"/a2","if_dir_seq":0}]}`, seqA, epoch, seqC, epoch), nil)
	if len(ans.Results) != 3 {
		t.Fatalf("%+v", ans)
	}
	if r := ans.Results[0]; r.OK || r.Status != 412 || r.Code != "dir_changed" {
		t.Fatalf("stale folder: %+v", r)
	}
	if r := ans.Results[1]; !r.OK {
		t.Fatalf("unchanged folder: %+v", r)
	}
	if r := ans.Results[2]; r.OK || r.Code != "dir_changed" { // 0 is a valid number: far too old
		t.Fatalf("if_dir_seq 0: %+v", r)
	}
	if !e.store.ItemExists("/a") || e.store.ItemExists("/c") {
		t.Fatal("wrong operations ran")
	}
}

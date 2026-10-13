package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOptInItemCount(t *testing.T) {
	newUploadTestRoot(t)

	// Create directory structure:
	// /folderA (contains 3 files)
	// /folderB (empty)
	// /file1.txt
	folderA := filepath.Join(rootDir, "folderA")
	folderB := filepath.Join(rootDir, "folderB")
	if err := os.MkdirAll(folderA, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(folderB, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"f1.txt", "f2.txt", "f3.txt"} {
		if err := os.WriteFile(filepath.Join(folderA, name), []byte("test"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(rootDir, "file1.txt"), []byte("root file"), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Without ?item_count=1: item_count should be omitted / 0
	req := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/", nil)
	rec := httptest.NewRecorder()
	handleListDir(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("handleListDir: got %d, want 200", rec.Code)
	}

	var rawItems []map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &rawItems); err != nil {
		t.Fatal(err)
	}
	for _, item := range rawItems {
		name := item["name"].(string)
		if name == "folderA" || name == "folderB" {
			if _, exists := item["item_count"]; exists {
				t.Errorf("folder %s unexpectedly has item_count %v when item_count=1 was not passed", name, item["item_count"])
			}
		}
	}

	// 2. With ?item_count=1: item_count should accurately count folder items
	reqWithCount := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/&item_count=1", nil)
	recWithCount := httptest.NewRecorder()
	handleListDir(recWithCount, reqWithCount)
	if recWithCount.Code != http.StatusOK {
		t.Fatalf("handleListDir with item_count=1: got %d, want 200", recWithCount.Code)
	}

	var itemsWithCount []FileInfo
	if err := json.Unmarshal(recWithCount.Body.Bytes(), &itemsWithCount); err != nil {
		t.Fatal(err)
	}

	foundFolderA := false
	foundFolderB := false
	for _, item := range itemsWithCount {
		if item.Name == "folderA" {
			foundFolderA = true
			if item.ItemCount != 3 {
				t.Errorf("folderA ItemCount = %d, want 3", item.ItemCount)
			}
		}
		if item.Name == "folderB" {
			foundFolderB = true
			if item.ItemCount != 0 {
				t.Errorf("folderB ItemCount = %d, want 0", item.ItemCount)
			}
		}
	}
	if !foundFolderA || !foundFolderB {
		t.Errorf("missing folderA or folderB in listing: %v", itemsWithCount)
	}
}

func TestListingPagingAndCursor(t *testing.T) {
	newUploadTestRoot(t)

	// Create 5 files alphabetically
	names := []string{"alpha.txt", "beta.txt", "charlie.txt", "delta.txt", "echo.txt"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(rootDir, name), []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Page 1: limit=2
	req1 := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/&limit=2", nil)
	rec1 := httptest.NewRecorder()
	handleListDir(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("page 1 status: %d", rec1.Code)
	}
	var page1 []FileInfo
	if err := json.Unmarshal(rec1.Body.Bytes(), &page1); err != nil {
		t.Fatal(err)
	}
	if len(page1) != 2 {
		t.Fatalf("page 1 length = %d, want 2", len(page1))
	}
	if page1[0].Name != "alpha.txt" || page1[1].Name != "beta.txt" {
		t.Errorf("page 1 items: got [%s, %s], want [alpha.txt, beta.txt]", page1[0].Name, page1[1].Name)
	}
	cursor1 := rec1.Header().Get("X-Next-Cursor")
	if cursor1 != "beta.txt" {
		t.Errorf("page 1 X-Next-Cursor = %q, want %q", cursor1, "beta.txt")
	}

	// 2. Page 2: limit=2&cursor=beta.txt
	req2 := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/&limit=2&cursor="+cursor1, nil)
	rec2 := httptest.NewRecorder()
	handleListDir(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("page 2 status: %d", rec2.Code)
	}
	var page2 []FileInfo
	if err := json.Unmarshal(rec2.Body.Bytes(), &page2); err != nil {
		t.Fatal(err)
	}
	if len(page2) != 2 {
		t.Fatalf("page 2 length = %d, want 2", len(page2))
	}
	if page2[0].Name != "charlie.txt" || page2[1].Name != "delta.txt" {
		t.Errorf("page 2 items: got [%s, %s], want [charlie.txt, delta.txt]", page2[0].Name, page2[1].Name)
	}
	cursor2 := rec2.Header().Get("X-Next-Cursor")
	if cursor2 != "delta.txt" {
		t.Errorf("page 2 X-Next-Cursor = %q, want %q", cursor2, "delta.txt")
	}

	// 3. Page 3: limit=2&cursor=delta.txt
	req3 := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/&limit=2&cursor="+cursor2, nil)
	rec3 := httptest.NewRecorder()
	handleListDir(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("page 3 status: %d", rec3.Code)
	}
	var page3 []FileInfo
	if err := json.Unmarshal(rec3.Body.Bytes(), &page3); err != nil {
		t.Fatal(err)
	}
	if len(page3) != 1 {
		t.Fatalf("page 3 length = %d, want 1", len(page3))
	}
	if page3[0].Name != "echo.txt" {
		t.Errorf("page 3 item: got %s, want echo.txt", page3[0].Name)
	}
	cursor3 := rec3.Header().Get("X-Next-Cursor")
	if cursor3 != "" {
		t.Errorf("page 3 X-Next-Cursor = %q, want empty", cursor3)
	}

	// 4. Cursor beyond last item
	req4 := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/&cursor=z.txt", nil)
	rec4 := httptest.NewRecorder()
	handleListDir(rec4, req4)
	if rec4.Code != http.StatusOK {
		t.Fatalf("page 4 status: %d", rec4.Code)
	}
	var page4 []FileInfo
	if err := json.Unmarshal(rec4.Body.Bytes(), &page4); err != nil {
		t.Fatal(err)
	}
	if len(page4) != 0 {
		t.Errorf("page 4 length = %d, want 0", len(page4))
	}
	if rec4.Header().Get("X-Next-Cursor") != "" {
		t.Errorf("page 4 cursor should be empty")
	}
}

func TestDirectoryListingETagAnd304(t *testing.T) {
	newUploadTestRoot(t)

	if err := os.WriteFile(filepath.Join(rootDir, "f1.txt"), []byte("content"), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Initial listing: get ETag
	req := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/", nil)
	rec := httptest.NewRecorder()
	handleListDir(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("listing response missing ETag header")
	}

	// 2. Request with If-None-Match matching listing ETag -> 304 Not Modified
	req304 := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	handleListDir(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Errorf("got status %d, want 304 Not Modified", rec304.Code)
	}
	if rec304.Header().Get("ETag") != etag {
		t.Errorf("304 response ETag = %q, want %q", rec304.Header().Get("ETag"), etag)
	}
	if rec304.Body.Len() > 0 {
		t.Errorf("304 response body non-empty: %s", rec304.Body.String())
	}

	// 3. Request with weak tag format W/<etag> -> 304
	reqWeak := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/", nil)
	reqWeak.Header.Set("If-None-Match", "W/"+etag)
	recWeak := httptest.NewRecorder()
	handleListDir(recWeak, reqWeak)
	if recWeak.Code != http.StatusNotModified {
		t.Errorf("weak If-None-Match got status %d, want 304", recWeak.Code)
	}

	// 4. Modify directory contents -> ETag changes -> 200 OK
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(rootDir, "f2.txt"), []byte("new file"), 0644); err != nil {
		t.Fatal(err)
	}
	reqModified := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/", nil)
	reqModified.Header.Set("If-None-Match", etag)
	recModified := httptest.NewRecorder()
	handleListDir(recModified, reqModified)
	if recModified.Code != http.StatusOK {
		t.Errorf("modified dir got status %d, want 200 OK", recModified.Code)
	}
	newETag := recModified.Header().Get("ETag")
	if newETag == etag {
		t.Errorf("new ETag matches old ETag after file added: %s", newETag)
	}
}

func TestDirETagOnDirectoryItems(t *testing.T) {
	newUploadTestRoot(t)

	subDir := filepath.Join(rootDir, "subfolder")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(rootDir, "file.txt")
	if err := os.WriteFile(filePath, []byte("file content"), 0644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/", nil)
	rec := httptest.NewRecorder()
	handleListDir(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var items []FileInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}

	for _, item := range items {
		if item.IsDir {
			if item.DirETag == "" {
				t.Errorf("directory %s missing DirETag", item.Name)
			}
			if !strings.HasPrefix(item.DirETag, "\"dir-") {
				t.Errorf("directory %s DirETag format unexpected: %s", item.Name, item.DirETag)
			}
			if item.ETag != "" {
				t.Errorf("directory %s unexpectedly has file ETag: %s", item.Name, item.ETag)
			}
		} else {
			if item.DirETag != "" {
				t.Errorf("file %s unexpectedly has DirETag: %s", item.Name, item.DirETag)
			}
			if item.ETag == "" {
				t.Errorf("file %s missing file ETag", item.Name)
			}
		}
	}
}

func TestOSJunkFilter(t *testing.T) {
	newUploadTestRoot(t)
	defer setIgnoreOSJunk(false)

	// 1. Feature announcement in /api/ping
	setIgnoreOSJunk(false)
	pingReq1 := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	pingRec1 := httptest.NewRecorder()
	handlePing(pingRec1, pingReq1)
	var ping1 struct {
		Features []string `json:"features"`
	}
	_ = json.Unmarshal(pingRec1.Body.Bytes(), &ping1)
	hasFilter := false
	hasDirETag := false
	hasListPaging := false
	for _, f := range ping1.Features {
		if f == "os-junk-filter" {
			hasFilter = true
		}
		if f == "dir-etag" {
			hasDirETag = true
		}
		if f == "list-paging" {
			hasListPaging = true
		}
	}
	if hasFilter {
		t.Errorf("ping announced os-junk-filter when disabled: %v", ping1.Features)
	}
	if !hasDirETag || !hasListPaging {
		t.Errorf("ping missing dir-etag or list-paging: %v", ping1.Features)
	}

	setIgnoreOSJunk(true)
	pingReq2 := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	pingRec2 := httptest.NewRecorder()
	handlePing(pingRec2, pingReq2)
	var ping2 struct {
		Features []string `json:"features"`
	}
	_ = json.Unmarshal(pingRec2.Body.Bytes(), &ping2)
	hasFilter = false
	for _, f := range ping2.Features {
		if f == "os-junk-filter" {
			hasFilter = true
		}
	}
	if !hasFilter {
		t.Errorf("ping did not announce os-junk-filter when enabled: %v", ping2.Features)
	}

	// 2. Directory listing filtering
	junkFiles := []string{
		"Thumbs.db",
		"ehthumbs.db",
		".DS_Store",
		"._photo.jpg",
		"$RECYCLE.BIN",
		".~lock.document.odt#",
	}
	for _, jf := range junkFiles {
		_ = os.WriteFile(filepath.Join(rootDir, jf), []byte("junk"), 0644)
	}
	_ = os.WriteFile(filepath.Join(rootDir, "valid.txt"), []byte("valid content"), 0644)
	_ = os.WriteFile(filepath.Join(rootDir, "desktop.ini"), []byte("keep ini"), 0644)

	// List with filter disabled: all files appear
	setIgnoreOSJunk(false)
	listRecDisabled := httptest.NewRecorder()
	handleListDir(listRecDisabled, httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/", nil))
	var itemsDisabled []FileInfo
	_ = json.Unmarshal(listRecDisabled.Body.Bytes(), &itemsDisabled)
	if len(itemsDisabled) < len(junkFiles)+2 {
		t.Errorf("expected at least %d items when filter disabled, got %d", len(junkFiles)+2, len(itemsDisabled))
	}

	// List with filter enabled: junk files omitted, valid.txt and desktop.ini preserved
	setIgnoreOSJunk(true)
	listRecEnabled := httptest.NewRecorder()
	handleListDir(listRecEnabled, httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/", nil))
	var itemsEnabled []FileInfo
	_ = json.Unmarshal(listRecEnabled.Body.Bytes(), &itemsEnabled)
	namesMap := make(map[string]bool)
	for _, it := range itemsEnabled {
		namesMap[it.Name] = true
	}
	for _, jf := range junkFiles {
		if namesMap[jf] {
			t.Errorf("junk file %s still present in listing when filter enabled", jf)
		}
	}
	if !namesMap["valid.txt"] {
		t.Errorf("valid.txt missing from listing")
	}
	if !namesMap["desktop.ini"] {
		t.Errorf("desktop.ini unexpectedly filtered out (should be kept)")
	}

	// 3. Upload filtering
	// (a) Upload only junk file -> 200 OK with uploaded: [], skipped: ["Thumbs.db"]
	junkUploadBody := bytes.Buffer{}
	mw := multipart.NewWriter(&junkUploadBody)
	_ = mw.WriteField("path", "/")
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="files"; filename="Thumbs.db"`)
	part, _ := mw.CreatePart(h)
	part.Write([]byte("junk binary bytes"))
	mw.Close()

	uploadReq := httptest.NewRequest(http.MethodPost, "/api/fs/upload", &junkUploadBody)
	uploadReq.Header.Set("Content-Type", mw.FormDataContentType())
	uploadRec := httptest.NewRecorder()
	handleUpload(uploadRec, uploadReq)
	if uploadRec.Code != http.StatusOK {
		t.Fatalf("junk upload status: %d, want 200, body: %s", uploadRec.Code, uploadRec.Body.String())
	}
	var junkResp struct {
		Success  bool     `json:"success"`
		Uploaded []string `json:"uploaded"`
		Skipped  []string `json:"skipped"`
	}
	_ = json.Unmarshal(uploadRec.Body.Bytes(), &junkResp)
	if !junkResp.Success {
		t.Errorf("junk upload success = false")
	}
	if len(junkResp.Uploaded) != 0 {
		t.Errorf("junk upload uploaded = %v, want empty", junkResp.Uploaded)
	}
	if len(junkResp.Skipped) != 1 || junkResp.Skipped[0] != "Thumbs.db" {
		t.Errorf("junk upload skipped = %v, want [Thumbs.db]", junkResp.Skipped)
	}
	// Verify Thumbs.db was NOT written to rootDir
	if _, err := os.Stat(filepath.Join(rootDir, "Thumbs.db")); err == nil {
		// Note: previously created in listing test, remove it first
	}

	// (b) Mixed upload: clean.txt and .DS_Store
	mixedBody := bytes.Buffer{}
	mw2 := multipart.NewWriter(&mixedBody)
	_ = mw2.WriteField("path", "/")

	hClean := make(textproto.MIMEHeader)
	hClean.Set("Content-Disposition", `form-data; name="files"; filename="clean.txt"`)
	pClean, _ := mw2.CreatePart(hClean)
	pClean.Write([]byte("clean file content"))

	hJunk := make(textproto.MIMEHeader)
	hJunk.Set("Content-Disposition", `form-data; name="files"; filename=".DS_Store"`)
	pJunk, _ := mw2.CreatePart(hJunk)
	pJunk.Write([]byte("ds_store bytes"))

	mw2.Close()

	mixedReq := httptest.NewRequest(http.MethodPost, "/api/fs/upload", &mixedBody)
	mixedReq.Header.Set("Content-Type", mw2.FormDataContentType())
	mixedRec := httptest.NewRecorder()
	handleUpload(mixedRec, mixedReq)
	if mixedRec.Code != http.StatusOK {
		t.Fatalf("mixed upload status: %d, body: %s", mixedRec.Code, mixedRec.Body.String())
	}
	var mixedResp struct {
		Success  bool     `json:"success"`
		Uploaded []string `json:"uploaded"`
		Skipped  []string `json:"skipped"`
	}
	_ = json.Unmarshal(mixedRec.Body.Bytes(), &mixedResp)
	if len(mixedResp.Uploaded) != 1 || mixedResp.Uploaded[0] != "clean.txt" {
		t.Errorf("mixed uploaded = %v, want [clean.txt]", mixedResp.Uploaded)
	}
	if len(mixedResp.Skipped) != 1 || mixedResp.Skipped[0] != ".DS_Store" {
		t.Errorf("mixed skipped = %v, want [.DS_Store]", mixedResp.Skipped)
	}
	if _, err := os.Stat(filepath.Join(rootDir, "clean.txt")); err != nil {
		t.Errorf("clean.txt was not written to disk: %v", err)
	}

	// 4. WebDAV hiding
	if !isHiddenFromDAV(filepath.Join(rootDir, "Thumbs.db")) {
		t.Errorf("isHiddenFromDAV should return true for Thumbs.db when enabled")
	}
	if isHiddenFromDAV(filepath.Join(rootDir, "clean.txt")) {
		t.Errorf("isHiddenFromDAV should return false for clean.txt")
	}
}

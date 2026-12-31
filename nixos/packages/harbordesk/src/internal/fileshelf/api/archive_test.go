package api

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func createTestZip(t *testing.T, dst string, entries []struct {
	name string
	body string
	dir  bool
}) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
		if e.dir {
			hdr.SetMode(os.ModeDir | 0o755)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if !e.dir && e.body != "" {
			if _, err := w.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func createTestTarGz(t *testing.T, dst string, entries []struct {
	name string
	body string
	dir  bool
}) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:    e.name,
			ModTime: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
		}
		if e.dir {
			hdr.Typeflag = tar.TypeDir
			hdr.Mode = 0o755
		} else {
			hdr.Typeflag = tar.TypeReg
			hdr.Mode = 0o644
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if !e.dir && e.body != "" {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveListEndpoints(t *testing.T) {
	s := fileTestServer(t)
	u, err := s.DB.CreateUser("alice", "hash", "admin")
	if err != nil {
		t.Fatal(err)
	}
	mountDir := t.TempDir()
	m, err := s.DB.CreateMount("data", "data", mountDir, false)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.Auth.IssueToken(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	router := s.Router()

	// Unauthenticated must be 401.
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/files/archive/list?mountId="+itoa64(m.ID)+"&path=sample.zip", nil)
	unauthW := httptest.NewRecorder()
	router.ServeHTTP(unauthW, unauthReq)
	if unauthW.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated got %d, want 401", unauthW.Code)
	}

	// Build test archives.
	createTestZip(t, filepath.Join(mountDir, "sample.zip"), []struct {
		name string
		body string
		dir  bool
	}{
		{name: "docs/", dir: true},
		{name: "docs/readme.txt", body: "hello"},
		{name: "../evil.sh", body: "bad"},
		{name: "/abs/secret.txt", body: "nope"},
	})
	createTestTarGz(t, filepath.Join(mountDir, "backup.tar.gz"), []struct {
		name string
		body string
		dir  bool
	}{
		{name: "etc/", dir: true},
		{name: "etc/hosts", body: "127.0.0.1 localhost\n"},
		{name: "a/../../escape", body: "x"},
	})
	bigEntries := make([]struct {
		name string
		body string
		dir  bool
	}, 505)
	for i := range bigEntries {
		bigEntries[i] = struct {
			name string
			body string
			dir  bool
		}{name: fmt.Sprintf("f%04d.txt", i), body: "a"}
	}
	createTestZip(t, filepath.Join(mountDir, "many.zip"), bigEntries)
	if err := os.WriteFile(filepath.Join(mountDir, "notes.7z"), []byte("7z"), 0o644); err != nil {
		t.Fatal(err)
	}

	call := func(query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/files/archive/list?"+query, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}

	// .zip with traversal & absolute path flags
	w := call("mountId=" + itoa64(m.ID) + "&path=sample.zip")
	if w.Code != http.StatusOK {
		t.Fatalf("sample.zip got %d: %s", w.Code, w.Body.String())
	}
	var zipResp archiveListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &zipResp); err != nil {
		t.Fatal(err)
	}
	if zipResp.Format != "zip" || zipResp.Name != "sample.zip" || zipResp.TotalEntries != 4 || zipResp.Truncated {
		t.Fatalf("unexpected zipResp: %+v", zipResp)
	}
	if zipResp.Entries[2].UnsafePath != true || zipResp.Entries[3].UnsafePath != true {
		t.Fatalf("expected unsafePath flags on traversal/absolute entries: %+v", zipResp.Entries)
	}
	if zipResp.Entries[3].Name != "abs/secret.txt" {
		t.Fatalf("expected leading slash stripped, got %q", zipResp.Entries[3].Name)
	}
	if zipResp.TotalSize != int64(len("hello")+len("bad")+len("nope")) {
		t.Fatalf("unexpected totalSize: %d", zipResp.TotalSize)
	}

	// .tar.gz using `mount` query alias
	w = call("mount=" + itoa64(m.ID) + "&path=backup.tar.gz")
	if w.Code != http.StatusOK {
		t.Fatalf("backup.tar.gz got %d: %s", w.Code, w.Body.String())
	}
	var tgzResp archiveListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &tgzResp); err != nil {
		t.Fatal(err)
	}
	if tgzResp.Format != "tar.gz" || tgzResp.TotalEntries != 3 || !tgzResp.Entries[2].UnsafePath {
		t.Fatalf("unexpected tgzResp: %+v", tgzResp)
	}

	// Truncation at 500 entries
	w = call("mountId=" + itoa64(m.ID) + "&path=many.zip")
	if w.Code != http.StatusOK {
		t.Fatalf("many.zip got %d: %s", w.Code, w.Body.String())
	}
	var manyResp archiveListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &manyResp); err != nil {
		t.Fatal(err)
	}
	if !manyResp.Truncated || len(manyResp.Entries) != maxArchiveListEntries || manyResp.TotalEntries != 505 {
		t.Fatalf("unexpected truncation response: truncated=%v len=%d total=%d", manyResp.Truncated, len(manyResp.Entries), manyResp.TotalEntries)
	}

	// Unsupported extension -> 400
	w = call("mountId=" + itoa64(m.ID) + "&path=notes.7z")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unsupported ext got %d, want 400 (%s)", w.Code, w.Body.String())
	}
}

func appendRarVint(dst []byte, v uint64) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if v == 0 {
			return dst
		}
	}
}

func encodeMSDOSTime(tm time.Time) uint32 {
	tm = tm.UTC()
	return uint32(tm.Second()/2) |
		(uint32(tm.Minute()) << 5) |
		(uint32(tm.Hour()) << 11) |
		(uint32(tm.Day()) << 16) |
		(uint32(tm.Month()) << 21) |
		(uint32(tm.Year()-1980) << 25)
}

func encodeRar4UnicodeTest(name string) []byte {
	runes := utf16.Encode([]rune(name))
	std := make([]byte, len(runes))
	for i, r := range runes {
		if r < 128 {
			std[i] = byte(r)
		} else {
			std[i] = '_'
		}
	}
	var enc []byte
	enc = append(enc, 0x00) // highByte
	var flagByte byte
	var flagPos int
	flagBits := 0
	var emit = func(code byte, payload ...byte) {
		if flagBits == 0 {
			flagPos = len(enc)
			enc = append(enc, 0)
			flagByte = 0
		}
		shift := uint(6 - flagBits)
		flagByte |= (code & 0x03) << shift
		enc[flagPos] = flagByte
		enc = append(enc, payload...)
		flagBits += 2
		if flagBits == 8 {
			flagBits = 0
		}
	}
	for _, r := range runes {
		if r < 128 {
			emit(0, byte(r))
		} else {
			emit(2, byte(r&0xff), byte(r>>8))
		}
	}
	out := make([]byte, 0, len(std)+1+len(enc))
	out = append(out, std...)
	out = append(out, 0)
	out = append(out, enc...)
	return out
}

type testRarEntry struct {
	name      string
	rawBytes  []byte
	unicode   bool
	body      []byte
	dir       bool
	modTime   time.Time
	fileTime  bool // for RAR5: emit Windows FILETIME in extra area instead of mtime field
}

func buildTestRar4(encryptedHeaders bool, entries []testRarEntry) []byte {
	var buf bytes.Buffer
	buf.Write(rar4Signature)

	// Main archive header (0x73, size 13)
	var mainFlags uint16
	if encryptedHeaders {
		mainFlags |= rar4FlagPassword
	}
	mainHdr := make([]byte, 13)
	mainHdr[2] = rar4HeadArchive
	binary.LittleEndian.PutUint16(mainHdr[3:5], mainFlags)
	binary.LittleEndian.PutUint16(mainHdr[5:7], uint16(len(mainHdr)))
	buf.Write(mainHdr)

	for _, e := range entries {
		nameBytes := e.rawBytes
		flags := uint16(rar4FlagLongBlock)
		if e.dir {
			flags |= rar4FlagDirMask
		}
		if e.unicode {
			flags |= rar4FlagUnicode
			nameBytes = encodeRar4UnicodeTest(e.name)
		} else if len(nameBytes) == 0 {
			nameBytes = []byte(e.name)
		}
		hdrSize := 32 + len(nameBytes)
		hdr := make([]byte, hdrSize)
		hdr[2] = rar4HeadFile
		binary.LittleEndian.PutUint16(hdr[3:5], flags)
		binary.LittleEndian.PutUint16(hdr[5:7], uint16(hdrSize))
		binary.LittleEndian.PutUint32(hdr[7:11], uint32(len(e.body)))
		binary.LittleEndian.PutUint32(hdr[11:15], uint32(len(e.body)))
		hdr[15] = 2 // Win32
		if !e.modTime.IsZero() {
			binary.LittleEndian.PutUint32(hdr[20:24], encodeMSDOSTime(e.modTime))
		}
		binary.LittleEndian.PutUint16(hdr[26:28], uint16(len(nameBytes)))
		if e.dir {
			binary.LittleEndian.PutUint32(hdr[28:32], 0x10)
		}
		copy(hdr[32:], nameBytes)
		buf.Write(hdr)
		buf.Write(e.body)
	}

	// End of archive header (0x7b, size 7)
	endHdr := make([]byte, 7)
	endHdr[2] = rar4HeadEnd
	binary.LittleEndian.PutUint16(endHdr[5:7], 7)
	buf.Write(endHdr)
	return buf.Bytes()
}

func buildTestRar5(encryptedHeaders bool, entries []testRarEntry) []byte {
	var buf bytes.Buffer
	buf.Write(rar5Signature)

	writeBlock := func(body []byte, data []byte) {
		var crc [4]byte
		buf.Write(crc[:])
		buf.Write(appendRarVint(nil, uint64(len(body))))
		buf.Write(body)
		buf.Write(data)
	}

	if encryptedHeaders {
		var body []byte
		body = appendRarVint(body, rar5HeadEncrypt)
		body = appendRarVint(body, 0)
		writeBlock(body, nil)
		return buf.Bytes()
	}

	// Main archive header (type 1)
	var mainBody []byte
	mainBody = appendRarVint(mainBody, 1)
	mainBody = appendRarVint(mainBody, 0)
	mainBody = appendRarVint(mainBody, 0) // archive flags
	writeBlock(mainBody, nil)

	for _, e := range entries {
		var extraArea []byte
		var hdrFlags uint64
		if len(e.body) > 0 {
			hdrFlags |= 0x0002 // data present
		}
		var fileFlags uint64
		if e.dir {
			fileFlags |= 0x0001
		}
		if !e.modTime.IsZero() && e.fileTime {
			hdrFlags |= 0x0001 // extra area present
			var rec []byte
			rec = appendRarVint(rec, 0x03) // Time extra record
			rec = appendRarVint(rec, 0x0002) // mtime in Windows FILETIME
			const epochDiff = uint64(116444736000000000)
			ft := epochDiff + uint64(e.modTime.UTC().Unix())*10000000
			var ftBuf [8]byte
			binary.LittleEndian.PutUint64(ftBuf[:], ft)
			rec = append(rec, ftBuf[:]...)
			extraArea = appendRarVint(extraArea, uint64(len(rec)))
			extraArea = append(extraArea, rec...)
		} else if !e.modTime.IsZero() {
			fileFlags |= 0x0002 // Unix mtime
		}

		var body []byte
		body = appendRarVint(body, rar5HeadFile)
		body = appendRarVint(body, hdrFlags)
		if hdrFlags&0x0001 != 0 {
			body = appendRarVint(body, uint64(len(extraArea)))
		}
		if hdrFlags&0x0002 != 0 {
			body = appendRarVint(body, uint64(len(e.body)))
		}
		body = appendRarVint(body, fileFlags)
		body = appendRarVint(body, uint64(len(e.body)))
		body = appendRarVint(body, 0) // attributes
		if fileFlags&0x0002 != 0 {
			var mt [4]byte
			binary.LittleEndian.PutUint32(mt[:], uint32(e.modTime.UTC().Unix()))
			body = append(body, mt[:]...)
		}
		body = appendRarVint(body, 0) // compression info
		body = appendRarVint(body, 0) // host OS
		nameBytes := []byte(e.name)
		body = appendRarVint(body, uint64(len(nameBytes)))
		body = append(body, nameBytes...)
		body = append(body, extraArea...)
		writeBlock(body, e.body)
	}

	// End of archive (type 5)
	var endBody []byte
	endBody = appendRarVint(endBody, rar5HeadEnd)
	endBody = appendRarVint(endBody, 0)
	endBody = appendRarVint(endBody, 0)
	writeBlock(endBody, nil)
	return buf.Bytes()
}

func TestArchiveListRAR4AndRAR5(t *testing.T) {
	s := fileTestServer(t)
	u, err := s.DB.CreateUser("alice", "hash", "admin")
	if err != nil {
		t.Fatal(err)
	}
	mountDir := t.TempDir()
	m, err := s.DB.CreateMount("data", "data", mountDir, false)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.Auth.IssueToken(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	router := s.Router()

	gbkName, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(`旧目录\中文.txt`))
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 10, 14, 15, 0, 16, 0, time.UTC)

	rar4Bytes := buildTestRar4(false, []testRarEntry{
		{name: `笔记`, unicode: true, dir: true, modTime: ts},
		{name: `笔记\第一章.txt`, unicode: true, body: []byte("hello rar4"), modTime: ts},
		{rawBytes: gbkName, body: []byte("gbk")},
		{name: `..\evil.sh`, body: []byte("bad")},
	})
	if err := os.WriteFile(filepath.Join(mountDir, "03.笔记.rar"), rar4Bytes, 0o644); err != nil {
		t.Fatal(err)
	}

	rar5Bytes := buildTestRar5(false, []testRarEntry{
		{name: "03.笔记/", dir: true, modTime: ts, fileTime: true},
		{name: "03.笔记/说明.md", body: []byte("# RAR5 中文内容"), modTime: ts, fileTime: true},
		{name: "/abs/secret.txt", body: []byte("1234"), modTime: ts},
	})
	if err := os.WriteFile(filepath.Join(mountDir, "rar5.rar"), rar5Bytes, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(mountDir, "enc4.rar"), buildTestRar4(true, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mountDir, "enc5.rar"), buildTestRar5(true, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mountDir, "corrupt.rar"), []byte("not-a-rar"), 0o644); err != nil {
		t.Fatal(err)
	}

	call := func(rel string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/files/archive/list?mountId="+itoa64(m.ID)+"&path="+rel, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}

	// 1. RAR4 local file with Unicode + GB18030 + traversal flag
	w := call("03.%E7%AC%94%E8%AE%B0.rar")
	if w.Code != http.StatusOK {
		t.Fatalf("rar4 got %d: %s", w.Code, w.Body.String())
	}
	var resp4 archiveListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp4); err != nil {
		t.Fatal(err)
	}
	if resp4.Format != "rar" || resp4.TotalEntries != 4 || resp4.Truncated {
		t.Fatalf("unexpected rar4 resp: %+v", resp4)
	}
	if !resp4.Entries[0].IsDir || resp4.Entries[0].Name != "笔记" {
		t.Fatalf("unexpected rar4 dir entry: %+v", resp4.Entries[0])
	}
	if resp4.Entries[1].Name != "笔记/第一章.txt" || resp4.Entries[1].Size != 10 || resp4.Entries[1].ModTime != "2026-10-14T15:00:16Z" {
		t.Fatalf("unexpected rar4 unicode entry: %+v", resp4.Entries[1])
	}
	if resp4.Entries[2].Name != "旧目录/中文.txt" || resp4.Entries[2].Size != 3 {
		t.Fatalf("unexpected rar4 gbk entry: %+v", resp4.Entries[2])
	}
	if !resp4.Entries[3].UnsafePath {
		t.Fatalf("expected unsafePath on traversal entry: %+v", resp4.Entries[3])
	}

	// 2. RAR5 local file with Windows FILETIME extra record + Unix mtime + abs path flag
	w = call("rar5.rar")
	if w.Code != http.StatusOK {
		t.Fatalf("rar5 got %d: %s", w.Code, w.Body.String())
	}
	var resp5 archiveListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp5); err != nil {
		t.Fatal(err)
	}
	if resp5.Format != "rar" || resp5.TotalEntries != 3 || resp5.Truncated {
		t.Fatalf("unexpected rar5 resp: %+v", resp5)
	}
	if !resp5.Entries[0].IsDir || resp5.Entries[1].Name != "03.笔记/说明.md" || resp5.Entries[1].ModTime != "2026-10-14T15:00:16Z" {
		t.Fatalf("unexpected rar5 entries: %+v", resp5.Entries)
	}
	if !resp5.Entries[2].UnsafePath || resp5.Entries[2].Name != "abs/secret.txt" {
		t.Fatalf("unexpected rar5 unsafe entry: %+v", resp5.Entries[2])
	}

	// 3. Non-seekable stream parsing (simulating 115 HTTP proxy stream)
	streamEntries, streamTotal, _, _, err := listRarEntries(bytes.NewBuffer(rar5Bytes))
	if err != nil || streamTotal != 3 || len(streamEntries) != 3 {
		t.Fatalf("non-seekable rar5 failed: total=%d len=%d err=%v", streamTotal, len(streamEntries), err)
	}
	stream4Entries, stream4Total, _, _, err := listRarEntries(bytes.NewBuffer(rar4Bytes))
	if err != nil || stream4Total != 4 || len(stream4Entries) != 4 {
		t.Fatalf("non-seekable rar4 failed: total=%d len=%d err=%v", stream4Total, len(stream4Entries), err)
	}

	// 4. Encrypted RAR4 & RAR5 headers return clear 422 message
	for _, encFile := range []string{"enc4.rar", "enc5.rar"} {
		ew := call(encFile)
		if ew.Code != http.StatusUnprocessableEntity || !strings.Contains(ew.Body.String(), "已加密文件名") {
			t.Fatalf("%s expected 422 encrypted-header message, got %d: %s", encFile, ew.Code, ew.Body.String())
		}
	}

	// 5. Corrupt .rar returns 422 cleanly
	cw := call("corrupt.rar")
	if cw.Code != http.StatusUnprocessableEntity {
		t.Fatalf("corrupt.rar expected 422, got %d: %s", cw.Code, cw.Body.String())
	}
}

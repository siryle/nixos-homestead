package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	xunicode "golang.org/x/text/encoding/unicode"
)

func TestDecodeAndEncodeTextBytes(t *testing.T) {
	t.Run("utf8 plain", func(t *testing.T) {
		in := "中国音乐大全·古琴卷\r\nTrack 01"
		got, id, label, err := decodeTextBytes([]byte(in), "auto")
		if err != nil || got != in || id != EncodingUTF8 || label != "UTF-8" {
			t.Fatalf("got (%q, %q, %q, %v)", got, id, label, err)
		}
	})

	t.Run("utf8 bom stripped", func(t *testing.T) {
		in := "你好世界"
		raw := append([]byte{0xEF, 0xBB, 0xBF}, []byte(in)...)
		got, id, label, err := decodeTextBytes(raw, "auto")
		if err != nil || got != in || id != EncodingUTF8BOM || label != "UTF-8 BOM" {
			t.Fatalf("got (%q, %q, %q, %v)", got, id, label, err)
		}
		enc, err := encodeTextBytes(in, EncodingUTF8BOM)
		if err != nil || !bytes.Equal(enc, raw) {
			t.Fatalf("roundtrip utf8-bom failed: %v", err)
		}
	})

	t.Run("gbk / gb18030 chinese album info", func(t *testing.T) {
		sample := "专辑名称: 中国音乐大全·古琴卷\r\n英文名称: An Anthology of Chinese Traditional and Folk Music\r\n艺术家: V.A.\r\n发行时间: 1994年\r\n01. 流水\r\n02. 广陵散\r\n"
		raw, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(sample))
		if err != nil {
			t.Fatalf("encode gbk: %v", err)
		}
		got, id, label, err := decodeTextBytes(raw, "auto")
		if err != nil {
			t.Fatalf("decode gbk: %v", err)
		}
		if got != sample {
			t.Fatalf("mismatch:\ngot:  %q\nwant: %q", got, sample)
		}
		if id != EncodingGB18030 || label != "GB18030" {
			t.Fatalf("expected gb18030/GB18030, got %q/%q", id, label)
		}
		reenc, err := encodeTextBytes(got, id)
		if err != nil || !bytes.Equal(reenc, raw) {
			t.Fatalf("roundtrip gb18030 mismatch: err=%v", err)
		}
	})

	t.Run("big5 traditional chinese", func(t *testing.T) {
		sample := "繁體中文測試：古琴名曲欣賞與音樂介紹，收錄多首經典作品。"
		raw, err := traditionalchinese.Big5.NewEncoder().Bytes([]byte(sample))
		if err != nil {
			t.Fatalf("encode big5: %v", err)
		}
		got, id, _, err := decodeTextBytes(raw, EncodingBig5)
		if err != nil || got != sample || id != EncodingBig5 {
			t.Fatalf("forced big5 failed: (%q, %q, %v)", got, id, err)
		}
	})

	t.Run("shift_jis japanese", func(t *testing.T) {
		sample := "日本語テスト：こんにちは、クラシック音楽の解説です。\r\n"
		raw, err := japanese.ShiftJIS.NewEncoder().Bytes([]byte(sample))
		if err != nil {
			t.Fatalf("encode sjis: %v", err)
		}
		got, id, _, err := decodeTextBytes(raw, "auto")
		if err != nil || got != sample || id != EncodingShiftJIS {
			t.Fatalf("auto shift_jis failed: (%q, %q, %v)", got, id, err)
		}
	})

	t.Run("utf16le with bom and roundtrip", func(t *testing.T) {
		sample := "UTF-16LE 中文内容\r\n第二行"
		body, err := xunicode.UTF16(xunicode.LittleEndian, xunicode.IgnoreBOM).NewEncoder().Bytes([]byte(sample))
		if err != nil {
			t.Fatalf("encode utf16le: %v", err)
		}
		raw := append([]byte{0xFF, 0xFE}, body...)
		got, id, _, err := decodeTextBytes(raw, "auto")
		if err != nil || got != sample || id != EncodingUTF16LE {
			t.Fatalf("auto utf16le failed: (%q, %q, %v)", got, id, err)
		}
		reenc, err := encodeTextBytes(got, id)
		if err != nil || !bytes.Equal(reenc, raw) {
			t.Fatalf("roundtrip utf16le failed: err=%v", err)
		}
	})

	t.Run("windows-1252 western text", func(t *testing.T) {
		sample := "Café résumé naïve — 100%"
		raw, err := charmap.Windows1252.NewEncoder().Bytes([]byte(sample))
		if err != nil {
			t.Fatalf("encode win1252: %v", err)
		}
		got, id, _, err := decodeTextBytes(raw, "auto")
		if err != nil || got != sample || id != EncodingWindows1252 {
			t.Fatalf("auto win1252 failed: (%q, %q, %v)", got, id, err)
		}
	})

	t.Run("invalid requested encoding rejected", func(t *testing.T) {
		if _, _, _, err := decodeTextBytes([]byte("hello"), "not-a-real-charset"); err == nil {
			t.Fatal("expected error for unknown encoding")
		}
	})
}

func TestHandleReadAndSaveTextEncoding(t *testing.T) {
	srv := fileTestServer(t)
	u, err := srv.DB.CreateUser("alice", "hash", "admin")
	if err != nil {
		t.Fatal(err)
	}
	mountDir := t.TempDir()
	mount, err := srv.DB.CreateMount("data", "data", mountDir, false)
	if err != nil {
		t.Fatal(err)
	}
	token, err := srv.Auth.IssueToken(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	router := srv.Router()
	sample := "专辑名称：中国音乐大全·古琴卷\r\n01. 流水\r\n"
	gbkBytes, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(sample))
	if err != nil {
		t.Fatalf("encode gbk: %v", err)
	}
	target := filepath.Join(mount.Path, "guqin.txt")
	if err := os.WriteFile(target, gbkBytes, 0o600); err != nil {
		t.Fatalf("write gbk file: %v", err)
	}

	// Auto-detect GBK/GB18030
	req := httptest.NewRequest(http.MethodGet, "/api/files/content?mountId="+itoa64(mount.ID)+"&path="+url.QueryEscape("guqin.txt"), nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/files/content status %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Content       string `json:"content"`
		Encoding      string `json:"encoding"`
		EncodingLabel string `json:"encodingLabel"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	if resp.Content != sample {
		t.Fatalf("unexpected content: %q", resp.Content)
	}
	if resp.Encoding != EncodingGB18030 || resp.EncodingLabel != "GB18030" {
		t.Fatalf("unexpected encoding: %s / %s", resp.Encoding, resp.EncodingLabel)
	}

	// Reject unknown encoding query
	badReq := httptest.NewRequest(http.MethodGet, "/api/files/content?mountId="+itoa64(mount.ID)+"&path=guqin.txt&encoding=bogus999", nil)
	badReq.Header.Set("Authorization", "Bearer "+token)
	badRec := httptest.NewRecorder()
	router.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid encoding, got %d", badRec.Code)
	}

	// Save preserving GB18030 encoding
	updated := sample + "02. 阳关三叠\r\n"
	body, _ := json.Marshal(map[string]any{
		"mountId":  mount.ID,
		"path":     "guqin.txt",
		"content":  updated,
		"encoding": EncodingGB18030,
	})
	putReq := httptest.NewRequest(http.MethodPut, "/api/files/content", bytes.NewReader(body))
	putReq.Header.Set("Authorization", "Bearer "+token)
	putReq.Header.Set("Content-Type", "application/json")
	putRec := httptest.NewRecorder()
	router.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/files/content status %d: %s", putRec.Code, putRec.Body.String())
	}
	savedRaw, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read saved: %v", err)
	}
	wantRaw, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(updated))
	if !bytes.Equal(savedRaw, wantRaw) {
		t.Fatalf("saved bytes were not preserved as GB18030")
	}
	if strings.Contains(string(savedRaw), "阳关三叠") {
		t.Fatalf("expected GB18030 bytes, got UTF-8")
	}
}

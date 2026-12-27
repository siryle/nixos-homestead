package api

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	xunicode "golang.org/x/text/encoding/unicode"
)

const (
	EncodingAuto        = "auto"
	EncodingUTF8        = "utf-8"
	EncodingUTF8BOM     = "utf-8-bom"
	EncodingUTF16LE     = "utf-16le"
	EncodingUTF16BE     = "utf-16be"
	EncodingGB18030     = "gb18030"
	EncodingBig5        = "big5"
	EncodingShiftJIS    = "shift_jis"
	EncodingEUCKR       = "euc-kr"
	EncodingWindows1252 = "windows-1252"
)

var (
	utf8BOM    = []byte{0xEF, 0xBB, 0xBF}
	utf16LEBOM = []byte{0xFF, 0xFE}
	utf16BEBOM = []byte{0xFE, 0xFF}
)

type textCodec struct {
	id    string
	label string
	enc   encoding.Encoding
}

func normalizeEncodingID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "_", "-")
	switch s {
	case "", "auto":
		return EncodingAuto
	case "utf8", "utf-8":
		return EncodingUTF8
	case "utf8-bom", "utf-8-bom":
		return EncodingUTF8BOM
	case "utf16le", "utf-16le", "utf-16-le":
		return EncodingUTF16LE
	case "utf16be", "utf-16be", "utf-16-be":
		return EncodingUTF16BE
	case "gbk", "gb2312", "gb-2312", "gb18030", "gb-18030", "cp936":
		return EncodingGB18030
	case "big5", "big-5", "cp950":
		return EncodingBig5
	case "shiftjis", "shift-jis", "sjis", "cp932":
		return EncodingShiftJIS
	case "euckr", "euc-kr", "cp949":
		return EncodingEUCKR
	case "windows-1252", "win1252", "cp1252", "iso-8859-1", "latin1":
		return EncodingWindows1252
	default:
		return s
	}
}

func encodingLabel(id string) string {
	switch id {
	case EncodingUTF8:
		return "UTF-8"
	case EncodingUTF8BOM:
		return "UTF-8 BOM"
	case EncodingUTF16LE:
		return "UTF-16LE"
	case EncodingUTF16BE:
		return "UTF-16BE"
	case EncodingGB18030:
		return "GB18030"
	case EncodingBig5:
		return "Big5"
	case EncodingShiftJIS:
		return "Shift_JIS"
	case EncodingEUCKR:
		return "EUC-KR"
	case EncodingWindows1252:
		return "Windows-1252"
	default:
		return strings.ToUpper(id)
	}
}

func lookupCodec(id string) (textCodec, bool) {
	switch id {
	case EncodingUTF8:
		return textCodec{id: EncodingUTF8, label: "UTF-8"}, true
	case EncodingUTF8BOM:
		return textCodec{id: EncodingUTF8BOM, label: "UTF-8 BOM"}, true
	case EncodingUTF16LE:
		return textCodec{id: EncodingUTF16LE, label: "UTF-16LE", enc: xunicode.UTF16(xunicode.LittleEndian, xunicode.IgnoreBOM)}, true
	case EncodingUTF16BE:
		return textCodec{id: EncodingUTF16BE, label: "UTF-16BE", enc: xunicode.UTF16(xunicode.BigEndian, xunicode.IgnoreBOM)}, true
	case EncodingGB18030:
		return textCodec{id: EncodingGB18030, label: "GB18030", enc: simplifiedchinese.GB18030}, true
	case EncodingBig5:
		return textCodec{id: EncodingBig5, label: "Big5", enc: traditionalchinese.Big5}, true
	case EncodingShiftJIS:
		return textCodec{id: EncodingShiftJIS, label: "Shift_JIS", enc: japanese.ShiftJIS}, true
	case EncodingEUCKR:
		return textCodec{id: EncodingEUCKR, label: "EUC-KR", enc: korean.EUCKR}, true
	case EncodingWindows1252:
		return textCodec{id: EncodingWindows1252, label: "Windows-1252", enc: charmap.Windows1252}, true
	default:
		return textCodec{}, false
	}
}

func decodeWithCodec(raw []byte, codec textCodec) (string, error) {
	if codec.id == EncodingUTF8 {
		return string(bytes.TrimPrefix(raw, utf8BOM)), nil
	}
	if codec.id == EncodingUTF8BOM {
		return string(bytes.TrimPrefix(raw, utf8BOM)), nil
	}
	body := raw
	if codec.id == EncodingUTF16LE {
		body = bytes.TrimPrefix(body, utf16LEBOM)
	} else if codec.id == EncodingUTF16BE {
		body = bytes.TrimPrefix(body, utf16BEBOM)
	}
	out, err := codec.enc.NewDecoder().Bytes(body)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// detectUTF16WithoutBOM detects common ASCII/CJK UTF-16 byte streams that omit a BOM.
func detectUTF16WithoutBOM(raw []byte) string {
	if len(raw) < 4 || len(raw)%2 != 0 {
		return ""
	}
	var evenNulls, oddNulls int
	pairs := len(raw) / 2
	for i := 0; i < pairs; i++ {
		if raw[2*i] == 0 {
			evenNulls++
		}
		if raw[2*i+1] == 0 {
			oddNulls++
		}
	}
	// Require strong asymmetry and a meaningful share of zero bytes.
	if oddNulls*4 >= pairs && oddNulls > evenNulls*4 {
		return EncodingUTF16LE
	}
	if evenNulls*4 >= pairs && evenNulls > oddNulls*4 {
		return EncodingUTF16BE
	}
	return ""
}

func isCommonCJKEndPunct(r rune) bool {
	switch r {
	case '，', '。', '、', '：', '；', '！', '？', '（', '）', '【', '】',
		'《', '》', '“', '”', '‘', '’', '·', '—', '…', '「', '」', '『', '』',
		'　', '．', '～', '－':
		return true
	default:
		return false
	}
}

func scoreDecodedText(decoded string) int {
	score := 0
	for _, r := range decoded {
		switch {
		case r == utf8.RuneError:
			score -= 25
		case r == '\n' || r == '\r' || r == '\t':
			score += 1
		case r < 0x20 || r == 0x7f:
			score -= 15
		case r >= 0x20 && r <= 0x7e:
			score += 1
		case r >= 0x4e00 && r <= 0x9fff: // CJK Unified Ideographs
			score += 4
		case isCommonCJKEndPunct(r):
			score += 6
		case (r >= 0x3040 && r <= 0x30ff): // Hiragana / Katakana
			score += 8
		case (r >= 0xac00 && r <= 0xd7af): // Hangul Syllables
			score += 8
		case r >= 0xff61 && r <= 0xff9f: // Halfwidth Katakana (common in Shift_JIS, rare in Chinese)
			score += 2
		case r >= 0xff00 && r <= 0xff60: // Fullwidth ASCII / punctuation
			score += 3
		case r >= 0xe000 && r <= 0xf8ff: // Private use area (unlikely in plain text)
			score -= 12
		case unicode.Is(unicode.Cyrillic, r) || unicode.Is(unicode.Arabic, r) || unicode.Is(unicode.Hebrew, r):
			score -= 4
		case unicode.Is(unicode.Latin, r) && r > 0x7f:
			score -= 2
		case r >= 0x3400 && r <= 0x4dbf: // CJK Extension A (rarer)
			score += 1
		case r >= 0x00a1 && r <= 0x00ff: // Misc Latin-1 symbols often produced by mojibake
			score -= 2
		}
	}
	return score
}

func countGBKValidLeadPairs(raw []byte) (validPairs, badPairs int) {
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b < 0x80 {
			continue
		}
		if i+1 >= len(raw) {
			badPairs++
			break
		}
		b2 := raw[i+1]
		if b >= 0x81 && b <= 0xfe && ((b2 >= 0x40 && b2 <= 0x7e) || (b2 >= 0x80 && b2 <= 0xfe)) {
			// Favor GB2312/GBK common symbol (0xA1-0xA9) and Hanzi (0xB0-0xF7) zones.
			// Do NOT reward 0x81-0xA0 or low-trail bytes which collide heavily with Shift_JIS kana.
			if (b >= 0xb0 && b <= 0xf7 && b2 >= 0xa1 && b2 <= 0xfe) ||
				(b >= 0xa1 && b <= 0xa9 && b2 >= 0xa1 && b2 <= 0xfe) {
				validPairs += 2
			} else if b >= 0x81 && b <= 0x9f {
				badPairs++
			}
			i++
			continue
		}
		badPairs++
		i++
	}
	return validPairs, badPairs
}

func countBig5ValidLeadPairs(raw []byte) (validPairs, badPairs int) {
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b < 0x80 {
			continue
		}
		if i+1 >= len(raw) {
			badPairs++
			break
		}
		b2 := raw[i+1]
		if b >= 0x81 && b <= 0xfe && ((b2 >= 0x40 && b2 <= 0x7e) || (b2 >= 0xa1 && b2 <= 0xfe)) {
			if b >= 0xa4 && b <= 0xc6 {
				validPairs += 2
			} else {
				validPairs++
			}
			i++
			continue
		}
		badPairs++
		i++
	}
	return validPairs, badPairs
}

// decodeTextBytes decodes raw file bytes into UTF-8 text and reports the detected
// or requested encoding ID and display label.
func decodeTextBytes(raw []byte, requested string) (content string, encID string, label string, err error) {
	norm := normalizeEncodingID(requested)
	if norm != EncodingAuto {
		codec, ok := lookupCodec(norm)
		if !ok {
			return "", "", "", fmt.Errorf("不支持的文本编码：%s", requested)
		}
		text, decErr := decodeWithCodec(raw, codec)
		if decErr != nil {
			return "", "", "", decErr
		}
		return text, codec.id, codec.label, nil
	}

	// Explicit BOM checks first.
	if bytes.HasPrefix(raw, utf8BOM) {
		return string(raw[len(utf8BOM):]), EncodingUTF8BOM, encodingLabel(EncodingUTF8BOM), nil
	}
	if bytes.HasPrefix(raw, utf16LEBOM) {
		codec, _ := lookupCodec(EncodingUTF16LE)
		text, decErr := decodeWithCodec(raw, codec)
		if decErr == nil {
			return text, EncodingUTF16LE, encodingLabel(EncodingUTF16LE), nil
		}
	}
	if bytes.HasPrefix(raw, utf16BEBOM) {
		codec, _ := lookupCodec(EncodingUTF16BE)
		text, decErr := decodeWithCodec(raw, codec)
		if decErr == nil {
			return text, EncodingUTF16BE, encodingLabel(EncodingUTF16BE), nil
		}
	}

	// Pure valid UTF-8 / ASCII fast path.
	if utf8.Valid(raw) {
		return string(raw), EncodingUTF8, encodingLabel(EncodingUTF8), nil
	}

	// Heuristic UTF-16 without BOM.
	if u16 := detectUTF16WithoutBOM(raw); u16 != "" {
		codec, _ := lookupCodec(u16)
		if text, decErr := decodeWithCodec(raw, codec); decErr == nil {
			return text, u16, encodingLabel(u16), nil
		}
	}

	// Score CJK legacy encodings.
	candidates := []string{EncodingGB18030, EncodingBig5, EncodingShiftJIS, EncodingEUCKR}
	bestID := ""
	bestLabel := ""
	bestText := ""
	bestScore := -1 << 30

	gbkValid, gbkBad := countGBKValidLeadPairs(raw)
	big5Valid, big5Bad := countBig5ValidLeadPairs(raw)

	for _, id := range candidates {
		codec, _ := lookupCodec(id)
		decoded, decErr := decodeWithCodec(raw, codec)
		if decErr != nil {
			continue
		}
		sc := scoreDecodedText(decoded)
		switch id {
		case EncodingGB18030:
			sc += gbkValid*2 - gbkBad*15
		case EncodingBig5:
			sc += big5Valid - big5Bad*15
		}
		if strings.Count(decoded, string(utf8.RuneError)) > 0 {
			sc -= 50
		}
		if sc > bestScore {
			bestScore = sc
			bestID = id
			bestLabel = codec.label
			bestText = decoded
		}
	}

	// If a CJK candidate decoded cleanly and plausibly, return it.
	if bestID != "" {
		hasCJK := false
		for _, r := range bestText {
			if (r >= 0x4e00 && r <= 0x9fff) || (r >= 0x3040 && r <= 0x30ff) || (r >= 0xac00 && r <= 0xd7af) {
				hasCJK = true
				break
			}
		}
		if hasCJK && !strings.ContainsRune(bestText, utf8.RuneError) {
			return bestText, bestID, bestLabel, nil
		}
	}

	// Fallback to Windows-1252 for single-byte Western text.
	if winCodec, ok := lookupCodec(EncodingWindows1252); ok {
		if text, decErr := decodeWithCodec(raw, winCodec); decErr == nil {
			return text, EncodingWindows1252, winCodec.label, nil
		}
	}
	if bestID != "" {
		return bestText, bestID, bestLabel, nil
	}
	return string(raw), EncodingUTF8, encodingLabel(EncodingUTF8), nil
}

// encodeTextBytes encodes UTF-8 editor text into the requested target encoding.
// Empty / "auto" / "utf-8" writes UTF-8 without BOM.
func encodeTextBytes(content string, target string) ([]byte, error) {
	norm := normalizeEncodingID(target)
	switch norm {
	case EncodingAuto, EncodingUTF8:
		return []byte(content), nil
	case EncodingUTF8BOM:
		out := make([]byte, 0, len(utf8BOM)+len(content))
		out = append(out, utf8BOM...)
		out = append(out, content...)
		return out, nil
	case EncodingUTF16LE:
		codec, _ := lookupCodec(EncodingUTF16LE)
		body, err := codec.enc.NewEncoder().Bytes([]byte(content))
		if err != nil {
			return nil, fmt.Errorf("无法使用 %s 编码保存：%w", codec.label, err)
		}
		out := make([]byte, 0, len(utf16LEBOM)+len(body))
		out = append(out, utf16LEBOM...)
		out = append(out, body...)
		return out, nil
	case EncodingUTF16BE:
		codec, _ := lookupCodec(EncodingUTF16BE)
		body, err := codec.enc.NewEncoder().Bytes([]byte(content))
		if err != nil {
			return nil, fmt.Errorf("无法使用 %s 编码保存：%w", codec.label, err)
		}
		out := make([]byte, 0, len(utf16BEBOM)+len(body))
		out = append(out, utf16BEBOM...)
		out = append(out, body...)
		return out, nil
	default:
		codec, ok := lookupCodec(norm)
		if !ok {
			return nil, fmt.Errorf("不支持的文本编码：%s", target)
		}
		out, err := codec.enc.NewEncoder().Bytes([]byte(content))
		if err != nil {
			return nil, fmt.Errorf("无法使用 %s 编码保存：%w", codec.label, err)
		}
		return out, nil
	}
}

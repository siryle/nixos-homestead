package api

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	maxRarHeaderBytes = 2 << 20   // 2 MiB sanity cap for a single RAR header block
	maxRarSeekBytes   = 1 << 50   // 1 PiB sanity cap against corrupt seek offsets
	rar4HeadMarker    = 0x72
	rar4HeadArchive   = 0x73
	rar4HeadFile      = 0x74
	rar4HeadSubblock  = 0x7a
	rar4HeadEnd       = 0x7b
	rar4FlagPassword  = 0x0080 // MHD_PASSWORD (encrypted archive headers)
	rar4FlagLarge     = 0x0100 // LHD_LARGE (64-bit pack/unpack sizes)
	rar4FlagUnicode   = 0x0200 // LHD_UNICODE
	rar4FlagLongBlock = 0x8000 // LONG_BLOCK (ADD_SIZE follows 7-byte header)
	rar4FlagDirMask   = 0x00e0 // LHD_WINDOWMASK == 0x00e0 indicates directory
	rar5HeadFile      = 2
	rar5HeadEncrypt   = 4
	rar5HeadEnd       = 5
)

var (
	rar4Signature          = []byte{'R', 'a', 'r', '!', 0x1a, 0x07, 0x00}
	rar5Signature          = []byte{'R', 'a', 'r', '!', 0x1a, 0x07, 0x01, 0x00}
	errRarEncryptedHeaders = errors.New("此 RAR 压缩包已加密文件名，暂不支持预览目录")
	errRarScanLimit        = errors.New("rar scan byte limit reached")
	errRarInvalid          = errors.New("invalid rar archive")
)

func decodeArchiveHeaderName(raw string) string {
	if utf8.ValidString(raw) {
		return raw
	}
	if decoded, err := simplifiedchinese.GB18030.NewDecoder().String(raw); err == nil &&
		utf8.ValidString(decoded) &&
		!strings.ContainsRune(decoded, utf8.RuneError) &&
		!strings.ContainsRune(decoded, 0) {
		return decoded
	}
	return raw
}

func listRarEntries(r io.Reader) ([]ArchiveEntry, int, int64, bool, error) {
	var sig [8]byte
	n, err := io.ReadFull(r, sig[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, 0, 0, false, err
	}
	if n == 8 && bytes.Equal(sig[:], rar5Signature) {
		return listRar5Entries(r)
	}
	if n >= 7 && bytes.Equal(sig[:7], rar4Signature) {
		if seeker, ok := r.(io.ReadSeeker); ok {
			if _, seekErr := seeker.Seek(int64(len(rar4Signature)), io.SeekStart); seekErr != nil {
				return nil, 0, 0, false, seekErr
			}
			return listRar4Entries(seeker)
		}
		var next io.Reader = r
		if n == 8 {
			next = io.MultiReader(bytes.NewReader(sig[7:8]), r)
		}
		return listRar4Entries(next)
	}
	return nil, 0, 0, false, errRarInvalid
}

func skipRarPayload(r io.Reader, n uint64, scanRemaining *int64) error {
	if n == 0 {
		return nil
	}
	if n > maxRarSeekBytes || n > math.MaxInt64 {
		return errRarInvalid
	}
	if s, ok := r.(io.Seeker); ok {
		_, err := s.Seek(int64(n), io.SeekCurrent)
		return err
	}
	if int64(n) > *scanRemaining {
		return errRarScanLimit
	}
	written, err := io.CopyN(io.Discard, r, int64(n))
	*scanRemaining -= written
	return err
}

func readRarBytes(r io.Reader, dst []byte, scanRemaining *int64) error {
	if _, isSeeker := r.(io.Seeker); !isSeeker {
		if int64(len(dst)) > *scanRemaining {
			return errRarScanLimit
		}
	}
	n, err := io.ReadFull(r, dst)
	if _, isSeeker := r.(io.Seeker); !isSeeker {
		*scanRemaining -= int64(n)
	}
	return err
}

// --- RAR 4.x parser ---

func listRar4Entries(r io.Reader) ([]ArchiveEntry, int, int64, bool, error) {
	entries := make([]ArchiveEntry, 0, 64)
	var totalEntries int
	var totalSize int64
	var truncated bool
	scanRemaining := int64(maxArchiveScanBytes)

	var base [7]byte
	for {
		err := readRarBytes(r, base[:], &scanRemaining)
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, errRarScanLimit) || errors.Is(err, io.ErrUnexpectedEOF) {
			if totalEntries > 0 {
				truncated = true
				break
			}
			return nil, 0, 0, false, err
		}
		if err != nil {
			return nil, 0, 0, false, err
		}

		headType := base[2]
		headFlags := binary.LittleEndian.Uint16(base[3:5])
		headSize := int(binary.LittleEndian.Uint16(base[5:7]))
		if headSize < 7 {
			if totalEntries > 0 {
				break
			}
			return nil, 0, 0, false, errRarInvalid
		}

		extraLen := headSize - 7
		var extra []byte
		if extraLen > 0 {
			extra = make([]byte, extraLen)
			if err := readRarBytes(r, extra, &scanRemaining); err != nil {
				if totalEntries > 0 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errRarScanLimit)) {
					truncated = true
					break
				}
				return nil, 0, 0, false, err
			}
		}

		var addSize uint64
		if (headType == rar4HeadFile || headType == rar4HeadSubblock || (headFlags&rar4FlagLongBlock) != 0) && len(extra) >= 4 {
			addSize = uint64(binary.LittleEndian.Uint32(extra[0:4]))
		}

		switch headType {
		case rar4HeadMarker:
			// Marker block (already skipped if at file start)
		case rar4HeadArchive:
			if headFlags&rar4FlagPassword != 0 {
				return nil, 0, 0, false, errRarEncryptedHeaders
			}
		case rar4HeadEnd:
			return entries, totalEntries, totalSize, truncated, nil
		case rar4HeadFile:
			if len(extra) < 25 {
				return nil, 0, 0, false, errRarInvalid
			}
			packSize := uint64(binary.LittleEndian.Uint32(extra[0:4]))
			unpSize := uint64(binary.LittleEndian.Uint32(extra[4:8]))
			hostOS := extra[8]
			ftime := binary.LittleEndian.Uint32(extra[13:17])
			nameSize := int(binary.LittleEndian.Uint16(extra[19:21]))
			attr := binary.LittleEndian.Uint32(extra[21:25])

			pos := 25
			if headFlags&rar4FlagLarge != 0 {
				if pos+8 > len(extra) {
					return nil, 0, 0, false, errRarInvalid
				}
				packSize |= uint64(binary.LittleEndian.Uint32(extra[pos:pos+4])) << 32
				unpSize |= uint64(binary.LittleEndian.Uint32(extra[pos+4:pos+8])) << 32
				pos += 8
			}
			addSize = packSize

			if pos+nameSize > len(extra) {
				return nil, 0, 0, false, errRarInvalid
			}
			rawNameBytes := extra[pos : pos+nameSize]
			decodedName := decodeRar4Name(rawNameBytes, headFlags&rar4FlagUnicode != 0)

			totalEntries++
			if totalEntries > maxArchiveHeaderCount {
				truncated = true
				totalEntries--
				return entries, totalEntries, totalSize, truncated, nil
			}

			isDir := (headFlags&rar4FlagDirMask) == rar4FlagDirMask ||
				strings.HasSuffix(decodedName, "/") ||
				strings.HasSuffix(decodedName, "\\") ||
				((hostOS == 0 || hostOS == 1 || hostOS == 2) && (attr&0x10) != 0) ||
				(hostOS == 3 && (attr&0xf000) == 0x4000)

			var sz int64
			if !isDir && unpSize <= math.MaxInt64 {
				sz = int64(unpSize)
				if sz <= math.MaxInt64-totalSize {
					totalSize += sz
				}
			}

			if len(entries) < maxArchiveListEntries {
				name, unsafe := sanitizeArchiveEntryName(decodedName)
				entries = append(entries, ArchiveEntry{
					Name:       name,
					Size:       sz,
					IsDir:      isDir,
					ModTime:    formatArchiveModTime(decodeMSDOSTime(ftime)),
					UnsafePath: unsafe,
				})
			} else {
				truncated = true
			}
		case rar4HeadSubblock:
			if headFlags&rar4FlagLarge != 0 && len(extra) >= 29 {
				addSize |= uint64(binary.LittleEndian.Uint32(extra[25:29])) << 32
			}
		}

		if addSize > 0 {
			if err := skipRarPayload(r, addSize, &scanRemaining); err != nil {
				if totalEntries > 0 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errRarScanLimit)) {
					truncated = true
					break
				}
				return nil, 0, 0, false, err
			}
		}
	}
	return entries, totalEntries, totalSize, truncated, nil
}

func decodeRar4Name(raw []byte, isUnicode bool) string {
	if !isUnicode {
		return decodeArchiveHeaderName(string(raw))
	}
	nul := bytes.IndexByte(raw, 0)
	if nul < 0 {
		return decodeArchiveHeaderName(string(raw))
	}
	return decodeRar4Unicode(raw[:nul], raw[nul+1:])
}

// decodeRar4Unicode implements RAR 4.x's standard compact UTF-16 filename encoding.
func decodeRar4Unicode(stdName, encData []byte) string {
	if len(encData) == 0 {
		return decodeArchiveHeaderName(string(stdName))
	}
	highByte := uint16(encData[0])
	encPos := 1
	decPos := 0
	var flags byte
	flagBits := 0
	out := make([]uint16, 0, len(stdName))

	for encPos < len(encData) {
		if flagBits == 0 {
			flags = encData[encPos]
			encPos++
			flagBits = 8
			if encPos >= len(encData) {
				break
			}
		}
		switch flags >> 6 {
		case 0:
			out = append(out, uint16(encData[encPos]))
			encPos++
			decPos++
		case 1:
			out = append(out, (highByte<<8)|uint16(encData[encPos]))
			encPos++
			decPos++
		case 2:
			if encPos+1 >= len(encData) {
				encPos = len(encData)
				break
			}
			lo := uint16(encData[encPos])
			hi := uint16(encData[encPos+1])
			out = append(out, (hi<<8)|lo)
			encPos += 2
			decPos++
		case 3:
			length := int(encData[encPos])
			encPos++
			if length&0x80 != 0 {
				if encPos >= len(encData) {
					break
				}
				correction := encData[encPos]
				encPos++
				for n := (length & 0x7f) + 2; n > 0 && decPos < len(stdName); n-- {
					lo := stdName[decPos] + correction
					out = append(out, (highByte<<8)|uint16(lo))
					decPos++
				}
			} else {
				for n := length + 2; n > 0 && decPos < len(stdName); n-- {
					out = append(out, uint16(stdName[decPos]))
					decPos++
				}
			}
		}
		flags <<= 2
		flagBits -= 2
	}
	if len(out) == 0 {
		return decodeArchiveHeaderName(string(stdName))
	}
	return string(utf16.Decode(out))
}

func decodeMSDOSTime(v uint32) time.Time {
	if v == 0 {
		return time.Time{}
	}
	sec := int(v&0x1f) * 2
	min := int((v >> 5) & 0x3f)
	hour := int((v >> 11) & 0x1f)
	day := int((v >> 16) & 0x1f)
	month := int((v >> 21) & 0x0f)
	year := int((v>>25)&0x7f) + 1980
	if month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || min > 59 || sec > 59 {
		return time.Time{}
	}
	return time.Date(year, time.Month(month), day, hour, min, sec, 0, time.UTC)
}

// --- RAR 5.0 parser ---

func readRarVintFromReader(r io.Reader, scanRemaining *int64) (uint64, error) {
	var val uint64
	var b [1]byte
	for shift := uint(0); shift < 64; shift += 7 {
		if err := readRarBytes(r, b[:], scanRemaining); err != nil {
			return 0, err
		}
		val |= uint64(b[0]&0x7f) << shift
		if b[0]&0x80 == 0 {
			return val, nil
		}
	}
	return 0, errRarInvalid
}

func readRarVintSlice(buf []byte) (uint64, []byte, bool) {
	var val uint64
	for i := 0; i < len(buf) && i < 10; i++ {
		b := buf[i]
		val |= uint64(b&0x7f) << (uint(i) * 7)
		if b&0x80 == 0 {
			return val, buf[i+1:], true
		}
	}
	return 0, nil, false
}

func windowsFileTimeToTime(ft uint64) time.Time {
	const epochDiff = uint64(116444736000000000) // 100ns ticks between 1601-01-01 and 1970-01-01
	if ft <= epochDiff {
		return time.Time{}
	}
	ticks := ft - epochDiff
	sec := int64(ticks / 10000000)
	nsec := int64((ticks % 10000000) * 100)
	return time.Unix(sec, nsec).UTC()
}

func parseRar5ExtraMtime(extraArea []byte) time.Time {
	cur := extraArea
	for len(cur) > 0 {
		recSize, rest, ok := readRarVintSlice(cur)
		if !ok || recSize == 0 || recSize > uint64(len(rest)) {
			break
		}
		rec := rest[:recSize]
		cur = rest[recSize:]

		recType, recBody, ok := readRarVintSlice(rec)
		if !ok || recType != 0x03 {
			continue
		}
		tFlags, tRest, ok := readRarVintSlice(recBody)
		if !ok || tFlags&0x0002 == 0 {
			continue
		}
		if tFlags&0x0001 != 0 {
			// Unix time format (uint32 seconds)
			if len(tRest) >= 4 {
				sec := binary.LittleEndian.Uint32(tRest[:4])
				return time.Unix(int64(sec), 0).UTC()
			}
		} else {
			// Windows FILETIME (uint64 100ns ticks since 1601-01-01)
			if len(tRest) >= 8 {
				ft := binary.LittleEndian.Uint64(tRest[:8])
				return windowsFileTimeToTime(ft)
			}
		}
	}
	return time.Time{}
}

func listRar5Entries(r io.Reader) ([]ArchiveEntry, int, int64, bool, error) {
	entries := make([]ArchiveEntry, 0, 64)
	var totalEntries int
	var totalSize int64
	var truncated bool
	scanRemaining := int64(maxArchiveScanBytes)

	var crcBuf [4]byte
	for {
		err := readRarBytes(r, crcBuf[:], &scanRemaining)
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, errRarScanLimit) || errors.Is(err, io.ErrUnexpectedEOF) {
			if totalEntries > 0 {
				truncated = true
				break
			}
			return nil, 0, 0, false, err
		}
		if err != nil {
			return nil, 0, 0, false, err
		}

		hdrSize, err := readRarVintFromReader(r, &scanRemaining)
		if err != nil {
			if totalEntries > 0 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errRarScanLimit)) {
				truncated = true
				break
			}
			return nil, 0, 0, false, err
		}
		if hdrSize == 0 || hdrSize > maxRarHeaderBytes {
			return nil, 0, 0, false, errRarInvalid
		}

		hdrBuf := make([]byte, hdrSize)
		if err := readRarBytes(r, hdrBuf, &scanRemaining); err != nil {
			if totalEntries > 0 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errRarScanLimit)) {
				truncated = true
				break
			}
			return nil, 0, 0, false, err
		}

		cur := hdrBuf
		hdrType, rest, ok := readRarVintSlice(cur)
		if !ok {
			return nil, 0, 0, false, errRarInvalid
		}
		hdrFlags, rest, ok := readRarVintSlice(rest)
		if !ok {
			return nil, 0, 0, false, errRarInvalid
		}

		var extraSize, dataSize uint64
		if hdrFlags&0x0001 != 0 {
			extraSize, rest, ok = readRarVintSlice(rest)
			if !ok || extraSize > uint64(len(rest)) {
				return nil, 0, 0, false, errRarInvalid
			}
		}
		if hdrFlags&0x0002 != 0 {
			dataSize, rest, ok = readRarVintSlice(rest)
			if !ok {
				return nil, 0, 0, false, errRarInvalid
			}
		}

		switch hdrType {
		case rar5HeadEncrypt:
			return nil, 0, 0, false, errRarEncryptedHeaders
		case rar5HeadEnd:
			return entries, totalEntries, totalSize, truncated, nil
		case rar5HeadFile:
			fileFlags, fRest, ok := readRarVintSlice(rest)
			if !ok {
				return nil, 0, 0, false, errRarInvalid
			}
			unpSize, fRest, ok := readRarVintSlice(fRest)
			if !ok {
				return nil, 0, 0, false, errRarInvalid
			}
			// Attributes
			_, fRest, ok = readRarVintSlice(fRest)
			if !ok {
				return nil, 0, 0, false, errRarInvalid
			}
			var modTime time.Time
			if fileFlags&0x0002 != 0 {
				if len(fRest) < 4 {
					return nil, 0, 0, false, errRarInvalid
				}
				sec := binary.LittleEndian.Uint32(fRest[:4])
				modTime = time.Unix(int64(sec), 0).UTC()
				fRest = fRest[4:]
			}
			if fileFlags&0x0004 != 0 {
				if len(fRest) < 4 {
					return nil, 0, 0, false, errRarInvalid
				}
				fRest = fRest[4:] // data CRC32
			}
			// Compression info
			_, fRest, ok = readRarVintSlice(fRest)
			if !ok {
				return nil, 0, 0, false, errRarInvalid
			}
			// Host OS
			_, fRest, ok = readRarVintSlice(fRest)
			if !ok {
				return nil, 0, 0, false, errRarInvalid
			}
			nameLen, fRest, ok := readRarVintSlice(fRest)
			if !ok || nameLen > uint64(len(fRest)) {
				return nil, 0, 0, false, errRarInvalid
			}
			rawName := decodeArchiveHeaderName(string(fRest[:nameLen]))

			if modTime.IsZero() && extraSize > 0 && extraSize <= uint64(len(hdrBuf)) {
				modTime = parseRar5ExtraMtime(hdrBuf[len(hdrBuf)-int(extraSize):])
			}

			totalEntries++
			if totalEntries > maxArchiveHeaderCount {
				truncated = true
				totalEntries--
				return entries, totalEntries, totalSize, truncated, nil
			}

			isDir := (fileFlags&0x0001) != 0 || strings.HasSuffix(rawName, "/") || strings.HasSuffix(rawName, "\\")
			var sz int64
			if !isDir && (fileFlags&0x0008) == 0 && unpSize <= math.MaxInt64 {
				sz = int64(unpSize)
				if sz <= math.MaxInt64-totalSize {
					totalSize += sz
				}
			}

			if len(entries) < maxArchiveListEntries {
				name, unsafe := sanitizeArchiveEntryName(rawName)
				entries = append(entries, ArchiveEntry{
					Name:       name,
					Size:       sz,
					IsDir:      isDir,
					ModTime:    formatArchiveModTime(modTime),
					UnsafePath: unsafe,
				})
			} else {
				truncated = true
			}
		}

		if dataSize > 0 {
			if err := skipRarPayload(r, dataSize, &scanRemaining); err != nil {
				if totalEntries > 0 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errRarScanLimit)) {
					truncated = true
					break
				}
				return nil, 0, 0, false, err
			}
		}
	}
	return entries, totalEntries, totalSize, truncated, nil
}

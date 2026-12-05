package codec

import (
	"archive/zip"
	"compress/flate"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"strings"
	"unicode/utf8"

	encrypted "github.com/yeka/zip"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

var zipEncodings = map[string]encoding.Encoding{
	"gb18030":   simplifiedchinese.GB18030,
	"big5":      traditionalchinese.Big5,
	"shift-jis": japanese.ShiftJIS,
	"cp437":     charmap.CodePage437,
}

// Preserve names explicitly marked as UTF-8 in mixed archives. Otherwise
// interpret the central directory bytes, never a previously decoded filename.
func zipName(f *zip.File, enc string) (string, error) {
	raw := f.Name
	if f.Flags&0x800 != 0 && utf8.ValidString(raw) || enc == "utf-8" {
		return raw, nil
	}
	if enc == "" || enc == "auto" {
		if p := extra(f.Extra, 0x7075); len(p) >= 5 && p[0] == 1 && binary.LittleEndian.Uint32(p[1:5]) == crc32.ChecksumIEEE([]byte(raw)) && utf8.Valid(p[5:]) {
			return string(p[5:]), nil
		}
		if utf8.ValidString(raw) {
			return raw, nil
		}
		s, err := zipEncodings["gb18030"].NewDecoder().String(raw)
		if err == nil && !strings.ContainsRune(s, utf8.RuneError) {
			return s, nil
		}
		enc = "cp437"
	}
	e := zipEncodings[enc]
	if e == nil {
		return "", errors.New("未知的 ZIP 文件名编码")
	}
	return e.NewDecoder().String(raw)
}

// Only unambiguous extra fields are accepted.
func extra(b []byte, id uint16) []byte {
	var found []byte
	for len(b) >= 4 {
		tag, n := binary.LittleEndian.Uint16(b), int(binary.LittleEndian.Uint16(b[2:]))
		b = b[4:]
		if n > len(b) {
			return nil
		}
		if tag == id {
			if found != nil {
				return nil
			}
			found = b[:n]
		}
		b = b[n:]
	}
	return found
}

var errEncryptedZIP = errors.New("ZIP 密码有误、数据损坏或加密方式不受支持")

func (i *index) zip(v *concat, r request) error {
	z, err := zip.NewReader(v, v.size)
	if err != nil {
		return errors.New("无法读取 ZIP，请检查文件和分卷是否完整")
	}
	var aesZip *encrypted.Reader
	for n, f := range z.File {
		name, err := zipName(f, r.Encoding)
		if err != nil {
			return err
		}
		size := int64(f.UncompressedSize64)
		t, err := i.add(name, f.Mode(), size)
		if err != nil {
			return err
		}
		if r.checkEncrypted && !f.FileInfo().IsDir() {
			aes := extra(f.Extra, 0x9901)
			if f.Flags&1 == 0 || f.Method != 99 || len(aes) != 7 || aes[4] != 3 || (t == "" && !authenticate(f, r.Password)) {
				return errors.New("ZIP 条目未通过 AES-256 验证")
			}
		}
		if t == "" {
			continue
		}
		if f.CompressedSize64 > uint64(v.size) {
			return errors.New("ZIP 数据长度无效")
		}
		var rc io.ReadCloser
		crc := &f.CRC32
		switch {
		case f.Flags&1 == 0:
			rc, err = f.Open()
		case r.Password == "":
			return errors.New("此 ZIP 条目需要密码")
		case f.Method == 99:
			if aesZip == nil {
				aesZip, err = encrypted.NewReader(v, v.size)
				if err != nil || len(aesZip.File) != len(z.File) {
					return errEncryptedZIP
				}
			}
			ef := aesZip.File[n]
			off, e1 := f.DataOffset()
			off2, e2 := ef.DataOffset()
			if e1 != nil || e2 != nil || off != off2 || ef.CompressedSize64 != f.CompressedSize64 || ef.Name != f.Name {
				return errEncryptedZIP
			}
			// DeferAuth streams, but Deflate can stop before the wrapped
			// reader reaches EOF. Verify the complete ciphertext first.
			if !authenticate(f, r.Password) {
				return errEncryptedZIP
			}
			ef.SetPassword(r.Password)
			ef.DeferAuth = true
			rc, err = ef.Open()
			if f.CRC32 == 0 {
				crc = nil
			} // AE-2 has only a MAC.
		default:
			rc, err = legacyZIP(f, r.Password)
		}
		if err != nil {
			return errors.New("不能打开 ZIP 条目，请检查压缩方式和密码")
		}
		err = errors.Join(i.save(t, rc, size, crc), rc.Close())
		if err != nil {
			return err
		}
	}
	return nil
}

// WinZip AES AE-1/2 stores a variable salt, two verifier bytes, ciphertext
// and a ten-byte HMAC-SHA1. The KDF and MAC are specified by the file format.
func authenticate(f *zip.File, password string) bool {
	field := extra(f.Extra, 0x9901)
	if len(field) != 7 || field[0] < 1 || field[0] > 2 || field[1] != 0 ||
		string(field[2:4]) != "AE" || field[4] < 1 || field[4] > 3 {
		return false
	}
	keyLen := 8 * (1 + int(field[4]))
	raw, err := f.OpenRaw()
	if err != nil {
		return false
	}
	header := make([]byte, keyLen/2+2)
	if _, err = io.ReadFull(raw, header); err != nil {
		return false
	}
	keys, err := pbkdf2.Key(sha1.New, password, header[:keyLen/2], 1000, 2*keyLen+2)
	if err != nil || !hmac.Equal(keys[2*keyLen:], header[keyLen/2:]) {
		return false
	}
	h := hmac.New(sha1.New, keys[keyLen:2*keyLen])
	payload := int64(f.CompressedSize64) - int64(len(header)) - 10
	if payload < 0 {
		return false
	}
	if _, err = io.CopyN(h, raw, payload); err != nil {
		return false
	}
	var tag [10]byte
	_, err = io.ReadFull(raw, tag[:])
	return err == nil && hmac.Equal(tag[:], h.Sum(nil)[:10])
}

// Read legacy ZipCrypto in chunks. New encrypted archives always use AES.
type legacyReader struct {
	io.Reader
	cipher *encrypted.ZipCrypto
}

func (r *legacyReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	copy(p, r.cipher.Decrypt(p[:n]))
	return n, err
}

func legacyZIP(f *zip.File, password string) (io.ReadCloser, error) {
	raw, err := f.OpenRaw()
	if err != nil {
		return nil, err
	}
	r := &legacyReader{raw, encrypted.NewZipCrypto([]byte(password))}
	var header [12]byte
	check := byte(f.CRC32 >> 24)
	if f.Flags&8 != 0 {
		check = byte(f.ModifiedTime >> 8)
	}
	if _, err := io.ReadFull(r, header[:]); err != nil || header[11] != check {
		return nil, errEncryptedZIP
	}
	switch f.Method {
	case zip.Store:
		return io.NopCloser(r), nil
	case zip.Deflate:
		return flate.NewReader(r), nil
	default:
		return nil, errEncryptedZIP
	}
}

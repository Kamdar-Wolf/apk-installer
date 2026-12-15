package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
)

type peLayout struct {
	checksum, security int64
	certificate        int64
}

// The PE security data directory addresses a file offset, unlike other PE
// directories. A bundle stores its ZIP and footer before that trailing table.
func readPE(r io.ReaderAt, size int64) (peLayout, error) {
	var dos [64]byte
	n, err := r.ReadAt(dos[:], 0)
	if n < 2 || string(dos[:2]) != "MZ" {
		return peLayout{}, nil
	}
	bad := errors.New("neplatná struktura Windows EXE")
	if err != nil {
		return peLayout{}, bad
	}
	start := int64(binary.LittleEndian.Uint32(dos[60:]))
	var coff [24]byte
	if start < 64 || start > size-int64(len(coff)) {
		return peLayout{}, bad
	}
	if _, err := r.ReadAt(coff[:], start); err != nil || string(coff[:4]) != "PE\x00\x00" {
		return peLayout{}, bad
	}
	optSize := int64(binary.LittleEndian.Uint16(coff[20:]))
	optStart := start + int64(len(coff))
	if optSize < 2 || optStart+optSize > size {
		return peLayout{}, bad
	}
	optional := make([]byte, optSize)
	if _, err := r.ReadAt(optional, optStart); err != nil {
		return peLayout{}, bad
	}
	var directory int
	switch binary.LittleEndian.Uint16(optional[:2]) {
	case 0x10B:
		directory = 96
	case 0x20B:
		directory = 112
	default:
		return peLayout{}, bad
	}
	if len(optional) < directory {
		return peLayout{}, bad
	}
	pe := peLayout{checksum: optStart + 64}
	if binary.LittleEndian.Uint32(optional[directory-4:]) < 5 {
		return pe, nil
	}
	entry := directory + 8*4
	if entry+8 > len(optional) {
		return peLayout{}, bad
	}
	pe.security = optStart + int64(entry)
	offset := int64(binary.LittleEndian.Uint32(optional[entry:]))
	length := int64(binary.LittleEndian.Uint32(optional[entry+4:]))
	if offset == 0 && length == 0 {
		return pe, nil
	}
	// The signer appends an aligned WIN_CERTIFICATE table at EOF. Never
	// accept a purported certificate table overlapping the PE image.
	headerSize := int64(binary.LittleEndian.Uint32(optional[60:]))
	sectionCount := int64(binary.LittleEndian.Uint16(coff[6:]))
	table := optStart + optSize
	imageEnd := max(headerSize, table+sectionCount*40)
	if imageEnd > size || offset%8 != 0 || length < 8 || length%8 != 0 || offset+length != size {
		return peLayout{}, bad
	}
	for i := int64(0); i < sectionCount; i++ {
		var section [40]byte
		if _, err := r.ReadAt(section[:], table+40*i); err != nil {
			return peLayout{}, bad
		}
		rawSize := int64(binary.LittleEndian.Uint32(section[16:]))
		if rawSize != 0 {
			rawOffset := int64(binary.LittleEndian.Uint32(section[20:]))
			imageEnd = max(imageEnd, rawOffset+rawSize)
		}
	}
	if offset < imageEnd {
		return peLayout{}, bad
	}
	pe.certificate = offset
	return pe, nil
}

func copyBundleStub(dst io.Writer, src *os.File) (int64, error) {
	st, err := src.Stat()
	if err != nil {
		return 0, err
	}
	pe, err := readPE(src, st.Size())
	if err != nil {
		return 0, err
	}
	if pe.certificate == 0 {
		return io.Copy(dst, io.NewSectionReader(src, 0, st.Size()))
	}
	// Copy the image and remove its old embedded signature. A signature
	// valid for the manager cannot authenticate the new payload.
	offset := int64(0)
	for _, field := range []struct{ at, size int64 }{{pe.checksum, 4}, {pe.security, 8}} {
		if _, err := io.Copy(dst, io.NewSectionReader(src, offset, field.at-offset)); err != nil {
			return 0, err
		}
		var zero [8]byte
		if _, err := dst.Write(zero[:field.size]); err != nil {
			return 0, err
		}
		offset = field.at + field.size
	}
	_, err = io.Copy(dst, io.NewSectionReader(src, offset, pe.certificate-offset))
	return pe.certificate, err
}

func bundleFooter(r io.ReaderAt, size int64) (offset, footer int64, err error) {
	pe, err := readPE(r, size)
	if err != nil {
		return 0, 0, err
	}
	end, padding := size, 0
	if pe.certificate != 0 {
		end, padding = pe.certificate, 7
	}
	for n := 0; n <= padding; n++ {
		var tail [trailerSize]byte
		at := end - int64(len(tail)+n)
		if at < 0 {
			break
		}
		if _, err := r.ReadAt(tail[:], at); err != nil {
			return 0, 0, err
		}
		if bytes.HasPrefix(tail[:], []byte(bundleMagic)) {
			return int64(binary.LittleEndian.Uint64(tail[len(bundleMagic):])), at, nil
		}
		// Moving further back would treat this byte as alignment padding.
		if tail[len(tail)-1] != 0 {
			break
		}
	}
	return 0, 0, nil
}

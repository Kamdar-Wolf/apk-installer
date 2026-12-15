package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const testPEStart = 128
const testSecurity = testPEStart + 24 + 112 + 8*4

func minimalPE() []byte {
	p := make([]byte, 512)
	copy(p, "MZ")
	binary.LittleEndian.PutUint32(p[60:], testPEStart)
	copy(p[testPEStart:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(p[testPEStart+20:], 240)
	opt := p[testPEStart+24:]
	binary.LittleEndian.PutUint16(opt, 0x20B)
	binary.LittleEndian.PutUint32(opt[60:], 512)
	binary.LittleEndian.PutUint32(opt[108:], 16)
	return p
}

func markSigned(t *testing.T, data []byte) []byte {
	t.Helper()
	p := append([]byte(nil), data...)
	p = append(p, make([]byte, (8-len(p)%8)%8)...)
	binary.LittleEndian.PutUint32(p[testSecurity:], uint32(len(p)))
	binary.LittleEndian.PutUint32(p[testSecurity+4:], 16)
	var table [16]byte
	binary.LittleEndian.PutUint32(table[:], 16)
	binary.LittleEndian.PutUint16(table[4:], 0x0200)
	binary.LittleEndian.PutUint16(table[6:], 2)
	copy(table[8:], "fixture!")
	return append(p, table[:]...)
}

func TestSignedFooterWithEveryAlignment(t *testing.T) {
	for n := 0; n < 8; n++ {
		data := append(minimalPE(), bytes.Repeat([]byte{7}, n)...)
		expected := int64(len(data))
		var trailer [trailerSize]byte
		copy(trailer[:], bundleMagic)
		binary.LittleEndian.PutUint64(trailer[len(bundleMagic):], 512)
		data = markSigned(t, append(data, trailer[:]...))
		offset, at, err := bundleFooter(bytes.NewReader(data), int64(len(data)))
		if err != nil || offset != 512 || at != expected {
			t.Fatalf("alignment %d: ZIP offset %d, footer at %d, err=%v", n, offset, at, err)
		}
	}
}

func signingFixture() bundle {
	return bundle{Label: "Signature fixture", Apps: []app{{
		ID: "w.Fixture.App", Name: "Fixture", Category: "Test", Kind: wingetKind, Package: "Fixture.App",
	}}}
}

func TestSignedManagerDoesNotDonateItsSignature(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "manager.exe"), filepath.Join(dir, "bundle.exe")
	manager := markSigned(t, minimalPE())
	createTestFile(t, src, string(manager))
	if err := pack(context.Background(), src, dst, signingFixture(), false, nil, func(string) {}, nil); err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	layout, err := readPE(bytes.NewReader(output), int64(len(output)))
	if err != nil || layout.certificate != 0 || bytes.Contains(output, []byte("fixture!")) {
		t.Fatalf("old certificate retained: %#v %v", layout, err)
	}
	expectFile(t, src, string(manager))
	opened, err := openBundle(dst)
	if err != nil || opened == nil {
		t.Fatalf("new bundle unreadable: %v", err)
	}
	opened.file.Close()
}

func TestSigningFailurePreservesExistingBundle(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "manager.exe"), filepath.Join(dir, "bundle.exe")
	createTestFile(t, src, string(minimalPE()))
	createTestFile(t, dst, "prior bundle")
	failure := errors.New("certificate unavailable")
	err := pack(context.Background(), src, dst, signingFixture(), false, nil, func(string) {},
		func(ctx context.Context, path string) error {
			if filepath.Ext(path) != ".exe" || path == dst {
				t.Fatalf("invalid signing stage: %s", path)
			}
			return failure
		})
	if !errors.Is(err, failure) {
		t.Fatalf("wrong error: %v", err)
	}
	expectFile(t, dst, "prior bundle")
}

func TestAuthenticodeRoundTrip(t *testing.T) {
	stub := os.Getenv("KAMDAR_TEST_SIGNING_EXE")
	tool := os.Getenv("KAMDAR_TEST_OSSLSIGNCODE")
	cert := os.Getenv("KAMDAR_TEST_SIGNING_CERT")
	key := os.Getenv("KAMDAR_TEST_SIGNING_KEY")
	if stub == "" || tool == "" || cert == "" || key == "" {
		t.Skip("optional Authenticode integration fixture")
	}
	ca := os.Getenv("KAMDAR_TEST_SIGNING_CA")
	if ca == "" {
		t.Fatal("missing test CA")
	}
	run := func(args ...string) error {
		out, err := exec.Command(tool, args...).CombinedOutput()
		if err != nil {
			t.Log(string(out))
		}
		return err
	}
	dir := t.TempDir()
	manager := filepath.Join(dir, "signed-manager.exe")
	if err := run("sign", "-certs", cert, "-key", key, "-h", "sha256", "-in", stub, "-out", manager); err != nil {
		t.Fatal(err)
	}
	if err := run("verify", "-CAfile", ca, "-in", manager); err != nil {
		t.Fatal(err)
	}
	if b, err := openBundle(manager); b != nil || err != nil {
		t.Fatalf("signed manager misclassified: %v", err)
	}
	signed := filepath.Join(dir, "signed-bundle.exe")
	payload := filepath.Join(dir, "settings.txt")
	createTestFile(t, payload, "attachment before signing")
	spec := signingFixture()
	spec.Apps[0].Extras = []extra{{Source: payload, Target: "config/settings.ini"}}
	if err := pack(context.Background(), manager, signed, spec, false, nil, func(string) {},
		func(ctx context.Context, path string) error {
			signedStage := filepath.Join(dir, "signed-stage.exe")
			if err := run("sign", "-certs", cert, "-key", key, "-h", "sha256", "-in", path, "-out", signedStage); err != nil {
				return err
			}
			return os.Rename(signedStage, path)
		}); err != nil {
		t.Fatal(err)
	}
	if err := run("verify", "-CAfile", ca, "-in", signed); err != nil {
		t.Fatal(err)
	}
	b, err := openBundle(signed)
	if b == nil || err != nil {
		t.Fatalf("signed bundle unreadable: %v", err)
	}
	f, err := b.payload.Open(extraEntryName(b.manifest.Apps[0], 0, 0))
	if err != nil {
		b.file.Close()
		t.Fatal(err)
	}
	var content bytes.Buffer
	_, err = content.ReadFrom(f)
	f.Close()
	b.file.Close()
	if err != nil || content.String() != "attachment before signing" {
		t.Fatalf("signed bundle lost the attachment: %q, %v", content.String(), err)
	}
	data, err := os.ReadFile(signed)
	if err != nil {
		t.Fatal(err)
	}
	start, _, err := bundleFooter(bytes.NewReader(data), int64(len(data)))
	if err != nil || start <= 0 {
		t.Fatalf("missing signed payload: %v", err)
	}
	data[start+8] ^= 1
	changed := filepath.Join(dir, "changed.exe")
	createTestFile(t, changed, string(data))
	if err := run("verify", "-CAfile", ca, "-in", changed); err == nil {
		t.Fatal("altered bundle accepted by Authenticode verification")
	}
}

func TestPERejectsMisplacedCertificate(t *testing.T) {
	data := markSigned(t, minimalPE())
	data = append(data, 0)
	if _, _, err := bundleFooter(strings.NewReader(string(data)), int64(len(data))); err == nil {
		t.Fatal("accepted content beyond the certificate table")
	}
}

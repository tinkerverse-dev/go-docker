package rootfs

import (
	"archive/tar"
	"os"
	"path/filepath"
	"testing"
)

func TestCreateAndExtractTarAndGzip(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "etc"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(src, "etc", "motd"), []byte("hello rootfs\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Symlink("motd", filepath.Join(src, "etc", "motd-link")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	for _, gz := range []bool{false, true} {
		archive := filepath.Join(t.TempDir(), "rootfs.tar")
		if gz {
			archive += ".gz"
		}
		if err := CreateTar(src, archive, gz); err != nil {
			t.Fatalf("CreateTar(gz=%v): %v", gz, err)
		}

		dst := t.TempDir()
		if err := ExtractTar(archive, dst); err != nil {
			t.Fatalf("ExtractTar(gz=%v): %v", gz, err)
		}

		got, err := os.ReadFile(filepath.Join(dst, "etc", "motd"))
		if err != nil || string(got) != "hello rootfs\n" {
			t.Fatalf("unexpected file content: %q (err=%v)", string(got), err)
		}
		linkTarget, err := os.Readlink(filepath.Join(dst, "etc", "motd-link"))
		if err != nil || linkTarget != "motd" {
			t.Fatalf("unexpected symlink target: %q (err=%v)", linkTarget, err)
		}
	}
}

func TestExtractTarRejectsTraversalAndEscapingSymlink(t *testing.T) {
	cases := []struct {
		name string
		hdr  tar.Header
		body string
	}{
		{"dotdot file traversal", tar.Header{Name: "../evil.txt", Typeflag: tar.TypeReg, Size: 3, Mode: 0o644}, "bad"},
		{"nested dotdot traversal", tar.Header{Name: "a/../../evil.txt", Typeflag: tar.TypeReg, Size: 3, Mode: 0o644}, "bad"},
		{"absolute symlink escape", tar.Header{Name: "etc/passwd", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, ""},
		{"relative symlink escape", tar.Header{Name: "a/link", Typeflag: tar.TypeSymlink, Linkname: "../../outside"}, ""},
		{"hardlink escape", tar.Header{Name: "a/hard", Typeflag: tar.TypeLink, Linkname: "../outside"}, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			archive := filepath.Join(t.TempDir(), "bad.tar")
			f, err := os.Create(archive)
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			tw := tar.NewWriter(f)
			if err := tw.WriteHeader(&tc.hdr); err != nil {
				t.Fatalf("WriteHeader: %v", err)
			}
			if tc.body != "" {
				if _, err := tw.Write([]byte(tc.body)); err != nil {
					t.Fatalf("Write: %v", err)
				}
			}
			_ = tw.Close()
			_ = f.Close()

			if err := ExtractTar(archive, t.TempDir()); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestExtractTarCorruptAndMissing(t *testing.T) {
	if err := ExtractTar(filepath.Join(t.TempDir(), "missing.tar"), t.TempDir()); err == nil {
		t.Fatal("expected error for missing archive")
	}
	corrupt := filepath.Join(t.TempDir(), "corrupt.tar.gz")
	if err := os.WriteFile(corrupt, []byte{0x1f, 0x8b, 0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}
	if err := ExtractTar(corrupt, t.TempDir()); err == nil {
		t.Fatal("expected error for corrupt gzip archive")
	}
}

func TestExtractTarRejectsTwoStepSymlinkChainEscape(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "rootfs")
	archive := filepath.Join(base, "chain-escape.tar")

	f, err := os.Create(archive)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	tw := tar.NewWriter(f)
	// Step 1: a/b -> .. (resolves to dest)
	_ = tw.WriteHeader(&tar.Header{Name: "a/b", Typeflag: tar.TypeSymlink, Linkname: ".."})
	// Step 2: a/b/c -> .. (through a/b would create dest/c -> .. outside dest!)
	_ = tw.WriteHeader(&tar.Header{Name: "a/b/c", Typeflag: tar.TypeSymlink, Linkname: ".."})
	body := []byte("escaped")
	_ = tw.WriteHeader(&tar.Header{Name: "c/pwned.txt", Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0o644})
	_, _ = tw.Write(body)
	_ = tw.Close()
	_ = f.Close()

	if err := ExtractTar(archive, dest); err == nil {
		t.Fatal("expected two-step symlink chain escape to be rejected")
	}
	if _, err := os.Stat(filepath.Join(base, "pwned.txt")); !os.IsNotExist(err) {
		t.Fatal("malicious archive wrote file outside destDir")
	}
}

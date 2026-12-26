package rootfs

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ExtractTar unpacks a .tar or .tar.gz archive into destDir while blocking
// directory traversal, symlink-chain escapes, and hardlink escapes.
func ExtractTar(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absDest, 0o755); err != nil {
		return fmt.Errorf("mkdir dest: %w", err)
	}
	realDest, err := filepath.EvalSymlinks(absDest)
	if err != nil {
		return fmt.Errorf("resolve dest: %w", err)
	}
	cleanDest := filepath.Clean(realDest)
	destPrefix := cleanDest + string(os.PathSeparator)

	br := bufio.NewReader(f)
	var r io.Reader = br
	magic, err := br.Peek(2)
	if err == nil && len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return fmt.Errorf("open gzip stream: %w", err)
		}
		defer gz.Close()
		r = gz
	}

	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar header: %w", err)
		}

		target, err := safeJoin(cleanDest, hdr.Name)
		if err != nil {
			return err
		}
		if target == cleanDest {
			continue
		}
		if !strings.HasPrefix(target, destPrefix) {
			return fmt.Errorf("archive entry %q escapes rootfs", hdr.Name)
		}

		// Ensure no existing symlink along the parent path redirects outside realDest.
		if err := ensureContainedAncestors(realDest, filepath.Dir(target)); err != nil {
			return err
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := ensureNoEscapingSymlink(realDest, target); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o755
			}
			if err := os.MkdirAll(target, mode); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := verifyRealDirWithinBase(realDest, filepath.Dir(target)); err != nil {
				return err
			}
			// Remove any pre-existing symlink at target so OpenFile cannot follow it.
			if info, lerr := os.Lstat(target); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
				if err := os.Remove(target); err != nil {
					return err
				}
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			realParent, err := resolveDirWithinBase(realDest, filepath.Dir(target))
			if err != nil {
				return err
			}
			linkPath := filepath.Join(realParent, filepath.Base(target))
			if err := validateLinkTarget(cleanDest, linkPath, hdr.Linkname); err != nil {
				return err
			}
			resolvedLink := filepath.Clean(filepath.Join(realParent, filepath.FromSlash(hdr.Linkname)))
			if resolvedLink != cleanDest && !strings.HasPrefix(resolvedLink, destPrefix) {
				return fmt.Errorf("symlink %q -> %q escapes rootfs", linkPath, hdr.Linkname)
			}
			safeRel, err := filepath.Rel(realParent, resolvedLink)
			if err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(safeRel, target); err != nil {
				return err
			}
		case tar.TypeLink:
			linkDest, err := safeJoin(cleanDest, hdr.Linkname)
			if err != nil {
				return fmt.Errorf("hardlink escapes rootfs: %w", err)
			}
			if !strings.HasPrefix(linkDest, destPrefix) {
				return fmt.Errorf("hardlink escapes rootfs: %q", hdr.Linkname)
			}
			if err := ensureContainedAncestors(realDest, linkDest); err != nil {
				return fmt.Errorf("hardlink escapes rootfs: %w", err)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := verifyRealDirWithinBase(realDest, filepath.Dir(target)); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Link(linkDest, target); err != nil {
				return err
			}
		}
	}
	return nil
}

// CreateTar packs srcDir into archivePath (optionally gzip-compressed).
func CreateTar(srcDir, archivePath string, gzipped bool) error {
	absSrc, err := filepath.Abs(srcDir)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(archivePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()

	var w io.Writer = out
	var gz *gzip.Writer
	if gzipped {
		gz = gzip.NewWriter(out)
		w = gz
	}
	tw := tar.NewWriter(w)

	err = filepath.Walk(absSrc, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(absSrc, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		var link string
		if info.Mode()&os.ModeSymlink != 0 {
			link, err = os.Readlink(path)
			if err != nil {
				return err
			}
		}
		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(tw, f)
			_ = f.Close()
			if copyErr != nil {
				return copyErr
			}
		}
		return nil
	})
	if err != nil {
		_ = tw.Close()
		if gz != nil {
			_ = gz.Close()
		}
		return err
	}
	if err := tw.Close(); err != nil {
		if gz != nil {
			_ = gz.Close()
		}
		return err
	}
	if gz != nil {
		return gz.Close()
	}
	return nil
}

func isWithinBase(base, candidate string) bool {
	rel, err := filepath.Rel(base, candidate)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func safeJoin(base, entryName string) (string, error) {
	cleanBase := filepath.Clean(base)
	cleaned := strings.TrimPrefix(filepath.ToSlash(entryName), "/")
	if cleaned == "" || cleaned == "." {
		return cleanBase, nil
	}
	for _, part := range strings.Split(cleaned, "/") {
		if part == ".." {
			return "", fmt.Errorf("archive entry %q escapes rootfs", entryName)
		}
	}
	target := filepath.Join(cleanBase, filepath.FromSlash(cleaned))
	if target != cleanBase && !strings.HasPrefix(target, cleanBase+string(os.PathSeparator)) {
		return "", fmt.Errorf("archive entry %q escapes rootfs", entryName)
	}
	if !isWithinBase(cleanBase, target) {
		return "", fmt.Errorf("archive entry %q escapes rootfs", entryName)
	}
	return target, nil
}

func ensureContainedAncestors(realBase, path string) error {
	rel, err := filepath.Rel(realBase, path)
	if err != nil || !isWithinBase(realBase, path) {
		return fmt.Errorf("path %q escapes rootfs", path)
	}
	if rel == "." {
		return nil
	}
	cur := realBase
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		if _, err := os.Lstat(cur); err != nil {
			if os.IsNotExist(err) {
				break
			}
			return err
		}
		resolved, err := filepath.EvalSymlinks(cur)
		if err != nil {
			return err
		}
		if !isWithinBase(realBase, resolved) {
			return fmt.Errorf("symlink component %q resolves outside rootfs", cur)
		}
	}
	return nil
}

func ensureNoEscapingSymlink(realBase, target string) error {
	info, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(target)
		if err != nil || !isWithinBase(realBase, resolved) {
			return fmt.Errorf("existing symlink %q escapes rootfs", target)
		}
	}
	return nil
}

func resolveDirWithinBase(realBase, dir string) (string, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if !isWithinBase(realBase, resolved) {
		return "", fmt.Errorf("resolved parent %q escapes rootfs", dir)
	}
	return resolved, nil
}

func verifyRealDirWithinBase(realBase, dir string) error {
	_, err := resolveDirWithinBase(realBase, dir)
	return err
}

func validateLinkTarget(realBase, realLinkPath, linkTarget string) error {
	if filepath.IsAbs(linkTarget) {
		return fmt.Errorf("absolute symlink target %q escapes rootfs", linkTarget)
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(realLinkPath), linkTarget))
	if !isWithinBase(realBase, resolved) {
		return fmt.Errorf("symlink %q -> %q escapes rootfs", realLinkPath, linkTarget)
	}
	return nil
}

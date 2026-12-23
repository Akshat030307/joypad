package fetch

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// item is one entry of an archive, whatever its format.
type item struct {
	name   string // slash-separated, as stored
	exec   bool
	isDir  bool
	isLink bool
	link   string // symlink target
}

// Unpack extracts a .tar.gz or .zip archive into dir. When every entry sits in one
// top-level folder, that folder is left out. keep, if given, chooses which paths (after
// that) to extract. An entry that would land outside dir, through its name or a link,
// stops the unpacking with an error.
func Unpack(archive, dir string, keep func(name string) bool) error {
	walk := walkTar
	switch {
	case strings.HasSuffix(archive, ".zip"):
		walk = walkZip
	case strings.HasSuffix(archive, ".tar.gz"), strings.HasSuffix(archive, ".tgz"):
	default:
		return fmt.Errorf("%s is not a .zip or .tar.gz file", filepath.Base(archive))
	}
	// First the names, to find a shared top folder; then the contents in one pass.
	var names []item
	if err := walk(archive, func(it item, _ io.Reader) error { names = append(names, it); return nil }); err != nil {
		return err
	}
	strip := commonTop(names)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return walk(archive, func(it item, r io.Reader) error {
		name := path.Clean(strings.TrimPrefix(it.name, "./"))
		if !filepath.IsLocal(filepath.FromSlash(name)) && name != "." {
			return fmt.Errorf("%s contains %q, which points outside the folder, so it was not unpacked", filepath.Base(archive), it.name)
		}
		if strip != "" {
			name = strings.TrimPrefix(name+"/", strip)
			name = strings.TrimSuffix(name, "/")
		}
		if name == "" || name == "." {
			return nil
		}
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return fmt.Errorf("%s contains %q, which points outside the folder, so it was not unpacked", filepath.Base(archive), it.name)
		}
		if keep != nil && !keep(name) {
			return nil
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		switch {
		case it.isDir:
			return os.MkdirAll(target, 0o755)
		case it.isLink:
			// Only links to a neighbour inside the folder, as shared libraries use.
			to := filepath.FromSlash(it.link)
			if filepath.IsAbs(to) || !filepath.IsLocal(filepath.Join(filepath.Dir(filepath.FromSlash(name)), to)) {
				return fmt.Errorf("%s contains a link %q → %q that leaves the folder, so it was not unpacked", filepath.Base(archive), it.name, it.link)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			os.Remove(target)
			return os.Symlink(to, target)
		default:
			return writeFile(r, target, it.exec)
		}
	})
}

func writeFile(r io.Reader, target string, exec bool) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if exec {
		mode = 0o755
	}
	os.Remove(target) // replace a link left by an earlier archive rather than write through it
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// commonTop returns "top/" when every entry is inside one folder called top.
func commonTop(items []item) string {
	top := ""
	for _, it := range items {
		name := strings.TrimPrefix(it.name, "./")
		first, _, found := strings.Cut(name, "/")
		if !found && !it.isDir {
			return "" // a file at the top level
		}
		if top == "" {
			top = first
		} else if first != top {
			return ""
		}
	}
	if top == "" || top == "." {
		return ""
	}
	return top + "/"
}

func walkTar(p string, visit func(item, io.Reader) error) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("%s is not a valid .tar.gz file: %w", filepath.Base(p), err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s is damaged: %w", filepath.Base(p), err)
		}
		it := item{name: h.Name, exec: h.Mode&0o111 != 0}
		switch h.Typeflag {
		case tar.TypeDir:
			it.isDir = true
		case tar.TypeSymlink:
			it.isLink, it.link = true, h.Linkname
		case tar.TypeReg:
		default:
			continue // hard links, devices and the like are not needed
		}
		if err := visit(it, tr); err != nil {
			return err
		}
	}
}

func walkZip(p string, visit func(item, io.Reader) error) error {
	z, err := zip.OpenReader(p)
	if err != nil {
		return fmt.Errorf("%s is not a valid .zip file: %w", filepath.Base(p), err)
	}
	defer z.Close()
	for _, f := range z.File {
		it := item{name: f.Name, exec: f.Mode()&0o111 != 0}
		switch {
		case f.FileInfo().IsDir():
			it.isDir = true
			if err := visit(it, nil); err != nil {
				return err
			}
			continue
		case f.Mode()&os.ModeSymlink != 0:
			continue // the Windows archives have none
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		err = visit(it, r)
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

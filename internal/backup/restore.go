package backup

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Restore puts a backup back into dataDir. The server must be stopped. What
// the backup replaces is moved to dataDir/before-restore-<time> first (not
// deleted), and that folder is returned. The whole file is read before
// anything is touched, so a damaged backup changes nothing.
func Restore(file, dataDir string) (*Manifest, string, error) {
	man, err := ReadManifest(file)
	if err != nil {
		return nil, "", err
	}
	if err := verify(file); err != nil {
		return man, "", fmt.Errorf("the backup is damaged, nothing was changed: %w", err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return man, "", err
	}
	// A folder of its own for each restore, also within the same second.
	stamp := filepath.Join(dataDir, "before-restore-"+time.Now().Format("20060102-150405"))
	aside := stamp
	for i := 2; ; i++ {
		err := os.Mkdir(aside, 0o700)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return man, "", err
		}
		aside = fmt.Sprintf("%s-%d", stamp, i)
	}
	var targets []string
	if man.Database == "included" {
		targets = append(targets, database, database+"-wal", database+"-shm")
	}
	targets = append(targets, userdata)
	targets = append(targets, copied...)
	for _, t := range targets {
		if err := os.Rename(filepath.Join(dataDir, t), filepath.Join(aside, t)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return man, aside, fmt.Errorf("moving the current %s aside: %w", t, err)
		}
	}
	return man, aside, extract(file, dataDir)
}

// verify reads a backup to its end: a truncated or corrupt one fails here.
func verify(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		if _, err := tr.Next(); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return err
		}
	}
	_, err = io.Copy(io.Discard, gz) // up to the checksum
	return err
}

// destination is where in the data folder an archive entry goes, or "" for
// one that is not restored.
func destination(name string) (string, error) {
	clean := path.Clean(name)
	if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("unsafe path in backup: %q", name)
	}
	if top, _, _ := strings.Cut(clean, "/"); clean == database || top == userdata || slices.Contains(copied, top) {
		return filepath.FromSlash(clean), nil
	}
	return "", nil
}

// extract writes the archive's entries through an os.Root of the data folder,
// so no entry, and no link the archive made earlier, can lead a write outside
// it (modules/l -> /etc followed by modules/l/passwd is refused).
func extract(file, dataDir string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		to, err := destination(hdr.Name)
		if err != nil {
			return err
		}
		if to == "" {
			continue
		}
		if err := place(root, to, hdr, tr); err != nil {
			return fmt.Errorf("restoring %s: %w", hdr.Name, err)
		}
	}
}

// place writes one entry inside root.
func place(root *os.Root, rel string, hdr *tar.Header, body io.Reader) error {
	mode, parent := os.FileMode(hdr.Mode)&os.ModePerm, filepath.Dir(rel)
	switch hdr.Typeflag {
	case tar.TypeDir:
		if err := root.MkdirAll(rel, mode|0o700); err != nil {
			return err
		}
	case tar.TypeReg:
		if err := root.MkdirAll(parent, 0o700); err != nil {
			return err
		}
		// A link left at this name would be followed by the open: remove it.
		if fi, err := root.Lstat(rel); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			_ = root.Remove(rel)
		}
		out, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, body)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	case tar.TypeSymlink:
		// It is put back as it was, never followed here.
		if err := root.MkdirAll(parent, 0o700); err != nil {
			return err
		}
		_ = root.Remove(rel)
		return root.Symlink(hdr.Linkname, rel)
	default:
		return nil
	}
	_ = root.Chtimes(rel, hdr.ModTime, hdr.ModTime)
	return nil
}

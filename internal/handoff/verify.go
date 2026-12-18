package handoff

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// Snapshot is a byte-level picture of a working tree, taken without asking
// git anything. Comparing two snapshots is the proof that a bundle moved a
// tree faithfully: it is independent of the manifest.
type Snapshot struct {
	// Entries is keyed by slash-separated path relative to the root.
	Entries map[string]Entry
}

// DiffKind classifies a difference between two trees or a tree and a
// manifest.
type DiffKind string

// Diff kinds.
const (
	DiffMissing DiffKind = "missing"
	DiffExtra   DiffKind = "extra"
	DiffContent DiffKind = "content"
	DiffMode    DiffKind = "mode"
	DiffType    DiffKind = "type"
)

// Diff is one difference.
type Diff struct {
	Path string
	Kind DiffKind
	Want string
	Got  string
}

// String renders a diff for a log line.
func (d Diff) String() string {
	switch d.Kind {
	case DiffMissing:
		return fmt.Sprintf("%s: missing (want %s %s)", d.Path, d.Want, d.Got)
	case DiffExtra:
		return fmt.Sprintf("%s: unexpected (%s)", d.Path, d.Got)
	case DiffMode:
		return fmt.Sprintf("%s: mode %s != %s", d.Path, d.Got, d.Want)
	case DiffType:
		return fmt.Sprintf("%s: kind %s != %s", d.Path, d.Got, d.Want)
	default:
		return fmt.Sprintf("%s: %s %s != %s", d.Path, d.Kind, d.Got, d.Want)
	}
}

// TakeSnapshot walks a worktree and records every file, symlink and
// directory with its mode and content hash. It skips .git.
func TakeSnapshot(root string) (Snapshot, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{Entries: make(map[string]Entry)}
	err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(abs, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if rel == ".git" || rel == ".git/" {
			return fs.SkipDir
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		e := Entry{Path: rel, Mode: uint32(info.Mode().Perm()), Size: info.Size()}
		switch {
		case info.IsDir():
			e.Kind = KindDir
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			e.Kind, e.SHA256 = KindSymlink, hashBytes([]byte(target))
			e.Size = int64(len(target))
		case info.Mode().IsRegular():
			sum, size, err := hashFile(p)
			if err != nil {
				return err
			}
			e.Kind, e.SHA256, e.Size = KindFile, sum, size
		default:
			return fmt.Errorf("handoff: %s is a %s, which a bundle cannot carry", rel, info.Mode().Type())
		}
		s.Entries[rel] = e
		return nil
	})
	if err != nil {
		return Snapshot{}, err
	}
	return s, nil
}

// CompareSnapshots returns every difference between two trees, sorted by
// path. An empty result means the trees are byte-identical in content,
// kind and permission bits.
func CompareSnapshots(want, got Snapshot) []Diff {
	var diffs []Diff
	for p, w := range want.Entries {
		g, ok := got.Entries[p]
		if !ok {
			diffs = append(diffs, Diff{Path: p, Kind: DiffMissing, Want: string(w.Kind), Got: w.SHA256})
			continue
		}
		if w.Kind != g.Kind {
			diffs = append(diffs, Diff{Path: p, Kind: DiffType, Want: string(w.Kind), Got: string(g.Kind)})
			continue
		}
		if w.Mode != g.Mode {
			diffs = append(diffs, Diff{Path: p, Kind: DiffMode, Want: permString(w.Mode), Got: permString(g.Mode)})
		}
		if w.Kind != KindDir && w.SHA256 != g.SHA256 {
			diffs = append(diffs, Diff{Path: p, Kind: DiffContent, Want: shortHash(w.SHA256), Got: shortHash(g.SHA256)})
		}
	}
	for p, g := range got.Entries {
		if _, ok := want.Entries[p]; !ok {
			diffs = append(diffs, Diff{Path: p, Kind: DiffExtra, Got: string(g.Kind) + " " + shortHash(g.SHA256)})
		}
	}
	sort.Slice(diffs, func(i, j int) bool {
		if diffs[i].Path != diffs[j].Path {
			return diffs[i].Path < diffs[j].Path
		}
		return diffs[i].Kind < diffs[j].Kind
	})
	return diffs
}

// VerifyTree checks a worktree against a manifest: every carried path must
// exist with the recorded content hash and mode, every deleted path must be
// gone, and every directory must have its recorded mode.
func VerifyTree(m *Manifest, root string) ([]Diff, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	var diffs []Diff
	check := func(e Entry) error {
		p := filepath.Join(abs, filepath.FromSlash(e.Path))
		info, err := os.Lstat(p)
		if err != nil {
			if os.IsNotExist(err) {
				diffs = append(diffs, Diff{Path: e.Path, Kind: DiffMissing, Want: string(e.Kind), Got: e.SHA256})
				return nil
			}
			return err
		}
		if uint32(info.Mode().Perm()) != e.Mode {
			diffs = append(diffs, Diff{Path: e.Path, Kind: DiffMode, Want: permString(e.Mode), Got: permString(uint32(info.Mode().Perm()))})
		}
		switch e.Kind {
		case KindDir:
			if !info.IsDir() {
				diffs = append(diffs, Diff{Path: e.Path, Kind: DiffType, Want: "dir", Got: info.Mode().Type().String()})
			}
		case KindSymlink:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if got := hashBytes([]byte(target)); got != e.SHA256 {
				diffs = append(diffs, Diff{Path: e.Path, Kind: DiffContent, Want: shortHash(e.SHA256), Got: shortHash(got)})
			}
		case KindFile:
			sum, size, err := hashFile(p)
			if err != nil {
				return err
			}
			if size != e.Size {
				diffs = append(diffs, Diff{Path: e.Path, Kind: DiffContent, Want: fmt.Sprint(e.Size), Got: fmt.Sprint(size)})
			} else if sum != e.SHA256 {
				diffs = append(diffs, Diff{Path: e.Path, Kind: DiffContent, Want: shortHash(e.SHA256), Got: shortHash(sum)})
			}
		}
		return nil
	}
	for _, e := range m.Tracked {
		if err := check(e); err != nil {
			return nil, err
		}
	}
	for _, e := range m.Untracked {
		if err := check(e); err != nil {
			return nil, err
		}
	}
	for _, e := range m.Dirs {
		if err := check(e); err != nil {
			return nil, err
		}
	}
	for _, p := range m.Deleted {
		if _, err := os.Lstat(filepath.Join(abs, filepath.FromSlash(p))); err == nil {
			diffs = append(diffs, Diff{Path: p, Kind: DiffExtra, Got: "still present"})
		}
	}
	sort.Slice(diffs, func(i, j int) bool { return diffs[i].Path < diffs[j].Path })
	return diffs, nil
}

// hashFile returns the hex sha256 and the size of a file.
func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// hashBytes returns the hex sha256 of a byte slice.
func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// shortHash shortens a digest for a log line.
func shortHash(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// permString renders permission bits as octal.
func permString(mode uint32) string {
	return fmt.Sprintf("%04o", mode)
}

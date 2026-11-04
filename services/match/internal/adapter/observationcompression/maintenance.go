package observationcompression

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	archive "git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	obs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationarchive"
)

type Maintenance struct {
	cursorTopology string
	cursorSequence uint64
	source, output *os.Root
	outputPath     string
	quota          int64
	lock           *os.File
}

var _ obs.CompressionSource = (*Maintenance)(nil)

// OpenMaintenance pins both roots and takes an exclusive output lock. Source is
// opened read-only; deployment must mount it read-only as defense in depth.
func OpenMaintenance(sourceBase, outputBase string, quota int64) (*Maintenance, error) {
	if quota <= 0 {
		return nil, errors.New("positive compression quota required")
	}
	sourcePath, err := filepath.EvalSymlinks(sourceBase)
	if err != nil {
		return nil, err
	}
	outputPath, err := filepath.EvalSymlinks(outputBase)
	if err != nil {
		return nil, err
	}
	sourcePath, _ = filepath.Abs(sourcePath)
	outputPath, _ = filepath.Abs(outputPath)
	if sourcePath == outputPath || strings.HasPrefix(outputPath, sourcePath+string(os.PathSeparator)) || strings.HasPrefix(sourcePath, outputPath+string(os.PathSeparator)) {
		return nil, errors.New("canonical and maintenance roots must not overlap")
	}
	source, err := os.OpenRoot(filepath.Join(sourcePath, "observations"))
	if err != nil {
		return nil, err
	}
	output, err := os.OpenRoot(outputPath)
	if err != nil {
		source.Close()
		return nil, err
	}
	lock, err := output.OpenFile(".worker-lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		source.Close()
		output.Close()
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		source.Close()
		output.Close()
		return nil, errors.New("compression worker already owns output")
	}
	if err = recoverStaging(output); err != nil {
		lock.Close()
		output.Close()
		source.Close()
		return nil, err
	}
	return &Maintenance{source: source, output: output, outputPath: outputPath, quota: quota, lock: lock}, nil
}
func (m *Maintenance) Close() error {
	return errors.Join(m.lock.Close(), m.output.Close(), m.source.Close())
}
func (m *Maintenance) topology(name string) (*os.Root, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		return nil, obs.ErrInvalid
	}
	info, err := m.source.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("topology must be a directory")
	}
	return m.source.OpenRoot(name)
}
func readManifest(root *os.Root) (archive.Manifest, error) {
	var manifest archive.Manifest
	f, err := openRegular(root, "manifest.json")
	if err != nil {
		return manifest, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxMetadata+1))
	if err != nil {
		return manifest, err
	}
	if len(raw) > maxMetadata || json.Unmarshal(raw, &manifest) != nil || manifest.Version != 1 {
		return manifest, errors.New("invalid committed manifest")
	}
	var previous uint64
	for _, seg := range manifest.Segments {
		if seg.Sequence <= previous || seg.Bytes < 0 || seg.File != fmt.Sprintf("events-%020d.jsonl", seg.Sequence) {
			return manifest, errors.New("invalid committed segment")
		}
		previous = seg.Sequence
	}
	dir, err := root.Open(".")
	if err != nil {
		return manifest, err
	}
	defer dir.Close()
	return manifest, dir.Sync()
}

// The in-memory cursor advances before a segment attempt. A timed-out or bad
// segment cannot monopolize every future scan; a full sweep resets the cursor.
func (m *Maintenance) Discover(ctx context.Context, register func(obs.Segment, bool) error) error {
	dir, err := m.source.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var failure error
	for _, entry := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !entry.IsDir() || entry.Name() < m.cursorTopology {
			continue
		}
		root, e := m.topology(entry.Name())
		if e != nil {
			failure = e
			continue
		}
		manifest, e := readManifest(root)
		if e != nil {
			root.Close()
			if !os.IsNotExist(e) {
				failure = e
			}
			continue
		}
		for _, seg := range manifest.Segments {
			if ctx.Err() != nil {
				root.Close()
				return ctx.Err()
			}
			if entry.Name() == m.cursorTopology && seg.Sequence <= m.cursorSequence {
				continue
			}
			m.cursorTopology = entry.Name()
			m.cursorSequence = seg.Sequence
			if e = m.discoverSegment(ctx, root, entry.Name(), seg, register); e != nil {
				failure = e
			}
		}
		root.Close()
	}
	m.cursorTopology = ""
	m.cursorSequence = 0
	return failure
}
func (m *Maintenance) discoverSegment(ctx context.Context, root *os.Root, topology string, seg archive.Segment, register func(obs.Segment, bool) error) error {
	seal, err := archive.LoadSeal(root, topology, seg.Sequence)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if seal.Segment != seg {
		return errors.New("seal differs from committed manifest")
	}
	if seal.Bytes == 0 {
		return nil
	}
	logical, err := archive.OpenLogicalSegment(root, topology, seg)
	if err != nil {
		return err
	}
	logical.Close()
	present := false
	info, e := m.output.Lstat(topology)
	if e == nil {
		if !info.IsDir() {
			return errors.New("unsafe representation directory")
		}
		out, e := m.output.OpenRoot(topology)
		if e != nil {
			return e
		}
		representation, e := Open(ctx, out, seal)
		out.Close()
		if e == nil {
			present = true
			representation.Close()
		} else if !os.IsNotExist(e) {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	return register(obs.Segment{Topology: topology, Sequence: seg.Sequence, SourceFile: seg.File, LogicalBytes: seg.Bytes, EventCount: seal.Events, SHA256: seal.SHA256, State: obs.StateSealed}, present)
}
func (m *Maintenance) Compress(ctx context.Context, task obs.MaintenanceTask) (obs.LocalRepresentation, error) {
	var result obs.LocalRepresentation
	if task.Operation != "compress" {
		return result, obs.ErrInvalid
	}
	root, err := m.topology(task.Topology)
	if err != nil {
		return result, err
	}
	defer root.Close()
	seal, err := archive.LoadSeal(root, task.Topology, task.Sequence)
	if err != nil {
		return result, err
	}
	manifest, err := readManifest(root)
	if err != nil {
		return result, err
	}
	found := false
	for _, seg := range manifest.Segments {
		if seg == seal.Segment {
			found = true
			break
		}
	}
	if !found {
		return result, errors.New("seal is outside committed manifest")
	}
	if err = m.output.Mkdir(task.Topology, 0700); err != nil && !os.IsExist(err) {
		return result, err
	}
	parent, err := m.output.Open(".")
	if err != nil {
		return result, err
	}
	err = parent.Sync()
	parent.Close()
	if err != nil {
		return result, err
	}
	info, err := m.output.Lstat(task.Topology)
	if err != nil || !info.IsDir() {
		return result, errors.New("unsafe representation directory")
	}
	out, err := m.output.OpenRoot(task.Topology)
	if err != nil {
		return result, err
	}
	defer out.Close()
	existing, e := Open(ctx, out, seal)
	if e == nil {
		rep := existing.representation
		existing.Close()
		return obs.LocalRepresentation{Topology: task.Topology, Sequence: task.Sequence, File: rep.File, PhysicalBytes: rep.PhysicalBytes, SHA256: rep.SHA256}, nil
	}
	if !os.IsNotExist(e) {
		return result, e
	}
	// Reserve a conservative 2x logical size + metadata before creating staging.
	// Exclusive process ownership makes this bound independent of task retries.
	var used int64
	err = fs.WalkDir(m.output.FS(), ".", func(path string, entry fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return errors.New("symlink in maintenance store")
		}
		if !entry.IsDir() {
			info, e := entry.Info()
			if e != nil {
				return e
			}
			if !info.Mode().IsRegular() {
				return errors.New("nonregular maintenance artifact")
			}
			used += info.Size()
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	if !validSeal(seal) {
		return result, obs.ErrInvalid
	}
	reserve := 2*seal.Bytes + maxMetadata
	var disk syscall.Statfs_t
	if err = syscall.Statfs(m.outputPath, &disk); err != nil {
		return result, err
	}
	if used > m.quota || reserve > m.quota-used || uint64(reserve) > disk.Bavail*uint64(disk.Bsize) {
		return result, errors.New("compression staging quota exhausted")
	}
	rep, err := CompressSealedSegment(ctx, root, filepath.Join(m.outputPath, task.Topology), seal)
	if err != nil {
		return result, err
	}
	return obs.LocalRepresentation{Topology: task.Topology, Sequence: task.Sequence, File: rep.File, PhysicalBytes: rep.PhysicalBytes, SHA256: rep.SHA256}, nil
}

// Called only after exclusive output ownership. Generated temporary basenames
// have numeric CreateTemp suffixes; unknown files and published objects remain.
func recoverStaging(root *os.Root) error {
	return fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		name := entry.Name()
		suffix := strings.TrimPrefix(name, ".compress-meta-")
		if suffix == name {
			suffix = strings.TrimPrefix(name, ".compress-")
		}
		if suffix == name || suffix == "" {
			return nil
		}
		for _, r := range suffix {
			if r < '0' || r > '9' {
				return nil
			}
		}
		if !entry.Type().IsRegular() {
			return errors.New("unsafe staging artifact")
		}
		if err := root.Remove(path); err != nil {
			return err
		}
		parent, err := root.Open(filepath.Dir(path))
		if err != nil {
			return err
		}
		defer parent.Close()
		return parent.Sync()
	})
}

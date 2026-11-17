package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationread"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type lokiPush struct {
	Streams []lokiStream `json:"streams"`
}
type lokiStream struct {
	Stream map[string]string `json:"stream"`
	Values [][2]string       `json:"values"`
}

type replay struct {
	compressedRoot   string
	archiveLock      *sync.Mutex
	base, url        string
	stateDir         string
	client           *http.Client
	wait             func(context.Context, time.Duration) bool
	pendingFiles     atomic.Int64
	pendingBytes     atomic.Int64
	lastSuccessUnix  atomic.Int64
	errors           atomic.Int64
	pendingSinceUnix atomic.Int64
	scanAvailable    atomic.Bool
	lastScanUnix     atomic.Int64
	tenantRegistry   *tenantRegistry
	pushToken        credential // set only when pushing through the control plane's ingest
	manifests        map[string]observationarchive.Manifest
	loadManifest     func(string) (observationarchive.Manifest, error)
}

func newReplay(base, url string, registries ...*tenantRegistry) *replay {
	r := &replay{base: base, url: url, client: &http.Client{Timeout: 10 * time.Second}}
	if len(registries) > 0 {
		r.tenantRegistry = registries[0]
	}
	return r
}
func (r *replay) run(ctx context.Context) {
	delay := time.Second
	wait := r.wait
	if wait == nil {
		wait = waitReplay
	}
	for {
		if ctx.Err() != nil {
			return
		}
		progress, err := r.passProgress(ctx)
		if err != nil {
			log.Printf("observation replay: %v (retry in %s)", err, delay)
			if !wait(ctx, delay) {
				return
			}
			delay = min(30*time.Second, delay*2)
			continue
		}
		delay = time.Second
		if progress {
			continue
		}
		if !wait(ctx, delay) {
			return
		}
	}
}
func waitReplay(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
func (r *replay) pass() error                           { return r.passContext(context.Background()) }
func (r *replay) passContext(ctx context.Context) error { _, err := r.passProgress(ctx); return err }
func (r *replay) passProgress(ctx context.Context) (progressResult bool, passErr error) {
	r.manifests = map[string]observationarchive.Manifest{}
	defer func() { r.manifests = nil }()
	defer func() {
		if passErr != nil {
			r.errors.Add(1)
		}
	}()
	dirs, err := os.ReadDir(filepath.Join(r.base, "observations"))
	if os.IsNotExist(err) {
		r.publishPending(0, 0)
		return false, nil
	}
	if err != nil {
		r.scanAvailable.Store(false)
		return false, err
	}
	var failures []error
	progress := false
	for _, dir := range dirs {
		if !dir.IsDir() || !strings.HasPrefix(dir.Name(), "cf-") {
			continue
		}
		files, err := filepath.Glob(filepath.Join(r.base, "observations", dir.Name(), "events*.jsonl"))
		if err != nil {
			r.scanAvailable.Store(false)
			return false, err
		}
		for _, file := range files {
			if ctx.Err() != nil {
				r.scanAvailable.Store(false)
				return false, ctx.Err()
			}
			advanced, err := r.deliverProgress(ctx, dir.Name(), file)
			progress = progress || advanced
			if err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", filepath.Base(file), err))
			}
		}
	}
	if refreshErr := r.refreshPending(); refreshErr != nil {
		return progress, refreshErr
	}
	if len(failures) > 0 {
		return progress, errors.Join(failures...)
	}
	return progress, nil
}

func (r *replay) refreshPending() (result error) {
	if r.manifests == nil {
		r.manifests = map[string]observationarchive.Manifest{}
		defer func() { r.manifests = nil }()
	}
	defer func() {
		if result != nil {
			r.scanAvailable.Store(false)
		}
	}()
	dirs, err := os.ReadDir(filepath.Join(r.base, "observations"))
	if os.IsNotExist(err) {
		r.publishPending(0, 0)
		return nil
	}
	if err != nil {
		return err
	}
	var files, bytes int64
	for _, dir := range dirs {
		if !dir.IsDir() || !strings.HasPrefix(dir.Name(), "cf-") {
			continue
		}
		manifest, err := r.manifest(dir.Name())
		if err != nil {
			return err
		}
		for _, segment := range manifest.Segments {
			info, e := os.Lstat(filepath.Join(r.base, "observations", dir.Name(), segment.File))
			if e != nil {
				return e
			}
			if !info.Mode().IsRegular() || info.Size() < segment.Bytes {
				return fmt.Errorf("committed segment missing, redirected or truncated")
			}
		}
		paths, err := filepath.Glob(filepath.Join(r.base, "observations", dir.Name(), "events*.jsonl"))
		if err != nil {
			return err
		}
		for _, path := range paths {
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("non-regular archive segment")
			}
			committed, found, err := r.committedSize(dir.Name(), path, info.Size())
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			progress, err := r.progressFile(dir.Name(), path)
			if err != nil {
				return err
			}
			offset := int64(0)
			if raw, readErr := os.ReadFile(progress + ".loki-offset"); readErr == nil {
				offset, err = strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
				if err != nil {
					return err
				}
			} else if !os.IsNotExist(readErr) {
				return readErr
			}
			if offset < 0 || offset > committed {
				return fmt.Errorf("invalid checkpoint")
			}
			if offset < committed {
				files++
				bytes += committed - offset
			}
		}
	}
	r.publishPending(files, bytes)
	return nil
}
func (r *replay) deliver(ctx context.Context, topology, file string) error {
	_, err := r.deliverProgress(ctx, topology, file)
	return err
}
func (r *replay) deliverProgress(ctx context.Context, topology, file string) (bool, error) {
	locked := false
	if r.archiveLock != nil {
		r.archiveLock.Lock()
		locked = true
	}
	defer func() {
		if locked {
			r.archiveLock.Unlock()
		}
	}()

	info, err := os.Lstat(file)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("not a regular segment")
	}
	committed, found, err := r.committedSize(topology, file, info.Size())
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	progressFile, err := r.progressFile(topology, file)
	if err != nil {
		return false, err
	}
	var offset int64
	state, err := os.ReadFile(progressFile + ".loki-offset")
	if err == nil {
		offset, err = strconv.ParseInt(strings.TrimSpace(string(state)), 10, 64)
		if err != nil || offset < 0 || offset > committed {
			return false, fmt.Errorf("invalid checkpoint; refusing to skip data")
		}
	} else if !os.IsNotExist(err) {
		return false, err
	}
	if offset == committed {
		return false, nil
	}
	root, err := os.OpenRoot(filepath.Dir(file))
	if err != nil {
		return false, err
	}
	defer root.Close()
	manifest, err := r.manifest(topology)
	if err != nil {
		return false, err
	}
	var segment observationarchive.Segment
	for _, seg := range manifest.Segments {
		if seg.File == filepath.Base(file) {
			segment = seg
			break
		}
	}
	segment.Bytes = committed
	f, err := (observationread.Resolver{CompressedRoot: r.compressedRoot}).Open(ctx, root, topology, segment)
	if err != nil {
		return false, err
	}
	defer f.Close()
	fallback := info.ModTime()
	stampPath := progressFile + ".loki-time"
	stamp, stampErr := os.ReadFile(stampPath)
	if os.IsNotExist(stampErr) {
		if err := atomicCheckpoint(stampPath, []byte(strconv.FormatInt(fallback.UnixNano(), 10))); err != nil {
			return false, err
		}
	} else if stampErr != nil {
		return false, stampErr
	} else {
		nanos, e := strconv.ParseInt(strings.TrimSpace(string(stamp)), 10, 64)
		if e != nil {
			return false, fmt.Errorf("invalid segment timestamp")
		}
		fallback = time.Unix(0, nanos)
	}
	reader := bufio.NewReaderSize(io.NewSectionReader(f, offset, committed-offset), 64*1024)
	streams := map[string]*lokiStream{}
	next := offset
	size := 0
	// Per-segment budget lets other topologies make progress during a backlog.
	for n := 0; n < 2048 && size < 1<<20; n++ {
		line, e := readArchiveLine(reader)
		if e == io.EOF {
			break
		} // never checkpoint an incomplete append
		if e != nil {
			return false, e
		}
		if len(line) > 64<<20 {
			return false, fmt.Errorf("event exceeds 64 MiB")
		}
		text := strings.TrimSuffix(line, "\n")
		var raw map[string]json.RawMessage
		if json.Unmarshal([]byte(text), &raw) != nil {
			return false, fmt.Errorf("invalid archived JSON; retained for repair")
		}
		kind := eventType(text)
		stream := streams[kind]
		if stream == nil {
			stream = &lokiStream{Stream: map[string]string{"topology": topology, "event_type": kind, "segment": filepath.Base(file)}}
			streams[kind] = stream
		}
		// Old records without a timestamp get a deterministic fallback. Prefer source
		// time; never restamp failed deliveries with retry time.
		timestamp := eventTimestampOr(text, fallback)
		stream.Values = append(stream.Values, [2]string{timestamp, text})
		next += int64(len(line))
		size += len(line)
	}
	if next == offset {
		return false, nil
	}
	payload := lokiPush{}
	for _, stream := range streams {
		payload.Streams = append(payload.Streams, *stream)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return false, err
	}
	// Never hold the writer barrier across network I/O. An unavailable Loki
	// must not stop durable local capture.
	if locked {
		r.archiveLock.Unlock()
		locked = false
	}
	req, err := http.NewRequestWithContext(ctx, "POST", r.url, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if r.pushToken != nil {
		token, tokenErr := r.pushToken()
		if tokenErr != nil {
			return false, fmt.Errorf("push credential unavailable")
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if r.tenantRegistry != nil {
		tenant, ok := r.tenantRegistry.get(topology)
		if !ok {
			return false, fmt.Errorf("match tenant unavailable for topology %s", topology)
		}
		req.Header.Set("X-Scope-OrgID", tenant)
	} else {
		// Legacy unit callers use a single Loki tenant until the registry is wired.
		req.Header.Set("X-Scope-OrgID", topology)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("push unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return false, fmt.Errorf("push status %d; checkpoint retained", resp.StatusCode)
	}
	// At-least-once: an ambiguous response/crash replays identical lines/timestamps.
	if err := atomicCheckpoint(progressFile+".loki-offset", []byte(strconv.FormatInt(next, 10)+"\n")); err != nil {
		return false, err
	}
	r.lastSuccessUnix.Store(time.Now().Unix())
	return true, nil
}
func atomicCheckpoint(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".checkpoint-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func eventTimestampOr(line string, fallback time.Time) string {
	var doc struct {
		Time string `json:"time"`
	}
	if json.Unmarshal([]byte(line), &doc) == nil {
		if t, err := time.Parse(time.RFC3339Nano, doc.Time); err == nil {
			return strconv.FormatInt(t.UnixNano(), 10)
		}
	}
	return strconv.FormatInt(fallback.UnixNano(), 10)
}

// Bound a corrupt/unterminated line before allocating unbounded memory.
func readArchiveLine(reader *bufio.Reader) (string, error) {
	var line []byte
	for {
		part, err := reader.ReadSlice('\n')
		if len(line)+len(part) > 64<<20 {
			return "", fmt.Errorf("event exceeds 64 MiB")
		}
		line = append(line, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		return string(line), err
	}
}

// Cursor data is consumer-owned. Historical acknowledgements are imported once
// without mutating sensor-owned source segments or changing their timestamps.
func (r *replay) progressFile(topology, source string) (string, error) {
	if r.stateDir == "" {
		return source, nil
	} // in-process tests with private fixtures
	if topology != filepath.Base(topology) || !strings.HasPrefix(topology, "cf-") {
		return "", fmt.Errorf("invalid cursor topology")
	}
	dir := filepath.Join(r.stateDir, topology)
	if err := durableDirectory(dir); err != nil {
		return "", err
	}
	target := filepath.Join(dir, filepath.Base(source))
	// Timestamp before offset: an interrupted migration cannot acknowledge data
	// under a newly invented fallback timestamp on the next pass.
	for _, suffix := range []string{".loki-time", ".loki-offset"} {
		if info, err := os.Lstat(target + suffix); err == nil {
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("invalid cursor file")
			}
			continue
		} else if !os.IsNotExist(err) {
			return "", err
		}
		info, err := os.Lstat(source + suffix)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() || info.Size() > 128 {
			return "", fmt.Errorf("invalid historical cursor")
		}
		value, err := os.ReadFile(source + suffix)
		if err != nil {
			return "", err
		}
		number, err := strconv.ParseInt(strings.TrimSpace(string(value)), 10, 64)
		if err != nil || number < 0 {
			return "", fmt.Errorf("invalid historical cursor")
		}
		if err = atomicCheckpoint(target+suffix, value); err != nil {
			return "", err
		}
	}
	return target, nil
}

func (r *replay) publishPending(files, bytes int64) {
	now := time.Now().Unix()
	if bytes > 0 {
		r.pendingSinceUnix.CompareAndSwap(0, now)
	} else {
		r.pendingSinceUnix.Store(0)
	}
	r.pendingFiles.Store(files)
	r.pendingBytes.Store(bytes)
	r.lastScanUnix.Store(now)
	r.scanAvailable.Store(true)
}
func committedSize(base, topology, file string, size int64) (int64, bool, error) {
	m, e := observationarchive.Load(base, topology)
	if e != nil {
		return 0, false, e
	}
	for _, segment := range m.Segments {
		if segment.File == filepath.Base(file) {
			if segment.Bytes > size {
				return 0, false, fmt.Errorf("committed archive truncated")
			}
			return segment.Bytes, true, nil
		}
	}
	if len(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "events-"), ".jsonl")) == 20 {
		return 0, false, nil
	}
	return size, true, nil
}

// A pass consumes one durability-confirmed immutable manifest prefix per
// topology. Previously every segment reloaded and fsynced the whole manifest
// several times: O(segments^2) scans and thousands of disk barriers per round.
func (r *replay) manifest(topology string) (observationarchive.Manifest, error) {
	if m, ok := r.manifests[topology]; ok {
		return m, nil
	}
	var m observationarchive.Manifest
	var err error
	if r.loadManifest != nil {
		m, err = r.loadManifest(topology)
	} else {
		m, err = observationarchive.Load(r.base, topology)
	}
	if err == nil && r.manifests != nil {
		r.manifests[topology] = m
	}
	return m, err
}
func (r *replay) committedSize(topology, file string, size int64) (int64, bool, error) {
	m, err := r.manifest(topology)
	if err != nil {
		return 0, false, err
	}
	for _, s := range m.Segments {
		if s.File == filepath.Base(file) {
			if s.Bytes > size {
				return 0, false, fmt.Errorf("committed archive truncated")
			}
			return s.Bytes, true, nil
		}
	}
	if len(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "events-"), ".jsonl")) == 20 {
		return 0, false, nil
	}
	return size, true, nil
}

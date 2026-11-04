package main

import (
	"context"
	"encoding/json"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationread"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type savedProcess struct{ ExecID, Topology, Service string }
type savedExit struct{ ExecID, Topology string }
type savedImage struct {
	Topology  string
	PID       int
	ExecID    string
	StartedAt time.Time
}
type savedService struct {
	Topology string
	Service  internalService
}
type processSnapshot struct {
	Version  int              `json:"version"`
	Offsets  map[string]int64 `json:"offsets"`
	Alive    []savedProcess   `json:"alive"`
	Services []savedService   `json:"services"`
	Exited   []savedExit      `json:"exited,omitempty"`
	Images   []savedImage     `json:"images,omitempty"`
}
type archiveConsumer struct {
	compressedRoot string
	base, path     string
	live           *liveness
	state          processSnapshot
	config         func(string) (slaConfig, error)
	legacyWarned   bool
}

func newArchiveConsumer(base, path string, live *liveness, config func(string) (slaConfig, error)) (*archiveConsumer, error) {
	c := &archiveConsumer{compressedRoot: os.Getenv("SYSFIELD_OBS_COMPRESSED_ROOT"), base: base, path: path, live: live, config: config, state: processSnapshot{Version: 4, Offsets: map[string]int64{}}}
	b, e := readSnapshot(path)
	if e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	if e == nil {
		if e = json.Unmarshal(b, &c.state); e != nil {
			return nil, e
		}
		if (c.state.Version != 1 && c.state.Version != 2 && c.state.Version != 3 && c.state.Version != 4) || c.state.Offsets == nil {
			return nil, fmt.Errorf("invalid process snapshot")
		}
		for _, off := range c.state.Offsets {
			if off < 0 {
				return nil, fmt.Errorf("invalid process cursor")
			}
		}
	}
	if len(c.state.Exited) > live.maxExited || len(c.state.Images) > live.maxExited {
		return nil, fmt.Errorf("process lifecycle snapshot capacity exceeded")
	}
	for _, p := range c.state.Images {
		if p.PID <= 0 || p.ExecID == "" || p.StartedAt.IsZero() {
			return nil, fmt.Errorf("invalid process image snapshot")
		}
	}
	c.restore()
	return c, nil
}
func (c *archiveConsumer) restore() {
	c.live.mu.Lock()
	defer c.live.mu.Unlock()
	c.live.alive = map[processIdentity][]procKey{}
	c.live.meta = map[procKey]internalService{}
	c.live.exited = map[processIdentity]bool{}
	c.live.images = map[processPID]processImage{}
	for _, p := range c.state.Images {
		c.live.images[processPID{p.Topology, p.PID}] = processImage{p.ExecID, p.StartedAt}
	}
	for _, p := range c.state.Exited {
		c.live.exited[processIdentity{p.Topology, p.ExecID}] = true
	}
	for _, p := range c.state.Alive {
		id := processIdentity{p.Topology, p.ExecID}
		c.live.alive[id] = append(c.live.alive[id], procKey{topology: p.Topology, service: p.Service})
	}
	for _, s := range c.state.Services {
		c.live.meta[procKey{topology: s.Topology, service: s.Service.Service}] = s.Service
	}
}
func (c *archiveConsumer) pass() error {
	dirs, e := os.ReadDir(filepath.Join(c.base, "observations"))
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	for _, d := range dirs {
		if !d.IsDir() || !strings.HasPrefix(d.Name(), "cf-") {
			continue
		}
		if !c.legacyWarned {
			if _, err := os.Stat(filepath.Join(c.base, "observations", d.Name(), "manifest.json")); os.IsNotExist(err) {
				old, _ := filepath.Glob(filepath.Join(c.base, "observations", d.Name(), "events*.jsonl"))
				if len(old) > 0 {
					log.Print("process-exporter: historical unordered archives cannot reconstruct liveness; recreate environments after capture starts")
					c.legacyWarned = true
				}
			}
		}
		m, e := observationarchive.Load(c.base, d.Name())
		if e != nil {
			return e
		}
		for _, s := range m.Segments {
			key := d.Name() + "/" + s.File
			offset := c.state.Offsets[key]
			root, e := os.OpenRoot(filepath.Join(c.base, "observations", d.Name()))
			if e != nil {
				return e
			}
			records, e := (observationread.Resolver{CompressedRoot: c.compressedRoot}).ReadRecords(context.Background(), root, d.Name(), s, offset, 8<<20)
			root.Close()
			if e != nil {
				return e
			}
			if len(records) == 0 {
				continue
			}
			next := newLiveness()
			for _, p := range c.state.Images {
				next.images[processPID{p.Topology, p.PID}] = processImage{p.ExecID, p.StartedAt}
			}
			for _, p := range c.state.Exited {
				next.exited[processIdentity{p.Topology, p.ExecID}] = true
			}
			for _, p := range c.state.Alive {
				id := processIdentity{p.Topology, p.ExecID}
				next.alive[id] = append(next.alive[id], procKey{p.Topology, p.Service})
			}
			for _, v := range c.state.Services {
				next.meta[procKey{v.Topology, v.Service.Service}] = v.Service
			}
			for _, r := range records {
				var event event
				if e = json.Unmarshal([]byte(r.Line), &event); e != nil {
					return e
				}
				count := 0
				var info procInfo
				isExec := false
				for _, candidate := range []*procEvent{event.ProcessExec, event.ProcessExit, event.ProcessKprobe, event.ProcessTracepoint} {
					if candidate != nil {
						count++
					}
				}
				if count > 1 {
					return fmt.Errorf("ambiguous process event")
				}
				switch {
				case event.ProcessExec != nil:
					info = event.ProcessExec.Process
					isExec = true
				case event.ProcessExit != nil:
					info = event.ProcessExit.Process
				case event.ProcessKprobe != nil:
					info = event.ProcessKprobe.Process
					isExec = true
				case event.ProcessTracepoint != nil:
					info = event.ProcessTracepoint.Process
					isExec = true
				}

				if info.ExecID != "" {
					cfg, e := c.config(d.Name())
					if e != nil {
						return e
					}
					if e = next.observe(d.Name(), cfg, isExec, info); e != nil {
						return e
					}
				}
				offset = r.Offset + int64(len(r.Line)+1)
			}
			snapshot := processSnapshot{Version: 4, Offsets: map[string]int64{}, Alive: []savedProcess{}, Services: []savedService{}}
			for k, v := range c.state.Offsets {
				snapshot.Offsets[k] = v
			}
			snapshot.Offsets[key] = offset
			for id, keys := range next.alive {
				for _, k := range keys {
					snapshot.Alive = append(snapshot.Alive, savedProcess{id.execID, k.topology, k.service})
				}
			}
			for id, image := range next.images {
				snapshot.Images = append(snapshot.Images, savedImage{id.topology, id.pid, image.execID, image.started})
			}
			for id := range next.exited {
				snapshot.Exited = append(snapshot.Exited, savedExit{id.execID, id.topology})
			}
			for k, v := range next.meta {
				snapshot.Services = append(snapshot.Services, savedService{k.topology, v})
			}
			if e = saveSnapshot(c.path, snapshot); e != nil {
				return e
			}
			c.state = snapshot
			c.restore()
			if offset < s.Bytes {
				break
			}
		}
	}
	return nil
}
func saveSnapshot(path string, s processSnapshot) error {
	b, e := json.Marshal(s)
	if len(b) > 64<<20 {
		return fmt.Errorf("process snapshot exceeds 64 MiB")
	}
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".process-state-")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if _, e = f.Write(append(b, '\n')); e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(name, path); e != nil {
		return e
	}
	d, e := os.Open(filepath.Dir(path))
	if e == nil {
		e = d.Sync()
		d.Close()
	}
	return e
}

func readSnapshot(path string) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, (64<<20)+1))
	if e != nil {
		return nil, e
	}
	if len(b) > 64<<20 {
		return nil, fmt.Errorf("process snapshot exceeds 64 MiB")
	}
	return b, nil
}

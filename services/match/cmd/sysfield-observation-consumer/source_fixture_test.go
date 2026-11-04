package main

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
)

type router struct {
	base     string
	maxBytes int64
	archive  *observationarchive.Writer
}

func newRouter(base string) *router {
	return &router{base: base, archive: observationarchive.NewWriter(base, 64<<20, 64)}
}
func (r *router) append(topology, line string) error {
	if r.maxBytes > 0 {
		_ = r.archive.Close()
		r.archive = observationarchive.NewWriter(r.base, r.maxBytes, 64)
	}
	return r.archive.Append(topology, line)
}
func (r *router) closeFiles() { _ = r.archive.Close() }

package syncer

import (
	"io"
	"path/filepath"
	"sync"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
)

const (
	// DefaultPushConcurrency is the default number of concurrent snapshot upload workers.
	DefaultPushConcurrency = 4
	// MaxPushConcurrency caps concurrency to avoid tripping cloud API rate limits.
	MaxPushConcurrency = 8

	progressEmitInterval = 120 * time.Millisecond
)

// ItemProgress describes live upload progress for a single snapshot.
type ItemProgress struct {
	SnapshotID string  `json:"snapshot_id"`
	Name       string  `json:"name"`
	SourcePath string  `json:"source_path"`
	Status     string  `json:"status"` // "queued" | "uploading" | "done" | "error"
	Progress   float64 `json:"progress"`
	BytesSent  int64   `json:"bytes_sent,omitempty"`
	BytesTotal int64   `json:"bytes_total,omitempty"`
	Error      string  `json:"error,omitempty"`
}

// ProgressSnapshot captures aggregate and per-snapshot transfer progress.
type ProgressSnapshot struct {
	Remote      string                  `json:"remote"`
	Direction   string                  `json:"direction"`
	Concurrency int                     `json:"concurrency"`
	Total       int                     `json:"total"`
	Completed   int                     `json:"completed"`
	Failed      int                     `json:"failed"`
	BytesSent   int64                   `json:"bytes_sent"`
	BytesTotal  int64                   `json:"bytes_total"`
	Items       map[string]ItemProgress `json:"items,omitempty"`
	UpdatedAt   time.Time               `json:"updated_at"`
}

// Clone returns a deep copy safe to read outside locks or serialize to JSON.
func (p *ProgressSnapshot) Clone() *ProgressSnapshot {
	if p == nil {
		return nil
	}
	cp := *p
	if p.Items != nil {
		cp.Items = make(map[string]ItemProgress, len(p.Items))
		for k, v := range p.Items {
			cp.Items[k] = v
		}
	}
	return &cp
}

type progressTracker struct {
	mu       sync.Mutex
	snap     ProgressSnapshot
	cb       func(ProgressSnapshot)
	lastEmit time.Time
}

func newProgressTracker(remote, direction string, concurrency int, pending []*cas.ManifestV1, cb func(ProgressSnapshot)) *progressTracker {
	if cb == nil {
		return nil
	}
	items := make(map[string]ItemProgress, len(pending))
	var totalBytes int64
	for _, m := range pending {
		sz := m.TotalSize
		if sz < 0 {
			sz = 0
		}
		totalBytes += sz
		items[m.SnapshotID] = ItemProgress{
			SnapshotID: m.SnapshotID,
			Name:       filepath.Base(m.SourcePath),
			SourcePath: m.SourcePath,
			Status:     "queued",
			Progress:   0,
			BytesTotal: sz,
		}
	}
	pt := &progressTracker{
		cb: cb,
		snap: ProgressSnapshot{
			Remote:      remote,
			Direction:   direction,
			Concurrency: concurrency,
			Total:       len(pending),
			BytesTotal:  totalBytes,
			Items:       items,
			UpdatedAt:   time.Now().UTC(),
		},
	}
	pt.emitLocked(true)
	return pt
}

func (p *progressTracker) startItem(id string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	it, ok := p.snap.Items[id]
	if !ok {
		return
	}
	it.Status = "uploading"
	if it.Progress < 0.06 {
		it.Progress = 0.06
	}
	p.snap.Items[id] = it
	p.emitLocked(true)
}

func (p *progressTracker) addBytes(id string, delta int64) {
	if p == nil || delta <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	it, ok := p.snap.Items[id]
	if !ok {
		return
	}
	it.Status = "uploading"
	it.BytesSent += delta
	if it.BytesTotal > 0 {
		// Encrypted blobs include small BKG1 framing overhead; clamp to BytesTotal and 0.92 before manifest commit.
		if it.BytesSent > it.BytesTotal {
			delta -= it.BytesSent - it.BytesTotal
			it.BytesSent = it.BytesTotal
		}
		frac := float64(it.BytesSent) / float64(it.BytesTotal)
		scaled := 0.06 + frac*0.86
		if scaled > it.Progress {
			it.Progress = scaled
		}
	} else if it.Progress < 0.5 {
		it.Progress = 0.5
	}
	if delta > 0 {
		p.snap.BytesSent += delta
		if p.snap.BytesSent > p.snap.BytesTotal {
			p.snap.BytesSent = p.snap.BytesTotal
		}
	}
	p.snap.Items[id] = it
	p.emitLocked(false)
}

func (p *progressTracker) finishBlobs(id string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	it, ok := p.snap.Items[id]
	if !ok {
		return
	}
	it.Status = "uploading"
	if it.Progress < 0.92 {
		it.Progress = 0.92
	}
	p.snap.Items[id] = it
	p.emitLocked(false)
}

func (p *progressTracker) doneItem(id string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	it, ok := p.snap.Items[id]
	if !ok {
		return
	}
	if it.BytesTotal > it.BytesSent {
		p.snap.BytesSent += it.BytesTotal - it.BytesSent
		it.BytesSent = it.BytesTotal
	}
	it.Status = "done"
	it.Progress = 1.0
	it.Error = ""
	p.snap.Items[id] = it
	p.snap.Completed++
	p.emitLocked(true)
}

func (p *progressTracker) failItem(id string, err error) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	it, ok := p.snap.Items[id]
	if !ok {
		return
	}
	it.Status = "error"
	if err != nil {
		it.Error = err.Error()
	}
	p.snap.Items[id] = it
	p.snap.Failed++
	p.emitLocked(true)
}

func (p *progressTracker) emitLocked(force bool) {
	now := time.Now().UTC()
	if !force && now.Sub(p.lastEmit) < progressEmitInterval {
		return
	}
	p.lastEmit = now
	p.snap.UpdatedAt = now
	cp := p.snap.Clone()
	p.cb(*cp)
}

type progressReader struct {
	r      io.Reader
	onRead func(delta int64)
}

func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.r.Read(p)
	if n > 0 && pr.onRead != nil {
		pr.onRead(int64(n))
	}
	return n, err
}

func normalizeConcurrency(n int) int {
	if n <= 0 {
		return DefaultPushConcurrency
	}
	if n > MaxPushConcurrency {
		return MaxPushConcurrency
	}
	return n
}

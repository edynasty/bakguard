package syncer

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
)

const (
	// DefaultPushConcurrency is the default number of concurrent upload workers.
	DefaultPushConcurrency = 4
	// MaxPushConcurrency caps concurrency to avoid tripping cloud API rate limits.
	MaxPushConcurrency = 16

	progressEmitInterval = 120 * time.Millisecond
	speedWindow          = 4 * time.Second
)

// TransferStats summarizes throughput and outcome metrics for a completed sync pass.
type TransferStats struct {
	Remote           string    `json:"remote,omitempty"`
	StartedAt        time.Time `json:"started_at"`
	FinishedAt       time.Time `json:"finished_at"`
	DurationMs       int64     `json:"duration_ms"`
	SnapshotsSynced  int       `json:"snapshots_synced"`
	SnapshotsSkipped int       `json:"snapshots_skipped"`
	OffloadedCount   int       `json:"offloaded_count,omitempty"`
	BlobsTransferred int       `json:"blobs_transferred"`
	BlobsDeduped     int       `json:"blobs_deduped"`
	BytesTransferred int64     `json:"bytes_transferred"`
	AvgSpeedBps      float64   `json:"avg_speed_bps"`
	PeakSpeedBps     float64   `json:"peak_speed_bps"`
}

// ItemProgress describes live upload progress for a single snapshot.
type ItemProgress struct {
	SnapshotID       string    `json:"snapshot_id"`
	Name             string    `json:"name"`
	SourcePath       string    `json:"source_path"`
	Status           string    `json:"status"` // "queued" | "uploading" | "done" | "error"
	Progress         float64   `json:"progress"`
	BytesSent        int64     `json:"bytes_sent,omitempty"`
	BytesTotal       int64     `json:"bytes_total,omitempty"`
	BlobsTotal       int       `json:"blobs_total,omitempty"`
	BlobsDone        int       `json:"blobs_done,omitempty"`
	SpeedBytesPerSec float64   `json:"speed_bytes_per_sec,omitempty"`
	StartedAt        time.Time `json:"started_at,omitempty"`
	Error            string    `json:"error,omitempty"`
}

// ProgressSnapshot captures aggregate and per-snapshot transfer progress and telemetry.
type ProgressSnapshot struct {
	Remote               string                  `json:"remote"`
	Direction            string                  `json:"direction"`
	Concurrency          int                     `json:"concurrency"`
	Total                int                     `json:"total"`
	Completed            int                     `json:"completed"`
	Failed               int                     `json:"failed"`
	BytesSent            int64                   `json:"bytes_sent"`
	BytesTotal           int64                   `json:"bytes_total"`
	BlobsTotal           int                     `json:"blobs_total,omitempty"`
	BlobsDone            int                     `json:"blobs_done,omitempty"`
	BlobsTransferred     int                     `json:"blobs_transferred,omitempty"`
	BlobsDeduped         int                     `json:"blobs_deduped,omitempty"`
	ActiveWorkers        int                     `json:"active_workers,omitempty"`
	QueuedCount          int                     `json:"queued_count,omitempty"`
	SpeedBytesPerSec     float64                 `json:"speed_bytes_per_sec,omitempty"`
	PeakSpeedBytesPerSec float64                 `json:"peak_speed_bytes_per_sec,omitempty"`
	ETASeconds           int                     `json:"eta_seconds,omitempty"`
	StartedAt            time.Time               `json:"started_at,omitempty"`
	Items                map[string]ItemProgress `json:"items,omitempty"`
	UpdatedAt            time.Time               `json:"updated_at"`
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

type byteSample struct {
	at    time.Time
	bytes int64
}

type progressTracker struct {
	mu       sync.Mutex
	snap     ProgressSnapshot
	cb       func(ProgressSnapshot)
	lastEmit time.Time
	samples  []byteSample
	itemHist map[string][]byteSample
	started  time.Time
}

func newProgressTracker(remote, direction string, concurrency int, pending []*cas.ManifestV1, cb func(ProgressSnapshot)) *progressTracker {
	now := time.Now().UTC()
	items := make(map[string]ItemProgress, len(pending))
	var totalBytes int64
	totalBlobs := 0
	for _, m := range pending {
		sz := m.TotalSize
		if sz < 0 {
			sz = 0
		}
		blobs := 0
		for _, e := range m.Entries {
			if !e.IsSymlink && e.SHA256 != "" {
				blobs++
			}
		}
		totalBytes += sz
		totalBlobs += blobs
		items[m.SnapshotID] = ItemProgress{
			SnapshotID: m.SnapshotID,
			Name:       filepath.Base(m.SourcePath),
			SourcePath: m.SourcePath,
			Status:     "queued",
			Progress:   0,
			BytesTotal: sz,
			BlobsTotal: blobs,
		}
	}
	pt := &progressTracker{
		cb:       cb,
		started:  now,
		itemHist: make(map[string][]byteSample, len(pending)),
		snap: ProgressSnapshot{
			Remote:      remote,
			Direction:   direction,
			Concurrency: concurrency,
			Total:       len(pending),
			QueuedCount: len(pending),
			BytesTotal:  totalBytes,
			BlobsTotal:  totalBlobs,
			StartedAt:   now,
			Items:       items,
			UpdatedAt:   now,
		},
	}
	if cb != nil {
		pt.emitLocked(true)
	}
	return pt
}

func (p *progressTracker) workerStart() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.snap.ActiveWorkers++
	p.emitLocked(p.snap.ActiveWorkers == 1)
	p.mu.Unlock()
}

func (p *progressTracker) workerEnd() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.snap.ActiveWorkers > 0 {
		p.snap.ActiveWorkers--
	}
	p.emitLocked(p.snap.ActiveWorkers == 0)
	p.mu.Unlock()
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
	if it.Status == "queued" && p.snap.QueuedCount > 0 {
		p.snap.QueuedCount--
	}
	now := time.Now().UTC()
	it.Status = "uploading"
	if it.StartedAt.IsZero() {
		it.StartedAt = now
	}
	if it.Progress < 0.05 {
		it.Progress = 0.05
	}
	p.snap.Items[id] = it
	p.emitLocked(true)
}

func (p *progressTracker) recordBlobDone(id string, logicalBytes int64, transferred bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now().UTC()

	p.snap.BlobsDone++
	if transferred {
		p.snap.BlobsTransferred++
	} else {
		p.snap.BlobsDeduped++
	}

	it, ok := p.snap.Items[id]
	if !ok {
		p.emitLocked(false)
		return
	}
	if it.Status == "queued" && p.snap.QueuedCount > 0 {
		p.snap.QueuedCount--
	}
	it.Status = "uploading"
	if it.StartedAt.IsZero() {
		it.StartedAt = now
	}
	it.BlobsDone++

	delta := logicalBytes
	if delta < 0 {
		delta = 0
	}
	it.BytesSent += delta
	if it.BytesTotal > 0 {
		if it.BytesSent > it.BytesTotal {
			delta -= it.BytesSent - it.BytesTotal
			it.BytesSent = it.BytesTotal
		}
		byteFrac := float64(it.BytesSent) / float64(it.BytesTotal)
		blobFrac := 0.0
		if it.BlobsTotal > 0 {
			blobFrac = float64(it.BlobsDone) / float64(it.BlobsTotal)
		}
		frac := max(byteFrac, blobFrac)
		scaled := 0.05 + frac*0.87
		if scaled > it.Progress {
			it.Progress = scaled
		}
	} else if it.BlobsTotal > 0 {
		scaled := 0.05 + (float64(it.BlobsDone)/float64(it.BlobsTotal))*0.87
		if scaled > it.Progress {
			it.Progress = scaled
		}
	}
	if delta > 0 {
		p.snap.BytesSent += delta
		if p.snap.BytesSent > p.snap.BytesTotal {
			p.snap.BytesSent = p.snap.BytesTotal
		}
		p.samples = appendSample(p.samples, now, delta)
		p.itemHist[id] = appendSample(p.itemHist[id], now, delta)
		it.SpeedBytesPerSec = computeSampleSpeed(p.itemHist[id], now, it.StartedAt, it.BytesSent)
	}
	p.updateSpeedAndETALocked(now)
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
	now := time.Now().UTC()
	it, ok := p.snap.Items[id]
	if !ok {
		return
	}
	if it.Status == "queued" && p.snap.QueuedCount > 0 {
		p.snap.QueuedCount--
	}
	if it.BytesTotal > it.BytesSent {
		diff := it.BytesTotal - it.BytesSent
		p.snap.BytesSent += diff
		it.BytesSent = it.BytesTotal
		p.samples = appendSample(p.samples, now, diff)
	}
	if it.BlobsDone < it.BlobsTotal {
		it.BlobsDone = it.BlobsTotal
	}
	it.Status = "done"
	it.Progress = 1.0
	it.Error = ""
	p.snap.Items[id] = it
	p.snap.Completed++
	p.updateSpeedAndETALocked(now)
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
	if it.Status == "queued" && p.snap.QueuedCount > 0 {
		p.snap.QueuedCount--
	}
	it.Status = "error"
	if err != nil {
		it.Error = err.Error()
	}
	p.snap.Items[id] = it
	p.snap.Failed++
	p.emitLocked(true)
}

func (p *progressTracker) stats(synced, skipped, blobsTransferred, blobsDeduped int, bytesTransferred int64) *TransferStats {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	finished := time.Now().UTC()
	dur := finished.Sub(p.started)
	if dur < time.Millisecond {
		dur = time.Millisecond
	}
	avgSpeed := float64(bytesTransferred) / dur.Seconds()
	peak := p.snap.PeakSpeedBytesPerSec
	if avgSpeed > peak {
		peak = avgSpeed
	}
	return &TransferStats{
		Remote:           p.snap.Remote,
		StartedAt:        p.started,
		FinishedAt:       finished,
		DurationMs:       dur.Milliseconds(),
		SnapshotsSynced:  synced,
		SnapshotsSkipped: skipped,
		BlobsTransferred: blobsTransferred,
		BlobsDeduped:     blobsDeduped,
		BytesTransferred: bytesTransferred,
		AvgSpeedBps:      avgSpeed,
		PeakSpeedBps:     peak,
	}
}

func (p *progressTracker) updateSpeedAndETALocked(now time.Time) {
	spd := computeSampleSpeed(p.samples, now, p.started, p.snap.BytesSent)
	p.snap.SpeedBytesPerSec = spd
	if spd > p.snap.PeakSpeedBytesPerSec {
		p.snap.PeakSpeedBytesPerSec = spd
	}
	remaining := p.snap.BytesTotal - p.snap.BytesSent
	if remaining > 0 && spd > 0 {
		p.snap.ETASeconds = int(float64(remaining)/spd + 0.5)
	} else {
		p.snap.ETASeconds = 0
	}
}

func (p *progressTracker) emitLocked(force bool) {
	if p.cb == nil {
		return
	}
	now := time.Now().UTC()
	if !force && now.Sub(p.lastEmit) < progressEmitInterval {
		return
	}
	p.lastEmit = now
	p.snap.UpdatedAt = now
	cp := p.snap.Clone()
	p.cb(*cp)
}

func appendSample(samples []byteSample, now time.Time, delta int64) []byteSample {
	samples = append(samples, byteSample{at: now, bytes: delta})
	cutoff := now.Add(-speedWindow)
	trim := 0
	for trim < len(samples) && samples[trim].at.Before(cutoff) {
		trim++
	}
	if trim > 0 {
		samples = samples[trim:]
	}
	return samples
}

func computeSampleSpeed(samples []byteSample, now, started time.Time, totalBytes int64) float64 {
	elapsed := now.Sub(started).Seconds()
	if elapsed < 1.5 {
		if elapsed <= 0 {
			return 0
		}
		return float64(totalBytes) / elapsed
	}
	if len(samples) == 0 {
		return 0
	}
	var sum int64
	for _, s := range samples {
		sum += s.bytes
	}
	window := now.Sub(samples[0].at).Seconds()
	if window < 1.0 {
		window = 1.0
	}
	return float64(sum) / window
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

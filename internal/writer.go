package internal

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
)

const (
	writerQueueSize = 512
	writerBatchSize = 20
	pruneInterval   = time.Minute
)

// logWriter menyimpan log lewat satu goroutine dengan antrean terbatas, sehingga lonjakan
// trafik tidak menghabiskan memori atau koneksi database aplikasi.
type logWriter struct {
	db      *gorm.DB
	prune   func()
	queue   chan RequestLog
	quit    chan struct{}
	done    chan struct{}
	dropped atomic.Int64

	mu     sync.RWMutex
	closed bool
}

func newLogWriter(db *gorm.DB, prune func()) *logWriter {
	w := &logWriter{
		db:    db,
		prune: prune,
		queue: make(chan RequestLog, writerQueueSize),
		quit:  make(chan struct{}),
		done:  make(chan struct{}),
	}
	go w.run()
	return w
}

// enqueue tidak pernah memblokir request; log dibuang bila antrean penuh atau writer sudah ditutup.
func (w *logWriter) enqueue(entry RequestLog) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed {
		w.dropped.Add(1)
		return
	}
	select {
	case w.queue <- entry:
	default:
		if n := w.dropped.Add(1); n == 1 || n%1000 == 0 {
			log.Printf("jejakapi: log queue is full, %d request logs dropped so far", n)
		}
	}
}

// close berhenti menerima log baru lalu menunggu antrean selesai disimpan.
func (w *logWriter) close(ctx context.Context) error {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.quit)
	}
	w.mu.Unlock()

	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *logWriter) run() {
	defer close(w.done)
	ticker := time.NewTicker(pruneInterval)
	defer ticker.Stop()

	for {
		select {
		case entry := <-w.queue:
			w.save(w.fillBatch(entry))
		case <-ticker.C:
			w.prune()
		case <-w.quit:
			for {
				select {
				case entry := <-w.queue:
					w.save(w.fillBatch(entry))
				default:
					return
				}
			}
		}
	}
}

func (w *logWriter) fillBatch(first RequestLog) []RequestLog {
	batch := append(make([]RequestLog, 0, writerBatchSize), first)
	for len(batch) < writerBatchSize {
		select {
		case entry := <-w.queue:
			batch = append(batch, entry)
		default:
			return batch
		}
	}
	return batch
}

func (w *logWriter) save(batch []RequestLog) {
	err := w.db.Create(&batch).Error
	if err == nil {
		return
	}
	if len(batch) == 1 {
		log.Printf("jejakapi: failed to save request log: %v", err)
		return
	}
	// Satu entri bermasalah tidak boleh menggagalkan entri lain dalam batch.
	for i := range batch {
		if err := w.db.Create(&batch[i]).Error; err != nil {
			log.Printf("jejakapi: failed to save request log: %v", err)
		}
	}
}

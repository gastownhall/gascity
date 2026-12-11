package boxchannel

import (
	"errors"
	"sync"
)

var errSlowConsumer = errors.New("slow_consumer")

// frameWriter is the sole writer for one connection. Producers only enqueue;
// writeNext performs exactly one physical write. Control frames are written
// before queued bulk chunks, so a control frame waits behind at most the one
// chunk already being written. Chunks from different streams are interleaved
// round-robin.
type frameWriter struct {
	write func(binary bool, data []byte) error

	mu      sync.Mutex
	control [][]byte
	order   []uint32
	chunks  map[uint32][][]byte
	notify  chan struct{}
}

// wake returns a channel that receives when frames may be pending.
func (w *frameWriter) wake() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.wakeLocked()
}

func (w *frameWriter) wakeLocked() chan struct{} {
	if w.notify == nil {
		w.notify = make(chan struct{}, 1)
	}
	return w.notify
}

func (w *frameWriter) signal() {
	w.mu.Lock()
	notify := w.wakeLocked()
	w.mu.Unlock()
	select {
	case notify <- struct{}{}:
	default:
	}
}

// queueControl enqueues one TEXT frame.
func (w *frameWriter) queueControl(data []byte) error {
	w.mu.Lock()
	w.control = append(w.control, data)
	w.mu.Unlock()
	w.signal()
	return nil
}

// queueChunk enqueues one BINARY frame for stream.
func (w *frameWriter) queueChunk(stream uint32, payload []byte) error {
	frame, err := encodeChunk(stream, payload)
	if err != nil {
		return err
	}
	w.mu.Lock()
	if w.chunks == nil {
		w.chunks = make(map[uint32][][]byte)
	}
	if len(w.chunks[stream]) == 0 {
		w.order = append(w.order, stream)
	}
	w.chunks[stream] = append(w.chunks[stream], frame)
	w.mu.Unlock()
	w.signal()
	return nil
}

// next picks the frame to write: control first, else the next stream's chunk.
func (w *frameWriter) next() (binary bool, data []byte, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.control) > 0 {
		data, w.control = w.control[0], w.control[1:]
		return false, data, true
	}
	if len(w.order) == 0 {
		return false, nil, false
	}
	stream := w.order[0]
	w.order = w.order[1:]
	queue := w.chunks[stream]
	data, queue = queue[0], queue[1:]
	if len(queue) == 0 {
		delete(w.chunks, stream)
	} else {
		w.chunks[stream] = queue
		w.order = append(w.order, stream)
	}
	return true, data, true
}

// writeNext writes one queued frame and reports whether it wrote anything.
func (w *frameWriter) writeNext() (bool, error) {
	binary, data, ok := w.next()
	if !ok {
		return false, nil
	}
	if err := w.write(binary, data); err != nil {
		return true, err
	}
	return true, nil
}

// streamBuffer is a bounded FIFO of chunks. A push beyond limit fails with
// errSlowConsumer rather than growing without bound or blocking the reader.
type streamBuffer struct {
	limit int

	mu     sync.Mutex
	chunks [][]byte
}

func (b *streamBuffer) push(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.chunks) >= b.limit {
		return errSlowConsumer
	}
	b.chunks = append(b.chunks, data)
	return nil
}

func (b *streamBuffer) pop() ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.chunks) == 0 {
		return nil, false
	}
	data := b.chunks[0]
	b.chunks = b.chunks[1:]
	return data, true
}

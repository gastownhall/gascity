package boxchannel

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestWriterControlWaitsAtMostOneCountedChunk(t *testing.T) {
	type writtenFrame struct {
		binary bool
		data   []byte
	}
	var writes []writtenFrame
	writer := new(frameWriter)
	writer.write = func(binary bool, data []byte) error {
		writes = append(writes, writtenFrame{binary, bytes.Clone(data)})
		if len(writes) == 1 {
			// Control arrives after the first bulk chunk was selected, during
			// its physical write. No wall-clock scheduling assumption.
			if err := writer.queueControl([]byte("control-a")); err != nil {
				return err
			}
			return writer.queueControl([]byte("control-b"))
		}
		return nil
	}
	for _, stream := range []uint32{1, 2} {
		for range 3 {
			if err := writer.queueChunk(stream, bytes.Repeat([]byte{7}, 64<<10)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 3 {
		wrote, err := writer.writeNext()
		if err != nil || !wrote {
			t.Fatalf("writer failed to make progress: wrote=%t err=%v", wrote, err)
		}
	}
	if len(writes) != 3 || !writes[0].binary || writes[1].binary || writes[2].binary || string(writes[1].data) != "control-a" || string(writes[2].data) != "control-b" {
		t.Fatalf("counted physical writes = %+v, want one bulk chunk then both ordered controls", writes)
	}
	if len(writes[0].data) != (64<<10)+4 {
		t.Fatalf("full payload message = %d bytes, want 65,536 payload + 4 header", len(writes[0].data))
	}
}

func TestWriterProducersNeverWriteTheConnection(t *testing.T) {
	var mu sync.Mutex
	var writes []string
	writer := &frameWriter{write: func(_ bool, data []byte) error {
		mu.Lock()
		defer mu.Unlock()
		writes = append(writes, string(data))
		return nil
	}}
	var producers sync.WaitGroup
	for i := range 8 {
		producers.Go(func() {
			if err := writer.queueControl(fmt.Appendf(nil, "control-%d", i)); err != nil {
				t.Errorf("queue control: %v", err)
			}
		})
	}
	producers.Wait()
	if len(writes) != 0 {
		t.Fatal("enqueue bypassed the sole writer")
	}
	for range 8 {
		if wrote, err := writer.writeNext(); !wrote || err != nil {
			t.Fatalf("drain: wrote=%t err=%v", wrote, err)
		}
	}
	if len(writes) != 8 {
		t.Fatalf("physical writes = %d, want 8", len(writes))
	}
	seen := map[string]bool{}
	for _, data := range writes {
		if seen[data] {
			t.Fatalf("producer frame duplicated: %q", data)
		}
		seen[data] = true
	}
}

func TestWriterPropagatesPhysicalWriteFailure(t *testing.T) {
	want := errors.New("connection write failed")
	writer := &frameWriter{write: func(_ bool, _ []byte) error { return want }}
	if err := writer.queueControl([]byte("control")); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.writeNext(); !errors.Is(err, want) {
		t.Fatalf("write error = %v, want physical connection failure", err)
	}
}

func TestStreamBufferIsBoundedAndPreservesOrder(t *testing.T) {
	buffer := &streamBuffer{limit: 2}
	for _, data := range []string{"first", "second"} {
		if err := buffer.push([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if got, ok := buffer.pop(); !ok || string(got) != "first" {
		t.Fatalf("first bounded stream read = %q/%t", got, ok)
	}
	if err := buffer.push([]byte("third")); err != nil {
		t.Fatalf("draining did not release buffer capacity: %v", err)
	}
	for _, want := range []string{"second", "third"} {
		got, ok := buffer.pop()
		if !ok || string(got) != want {
			t.Fatalf("bounded stream read = %q/%t, want %q/true", got, ok, want)
		}
	}
	if _, ok := buffer.pop(); ok {
		t.Fatal("empty stream buffer reported another chunk")
	}
}

func TestStreamBufferOverflowIsTypedSlowConsumer(t *testing.T) {
	buffer := &streamBuffer{limit: 2}
	for range 2 {
		if err := buffer.push([]byte("fits")); err != nil {
			t.Fatal(err)
		}
	}
	if err := buffer.push([]byte("overflow")); !errors.Is(err, errSlowConsumer) {
		t.Fatalf("overflow error = %v, want typed slow_consumer", err)
	}
}

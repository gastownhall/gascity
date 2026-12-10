package boxchannel

import "errors"

var errSlowConsumer = errors.New("slow_consumer")

type frameWriter struct {
	write func(binary bool, data []byte) error
}

func (*frameWriter) queueControl(_ []byte) error         { return nil }
func (*frameWriter) queueChunk(_ uint32, _ []byte) error { return nil }
func (*frameWriter) writeNext() (bool, error)            { return false, nil }

type streamBuffer struct {
	limit int
}

func (*streamBuffer) push(_ []byte) error { return nil }
func (*streamBuffer) pop() ([]byte, bool) { return nil, false }
